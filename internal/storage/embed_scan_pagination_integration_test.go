//go:build integration

package storage

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
)

// setupScanPaginationFixture inserts howMany pending chunks in ONE transaction
// so they all share an identical created_at (now() is the transaction time).
func setupScanPaginationFixture(t *testing.T, howMany int) (*sqlc.Queries, *sql.DB, context.Context) {
	t.Helper()
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { db.Close() })

	q := sqlc.New(db)
	ctx := context.Background()

	wsHash := "scan_ws_" + uuid.New().String()[:8]
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{
		Hash: wsHash,
		Name: "scan-test",
		Path: "/tmp/scan-test-" + wsHash,
	}); err != nil {
		t.Fatalf("upsert workspace: %v", err)
	}

	docID := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO documents (id, workspace_hash, source_path, content_hash, collection)
		VALUES ($1, $2, $3, $4, $5)`,
		docID, wsHash, "scan/file.go", uuid.New().String(), "code"); err != nil {
		t.Fatalf("insert document: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	for i := 0; i < howMany; i++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chunks (id, document_id, workspace_hash, chunk_index, blob_id, content_hash, embed_status)
			VALUES ($1, $2, $3, $4, intern_content_blob($5), $6, 'pending')`,
			uuid.New(), docID, wsHash, i, "scan test content", uuid.New().String()); err != nil {
			t.Fatalf("insert chunk %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit chunks: %v", err)
	}
	return q, db, ctx
}

func TestGetPendingChunksAllWorkspaces_KeysetTies(t *testing.T) {
	q, db, ctx := setupScanPaginationFixture(t, 2500)

	var (
		afterTS time.Time
		afterID = uuid.Nil
		seen    = map[uuid.UUID]bool{}
		ordered []sqlc.GetPendingChunksAllWorkspacesRow
	)
	for {
		rows, err := q.GetPendingChunksAllWorkspaces(ctx, sqlc.GetPendingChunksAllWorkspacesParams{
			AfterCreatedAt: afterTS,
			AfterID:        afterID,
			Lim:            1000,
		})
		if err != nil {
			t.Fatalf("page query: %v", err)
		}
		for _, r := range rows {
			if seen[r.ID] {
				t.Fatalf("chunk %s returned twice", r.ID)
			}
			seen[r.ID] = true
			ordered = append(ordered, r)
		}
		if len(rows) < 1000 {
			break
		}
		afterTS = rows[len(rows)-1].CreatedAt
		afterID = rows[len(rows)-1].ID
	}

	if len(seen) != 2500 {
		t.Errorf("distinct ids = %d, want 2500", len(seen))
	}
	if len(ordered) != 2500 {
		t.Fatalf("total rows = %d, want 2500", len(ordered))
	}
	for i := 1; i < len(ordered); i++ {
		prev, cur := ordered[i-1], ordered[i]
		less := cur.CreatedAt.After(prev.CreatedAt) ||
			(cur.CreatedAt.Equal(prev.CreatedAt) && cur.ID.String() > prev.ID.String())
		if !less {
			t.Fatalf("rows out of (created_at, id) order at %d: (%v, %s) then (%v, %s)",
				i, prev.CreatedAt, prev.ID, cur.CreatedAt, cur.ID)
		}
	}

	// chunks.workspace_hash has FK chunks_workspace_hash_fkey REFERENCES
	// workspaces(hash), so rows for a missing workspace cannot be inserted
	// and the EXISTS exclusion cannot be exercised with the current schema.
	var fkExists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM pg_constraint WHERE conname = 'chunks_workspace_hash_fkey')`).Scan(&fkExists); err != nil {
		t.Fatalf("check fk: %v", err)
	}
	if fkExists {
		t.Log("chunks_workspace_hash_fkey present: rows without a workspace cannot be inserted, missing-workspace exclusion not applicable")
	} else {
		t.Log("chunks_workspace_hash_fkey absent: missing-workspace exclusion not verified")
	}
}

func TestGetPendingChunksAllWorkspaces_UsesCursorIndex(t *testing.T) {
	q, db, ctx := setupScanPaginationFixture(t, 1500)

	first, err := q.GetPendingChunksAllWorkspaces(ctx, sqlc.GetPendingChunksAllWorkspacesParams{
		AfterCreatedAt: time.Time{},
		AfterID:        uuid.Nil,
		Lim:            1,
	})
	if err != nil {
		t.Fatalf("first row query: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("first row query returned %d rows, want 1", len(first))
	}
	cursorTS := first[0].CreatedAt
	cursorID := first[0].ID

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatalf("set enable_seqscan: %v", err)
	}

	explRows, err := tx.QueryContext(ctx, `EXPLAIN
		SELECT c.id, c.created_at FROM chunks c
		WHERE c.embed_status = 'pending'
		  AND (c.created_at, c.id) > ($1::timestamptz, $2::uuid)
		  AND EXISTS (
		    SELECT 1 FROM workspaces w
		    WHERE w.hash = c.workspace_hash
		  )
		ORDER BY c.created_at, c.id
		LIMIT 1000`, cursorTS, cursorID)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer explRows.Close()
	var plan []string
	for explRows.Next() {
		var line string
		if err := explRows.Scan(&line); err != nil {
			t.Fatalf("scan explain row: %v", err)
		}
		plan = append(plan, line)
	}
	if err := explRows.Err(); err != nil {
		t.Fatalf("explain rows: %v", err)
	}
	joined := strings.Join(plan, "\n")
	t.Logf("plan:\n%s", joined)

	found := false
	for _, line := range plan {
		if strings.Contains(line, "Index Scan using idx_chunks_embed_status_cursor") {
			found = true
		}
		if strings.Contains(line, "Sort") {
			t.Errorf("plan contains a Sort node: %s", line)
		}
	}
	if !found {
		t.Error("plan does not use Index Scan using idx_chunks_embed_status_cursor")
	}
}
