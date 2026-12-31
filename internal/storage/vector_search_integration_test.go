//go:build integration

package storage_test

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	pgvector_go "github.com/pgvector/pgvector-go"
	"github.com/rs/zerolog"
)

const crowdedLimit = 20

// atAngle returns a unit vector at the given angle from atAngle(0), the query.
func atAngle(theta float64) pgvector_go.Vector {
	v := make([]float32, 768)
	v[0], v[1] = float32(math.Cos(theta)), float32(math.Sin(theta))
	return pgvector_go.NewVector(v)
}

func seedAngles(t *testing.T, q *sqlc.Queries, ws string, count int, start float64) {
	t.Helper()
	ctx := context.Background()
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: ws, Name: ws, Path: "/data/workspaces/" + ws}); err != nil {
		t.Fatalf("UpsertWorkspace: %v", err)
	}
	for i := range count {
		text := fmt.Sprintf("%s item %d", ws, i)
		doc, err := q.UpsertDocument(ctx, sqlc.UpsertDocumentParams{
			WorkspaceHash: ws, ContentHash: text, Title: text, Content: text,
			SourcePath: "/src/" + text, Collection: "memory", Tags: []string{"keep"},
		})
		if err != nil {
			t.Fatalf("UpsertDocument: %v", err)
		}
		chunkID, err := q.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID: doc.ID, WorkspaceHash: ws, ContentHash: text, Content: text,
			ChunkType: "raw", EmbeddingStrategy: "raw_code",
		})
		if err != nil {
			t.Fatalf("UpsertChunk: %v", err)
		}
		if _, err := q.InsertEmbedding(ctx, sqlc.InsertEmbeddingParams{
			ChunkID: chunkID, WorkspaceHash: ws, Provider: "test", Model: "test",
			Embedding: atAngle(start + float64(i)*0.001),
		}); err != nil {
			t.Fatalf("InsertEmbedding: %v", err)
		}
	}
}

// crowdedPool seeds a workspace whose vectors all sit behind 300 nearer vectors of
// another workspace. Sorts and sequential scans are disabled so that the planner uses
// the HNSW index on this little data. With iterativeScan the pool comes from NewPool;
// without it only the exact scan can find the target rows.
func crowdedPool(t *testing.T, iterativeScan bool) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	base := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(base)
	t.Cleanup(func() { _ = db.Close() })
	seedAngles(t, sqlc.New(db), "crowd", 300, 0)
	seedAngles(t, sqlc.New(db), "target", 30, 1)

	var schema string
	if err := base.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatalf("current_schema: %v", err)
	}
	dsn, err := url.Parse(testutil.TestDSN())
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	params := dsn.Query()
	params.Set("search_path", schema+",public")
	params.Set("enable_sort", "off")
	params.Set("enable_seqscan", "off")
	dsn.RawQuery = params.Encode()
	var pool *pgxpool.Pool
	if iterativeScan {
		pool, err = storage.NewPool(ctx, config.DatabaseConfig{URL: dsn.String()}, zerolog.Nop())
	} else {
		pool, err = pgxpool.New(ctx, dsn.String())
	}
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func crowdedQueries(t *testing.T, iterativeScan bool) *sqlc.Queries {
	t.Helper()
	db := stdlib.OpenDBFromPool(crowdedPool(t, iterativeScan))
	t.Cleanup(func() { _ = db.Close() })
	return sqlc.New(db)
}

func checkTargetTitles(t *testing.T, titles []string) {
	t.Helper()
	if len(titles) != crowdedLimit {
		t.Fatalf("got %d rows, want %d", len(titles), crowdedLimit)
	}
	for i, title := range titles {
		if want := fmt.Sprintf("target item %d", i); title != want {
			t.Errorf("row %d = %q, want %q", i, title, want)
		}
	}
}

