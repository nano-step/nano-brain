//go:build integration

package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/nano-brain/nano-brain/migrations"
	pgvector "github.com/pgvector/pgvector-go"
	"github.com/pressly/goose/v3"
)

func schemaTotalBytes(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema string) int64 {
	t.Helper()
	var total int64
	err := pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(pg_total_relation_size(c.oid)), 0)::bigint
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind = 'r'
	`, schema).Scan(&total)
	if err != nil {
		t.Fatalf("measure schema size: %v", err)
	}
	return total
}

func setupMigration00030(t *testing.T) (*pgxpool.Pool, *sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	poolCfg, err := pgxpool.ParseConfig(testutil.TestDSN())
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}

	schema := "test_m30_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, fmt.Sprintf("SET search_path TO %s, public", schema))
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("goose dialect: %v", err)
	}
	goose.SetTableName(schema + ".goose_db_version")
	t.Cleanup(func() { goose.SetTableName("goose_db_version") })

	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })

	if err := goose.UpToContext(ctx, db, ".", 29); err != nil {
		t.Fatalf("migrate up to v29: %v", err)
	}
	return pool, db, schema
}

func TestMigration00030_BackfillAllowsReadersButBlocksWriters(t *testing.T) {
	ctx := context.Background()
	pool, _, _ := setupMigration00030(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (hash, name, path) VALUES ('ws', 'app', '/data/workspaces/app');
		INSERT INTO documents (workspace_hash, content_hash, content) VALUES ('ws', 'h', 'legacy');
	`); err != nil {
		t.Fatal(err)
	}

	migration, err := migrations.FS.ReadFile("00030_storage_normalization.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Stop at the end of the bulk insert block. PostgreSQL retains all locks
	// acquired so far, so the second connection needs no timing or polling.
	backfill, _, ok := strings.Cut(string(migration), "CREATE UNIQUE INDEX")
	if !ok {
		t.Fatal("missing secondary index boundary")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, backfill); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	for _, table := range []string{"workspaces", "documents", "chunks", "embeddings", "chunk_entities", "graph_edges"} {
		t.Run(table, func(t *testing.T) {
			probe, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer probe.Rollback(ctx)
			if _, err := probe.Exec(ctx, "SET LOCAL lock_timeout = '250ms'"); err != nil {
				t.Fatal(err)
			}
			if _, err := probe.Exec(ctx, "SELECT * FROM "+table+" LIMIT 1"); err != nil {
				t.Fatalf("reader blocked during backfill: %v", err)
			}
			// Request the table lock required for INSERT, UPDATE and DELETE.
			_, err = probe.Exec(ctx, "LOCK TABLE "+table+" IN ROW EXCLUSIVE MODE NOWAIT")
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
				t.Fatalf("expected writer lock conflict, got %v", err)
			}
		})
	}
}

func TestMigration00030_CutoverLetsReaderFinish(t *testing.T) {
	t.Run("documents then chunks", func(t *testing.T) {
		testCutoverReader(t, "documents", "chunks")
	})
	t.Run("chunks then documents", func(t *testing.T) {
		testCutoverReader(t, "chunks", "documents")
	})
}

func TestMigration00030_CutoverQueuesNewReaders(t *testing.T) {
	testCutoverReader(t, "workspaces", "")
}