func TestVectorSearch_CrowdedOutWorkspace(t *testing.T) {
	ctx := context.Background()
	plain := sqlc.VectorSearchParams{QueryEmbedding: atAngle(0), WorkspaceHash: "target", MaxResults: crowdedLimit}
	tagged := sqlc.VectorSearchWithTagsParams{
		QueryEmbedding: atAngle(0), WorkspaceHash: "target", MaxResults: crowdedLimit, Tags: []string{"keep"},
	}

	for name, search := range map[string]interface {
		VectorSearch(context.Context, sqlc.VectorSearchParams) ([]sqlc.VectorSearchRow, error)
		VectorSearchWithTags(context.Context, sqlc.VectorSearchWithTagsParams) ([]sqlc.VectorSearchWithTagsRow, error)
	}{
		"index": crowdedQueries(t, true),
		"exact": storage.SearchQueries{Queries: crowdedQueries(t, false)},
	} {
		t.Run(name, func(t *testing.T) {
			rows, err := search.VectorSearch(ctx, plain)
			if err != nil {
				t.Fatalf("VectorSearch: %v", err)
			}
			titles := make([]string, len(rows))
			for i, r := range rows {
				titles[i] = r.Title
			}
			checkTargetTitles(t, titles)
			if want := math.Cos(1); math.Abs(rows[0].Score-want) > 0.001 {
				t.Errorf("score = %f, want %f", rows[0].Score, want)
			}
		})
		t.Run(name+" with tags", func(t *testing.T) {
			rows, err := search.VectorSearchWithTags(ctx, tagged)
			if err != nil {
				t.Fatalf("VectorSearchWithTags: %v", err)
			}
			titles := make([]string, len(rows))
			for i, r := range rows {
				titles[i] = r.Title
			}
			checkTargetTitles(t, titles)
		})
	}
}

func TestSearchQueries_AllWorkspaces(t *testing.T) {
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	seedAngles(t, sqlc.New(db), "one", 3, 0)
	seedAngles(t, sqlc.New(db), "two", 3, 1)
	q := storage.SearchQueries{Queries: sqlc.New(db)}
	past := sql.NullTime{Time: time.Now().Add(-time.Hour), Valid: true}
	future := sql.NullTime{Time: time.Now().Add(time.Hour), Valid: true}

	count := func(plain sqlc.VectorSearchParams, tags ...string) map[string]int {
		t.Helper()
		plain.QueryEmbedding, plain.WorkspaceHash = atAngle(0), "all"
		found := map[string]int{}
		if len(tags) == 0 {
			rows, err := q.VectorSearch(ctx, plain)
			if err != nil {
				t.Fatalf("VectorSearch: %v", err)
			}
			for _, r := range rows {
				found[r.WorkspaceHash]++
			}
			return found
		}
		rows, err := q.VectorSearchWithTags(ctx, sqlc.VectorSearchWithTagsParams{
			QueryEmbedding: plain.QueryEmbedding, WorkspaceHash: "all", Tags: tags,
			ChunkType: plain.ChunkType, MaxResults: plain.MaxResults,
			UpdatedAfter: plain.UpdatedAfter, UpdatedBefore: plain.UpdatedBefore,
			CreatedAfter: plain.CreatedAfter, CreatedBefore: plain.CreatedBefore,
		})
		if err != nil {
			t.Fatalf("VectorSearchWithTags: %v", err)
		}
		for _, r := range rows {
			found[r.WorkspaceHash]++
		}
		return found
	}

	for name, tc := range map[string]struct {
		params sqlc.VectorSearchParams
		tags   []string
		one    int
		two    int
	}{
		"both workspaces": {params: sqlc.VectorSearchParams{MaxResults: 10}, one: 3, two: 3},
		"both with tags":  {params: sqlc.VectorSearchParams{MaxResults: 10}, tags: []string{"keep"}, one: 3, two: 3},
		"unknown tag":     {params: sqlc.VectorSearchParams{MaxResults: 10}, tags: []string{"none"}},
		"limit":           {params: sqlc.VectorSearchParams{MaxResults: 2}, one: 2},
		"wide time range": {params: sqlc.VectorSearchParams{MaxResults: 10, CreatedAfter: past, CreatedBefore: future, UpdatedAfter: past, UpdatedBefore: future}, one: 3, two: 3},
	} {
		if got := count(tc.params, tc.tags...); got["one"] != tc.one || got["two"] != tc.two {
			t.Errorf("%s: got %v, want one=%d two=%d", name, got, tc.one, tc.two)
		}
	}
	for name, params := range map[string]sqlc.VectorSearchParams{
		"created after":  {MaxResults: 10, CreatedAfter: future},
		"created before": {MaxResults: 10, CreatedBefore: past},
		"updated after":  {MaxResults: 10, UpdatedAfter: future},
		"updated before": {MaxResults: 10, UpdatedBefore: past},
		"chunk type":     {MaxResults: 10, ChunkType: sql.NullString{String: "none", Valid: true}},
	} {
		if got := count(params); len(got) != 0 {
			t.Errorf("%s: got %v, want nothing", name, got)
		}
		if got := count(params, "keep"); len(got) != 0 {
			t.Errorf("%s, with tags: got %v, want nothing", name, got)
		}
	}
}

func TestVectorSearch_LeavesOutZeroVector(t *testing.T) {
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	seedAngles(t, q, "zero", 4, 0)
	if _, err := db.ExecContext(ctx, `UPDATE embedding_vectors SET embedding = $1::vector::halfvec(768)
		WHERE id = (SELECT min(id) FROM embedding_vectors)`, pgvector_go.NewVector(make([]float32, 768))); err != nil {
		t.Fatalf("store zero vector: %v", err)
	}

	params := sqlc.VectorSearchParams{QueryEmbedding: atAngle(0), WorkspaceHash: "zero", MaxResults: 10}
	index, err := q.VectorSearch(ctx, params)
	if err != nil {
		t.Fatalf("index search: %v", err)
	}
	exact, err := storage.SearchQueries{Queries: q}.VectorSearch(ctx, params)
	if err != nil {
		t.Fatalf("exact search: %v", err)
	}
	for name, rows := range map[string][]sqlc.VectorSearchRow{"index": index, "exact": exact} {
		if len(rows) != 3 {
			t.Errorf("%s: got %d rows, want 3", name, len(rows))
		}
		for _, r := range rows {
			if math.IsNaN(r.Score) {
				t.Errorf("%s: %q has a NaN score", name, r.Title)
			}
		}
	}
}

func TestSearchQueries_ExactScanAppliesFilters(t *testing.T) {
	q := storage.SearchQueries{Queries: crowdedQueries(t, false)}
	ctx := context.Background()
	base := sqlc.VectorSearchParams{QueryEmbedding: atAngle(0), WorkspaceHash: "target", MaxResults: crowdedLimit}
	hourAgo := sql.NullTime{Time: time.Now().Add(-time.Hour), Valid: true}
	inAnHour := sql.NullTime{Time: time.Now().Add(time.Hour), Valid: true}

	for name, tc := range map[string]struct {
		change func(*sqlc.VectorSearchParams)
		want   int
	}{
		"matching chunk type":  {func(p *sqlc.VectorSearchParams) { p.ChunkType = sql.NullString{String: "raw", Valid: true} }, crowdedLimit},
		"other chunk type":     {func(p *sqlc.VectorSearchParams) { p.ChunkType = sql.NullString{String: "symbol", Valid: true} }, 0},
		"created after past":   {func(p *sqlc.VectorSearchParams) { p.CreatedAfter = hourAgo }, crowdedLimit},
		"created after future": {func(p *sqlc.VectorSearchParams) { p.CreatedAfter = inAnHour }, 0},
		"created before past":  {func(p *sqlc.VectorSearchParams) { p.CreatedBefore = hourAgo }, 0},
		"updated after future": {func(p *sqlc.VectorSearchParams) { p.UpdatedAfter = inAnHour }, 0},
		"updated before past":  {func(p *sqlc.VectorSearchParams) { p.UpdatedBefore = hourAgo }, 0},
		"unknown workspace":    {func(p *sqlc.VectorSearchParams) { p.WorkspaceHash = "missing" }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			params := base
			tc.change(&params)
			rows, err := q.VectorSearch(ctx, params)
			if err != nil {
				t.Fatalf("VectorSearch: %v", err)
			}
			if len(rows) != tc.want {
				t.Errorf("got %d rows, want %d", len(rows), tc.want)
			}
		})
	}

	rows, err := q.VectorSearchWithTags(ctx, sqlc.VectorSearchWithTagsParams{
		QueryEmbedding: atAngle(0), WorkspaceHash: "target", MaxResults: crowdedLimit, Tags: []string{"other"},
	})
	if err != nil {
		t.Fatalf("VectorSearchWithTags: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("unmatched tag returned %d rows", len(rows))
	}
}