func testCutoverReader(t *testing.T, held, next string) {
	t.Helper()
	pool, db, _ := setupMigration00030(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	reader, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback(context.Background())
	if _, err := reader.Exec(ctx, "SELECT * FROM "+held+" LIMIT 1"); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- goose.UpToContext(ctx, db, ".", 30)
	}()
	defer func() {
		cancel()
		<-done
	}()

	waitForLock := func(mode string, result <-chan error) {
		t.Helper()
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case err := <-result:
				t.Fatalf("expected pending %s on %s before release, operation ended: %v", mode, held, err)
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s on %s", mode, held)
			case <-ticker.C:
			}
			var waiting bool
			if err := pool.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM pg_locks
					WHERE relation = $1::text::regclass AND mode = $2 AND NOT granted
					  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
				)
			`, held, mode).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				return
			}
		}
	}
	waitForLock("AccessExclusiveLock", done)

	var late chan error
	if next != "" {
		// In reverse order the migration must release its partial upgrades.
		if _, err := reader.Exec(ctx, "SET LOCAL lock_timeout = '500ms'"); err != nil {
			t.Fatal(err)
		}
		if _, err := reader.Exec(ctx, "SELECT * FROM "+next+" LIMIT 1"); err != nil {
			t.Fatalf("reader blocked on %s during cutover: %v", next, err)
		}
	} else {
		// Another SELECT is compatible with the held reader; only the queued
		// exclusive request prevents it from overtaking the migration.
		late = make(chan error, 1)
		go func() {
			defer close(late)
			_, err := pool.Exec(ctx, "SELECT * FROM workspaces LIMIT 1")
			late <- err
		}()
		defer func() {
			cancel()
			<-late
		}()
		waitForLock("AccessShareLock", late)
	}
	if err := reader.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("cutover after reader committed: %v", err)
	}
	if late != nil {
		if err := <-late; err != nil {
			t.Fatalf("queued reader after cutover: %v", err)
		}
	}
}

func TestMigration00030_SupersedesOnlySurvivingDocuments(t *testing.T) {
	ctx := context.Background()
	pool, db, _ := setupMigration00030(t)
	// Model a legacy orphan filtered out by the workspace join. Keep the
	// supersedes FK intact so the link to the orphan is valid before migration.
	if _, err := pool.Exec(ctx, `
		ALTER TABLE documents DROP CONSTRAINT fk_documents_workspace;
		INSERT INTO workspaces (hash, name, path) VALUES ('ws', 'app', '/data/workspaces/app');
		INSERT INTO documents (workspace_hash, content_hash) VALUES ('ws', 'original'), ('missing', 'orphan');
		INSERT INTO documents (workspace_hash, content_hash, supersedes_id)
		SELECT 'ws', 'replaces-' || content_hash, id FROM documents;
	`); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpToContext(ctx, db, ".", 30); err != nil {
		t.Fatalf("migrate v29 -> v30: %v", err)
	}
	var links string
	if err := pool.QueryRow(ctx, `
		SELECT string_agg(d.content_hash || ':' || coalesce(prev.content_hash, 'null'), ',' ORDER BY d.content_hash)
		FROM documents d LEFT JOIN documents prev ON prev.id = d.supersedes_id
	`).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if want := "original:null,replaces-original:original,replaces-orphan:null"; links != want {
		t.Fatalf("supersedes links = %q, want %q", links, want)
	}
}

func TestMigration00030_MigratesLegacyV29DataAndShrinksStorage(t *testing.T) {
	ctx := context.Background()
	pool, db, schema := setupMigration00030(t)

	worktrees := []string{
		strings.Repeat("a", 64),
		strings.Repeat("b", 64),
		strings.Repeat("c", 64),
	}
	for i, ws := range worktrees {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO workspaces (hash, name, path) VALUES ($1, $2, $3)`,
			ws, fmt.Sprintf("wt-%d", i), fmt.Sprintf("/data/workspaces/app-wt-%d", i)); err != nil {
			t.Fatalf("insert workspace: %v", err)
		}
	}

	baseVec := make([]float32, 768)
	for i := range baseVec {
		baseVec[i] = float32(i%17+1) * 0.01
	}

	const filesPerWorktree = 120
	for _, ws := range worktrees {
		for f := 0; f < filesPerWorktree; f++ {
			docID := uuid.New()
			chunkID := uuid.New()
			relPath := fmt.Sprintf("packages/service-billing/internal/handlers/checkout_handler_%03d.go", f)
			body := fmt.Sprintf("package handlers\n// CheckoutHandler%03d processes payment settlement and ledger entries.\n%s\n",
				f, strings.Repeat("func step() { validateOrderSettlementBalance() }\n", 50))
			cHash := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))

			if _, err := db.ExecContext(ctx,
				`INSERT INTO documents (id, workspace_hash, content_hash, title, content, source_path, collection)
				 VALUES ($1, $2, $3, $4, $5, $6, 'code')`,
				docID, ws, cHash, fmt.Sprintf("checkout_handler_%03d.go", f), body, relPath); err != nil {
				t.Fatalf("seed v29 doc: %v", err)
			}
			if _, err := db.ExecContext(ctx,
				`INSERT INTO chunks (id, document_id, workspace_hash, content_hash, content, chunk_index, embed_status)
				 VALUES ($1, $2, $3, $4, $5, 0, 'embedded')`,
				chunkID, docID, ws, cHash, body); err != nil {
				t.Fatalf("seed v29 chunk: %v", err)
			}
			if _, err := db.ExecContext(ctx,
				`INSERT INTO embeddings (chunk_id, workspace_hash, provider, model, embedding)
				 VALUES ($1, $2, 'ollama', 'nomic-embed-text', $3)`,
				chunkID, ws, pgvector.NewVector(baseVec)); err != nil {
				t.Fatalf("seed v29 embedding: %v", err)
			}
			for e := 0; e < 6; e++ {
				if _, err := db.ExecContext(ctx,
					`INSERT INTO chunk_entities (chunk_id, entity_name, entity_type, workspace_hash)
					 VALUES ($1, $2, 'function', $3) ON CONFLICT DO NOTHING`,
					chunkID, fmt.Sprintf("validateOrderSettlementBalance_%d", e), ws); err != nil {
					t.Fatalf("seed v29 entity: %v", err)
				}
				if _, err := db.ExecContext(ctx,
					`INSERT INTO graph_edges (workspace_hash, source_node, target_node, edge_type, source_file)
					 VALUES ($1, $2, $3, 'calls', $4) ON CONFLICT DO NOTHING`,
					ws,
					fmt.Sprintf("%s::CheckoutHandler%03d", relPath, f),
					fmt.Sprintf("packages/service-billing/internal/ledger/service.go::SettleOrder%d", e),
					relPath); err != nil {
					t.Fatalf("seed v29 edge: %v", err)
				}
			}
		}
	}

	v29Bytes := schemaTotalBytes(t, ctx, pool, schema)

	if err := goose.UpToContext(ctx, db, ".", 30); err != nil {
		t.Fatalf("migrate v29 -> v30: %v", err)
	}

	v30Bytes := schemaTotalBytes(t, ctx, pool, schema)
	reductionPct := 100.0 * (1.0 - float64(v30Bytes)/float64(v29Bytes))
	t.Logf("Storage footprint: v29=%d KB -> v30=%d KB (reduction=%.1f%%)", v29Bytes/1024, v30Bytes/1024, reductionPct)

	if reductionPct < 48.0 {
		t.Errorf("expected >= 48%% storage reduction on 360-file micro-corpus after v30 normalization, got %.1f%% (v29=%d, v30=%d)",
			reductionPct, v29Bytes, v30Bytes)
	}

	q := sqlc.New(db)
	ws0 := worktrees[0]

	doc, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    "packages/service-billing/internal/handlers/checkout_handler_000.go",
		WorkspaceHash: ws0,
	})
	if err != nil || !strings.Contains(doc.Content, "CheckoutHandler000") {
		t.Fatalf("GetDocumentBySourcePath after migration failed: err=%v len=%d", err, len(doc.Content))
	}

	bm25Hits, err := q.BM25Search(ctx, sqlc.BM25SearchParams{
		WorkspaceHash: ws0,
		Query:         "CheckoutHandler005 settlement",
		MaxResults:    5,
	})
	if err != nil || len(bm25Hits) == 0 {
		t.Fatalf("BM25Search after migration failed: err=%v hits=%d", err, len(bm25Hits))
	}

	vecHits, err := q.VectorSearch(ctx, sqlc.VectorSearchParams{
		WorkspaceHash:  ws0,
		QueryEmbedding: pgvector.NewVector(baseVec),
		MaxResults:     5,
	})
	if err != nil || len(vecHits) != 5 {
		t.Fatalf("VectorSearch on halfvec(768) after migration failed: err=%v hits=%d", err, len(vecHits))
	}

	impactors, err := q.GetImpactorsByTargets(ctx, sqlc.GetImpactorsByTargetsParams{
		WorkspaceHash: ws0,
		Column2:       []string{"SettleOrder0"},
		Column3:       "calls",
	})
	if err != nil || len(impactors) != filesPerWorktree {
		t.Fatalf("GetImpactorsByTargets after migration = %d (err=%v), want %d", len(impactors), err, filesPerWorktree)
	}

	var entityChunks int
	if err := pool.QueryRow(ctx, `
		SELECT count(DISTINCT ce.chunk_id)
		FROM chunk_entities ce
		JOIN entity_dictionary ed ON ed.id = ce.entity_id
		WHERE ce.workspace_id = resolve_workspace_short_id($1) AND ed.entity_name = $2`,
		ws0, "validateOrderSettlementBalance_0",
	).Scan(&entityChunks); err != nil || entityChunks != filesPerWorktree {
		t.Fatalf("entity chunks after migration = %d (err=%v), want %d", entityChunks, err, filesPerWorktree)
	}

	// Verify ReuseEmbeddingIfCached links an identical chunk in a 4th worktree with 0 embedder calls.
	ws4 := strings.Repeat("d", 64)
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: ws4, Name: "wt-4", Path: "/data/workspaces/app-wt-4"}); err != nil {
		t.Fatalf("upsert ws4: %v", err)
	}
	dupBody := doc.Content
	newDoc, err := q.UpsertDocument(ctx, sqlc.UpsertDocumentParams{
		WorkspaceHash: ws4,
		ContentHash:   doc.ContentHash,
		Title:         doc.Title,
		Content:       dupBody,
		SourcePath:    doc.SourcePath,
		Collection:    "code",
	})
	if err != nil {
		t.Fatalf("upsert dup doc: %v", err)
	}
	newChunkID, err := q.UpsertChunk(ctx, sqlc.UpsertChunkParams{
		DocumentID:        newDoc.ID,
		WorkspaceHash:     ws4,
		ContentHash:       doc.ContentHash,
		Content:           dupBody,
		ChunkType:         "raw",
		EmbeddingStrategy: "raw_code",
	})
	if err != nil {
		t.Fatalf("upsert dup chunk: %v", err)
	}
	linkedID, err := q.ReuseEmbeddingIfCached(ctx, sqlc.ReuseEmbeddingIfCachedParams{
		ChunkID:       newChunkID,
		WorkspaceHash: ws4,
		Provider:      "ollama",
		Model:         "nomic-embed-text",
	})
	if err != nil || linkedID != newChunkID {
		t.Fatalf("ReuseEmbeddingIfCached = %v, %v; want %v, nil", linkedID, err, newChunkID)
	}
}
