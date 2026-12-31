//go:build integration

package storage_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
)

// orphanDB seeds 6 embedded documents and deletes 4 of them.
func orphanDB(t *testing.T) *sql.DB {
	t.Helper()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	seedAngles(t, sqlc.New(db), "ws", 6, 0)
	mustExec(t, db, `DELETE FROM documents WHERE id IN (SELECT id FROM documents ORDER BY title LIMIT 4)`)
	return db
}

func mustExec(t *testing.T, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func scanInt(t *testing.T, db *sql.DB, query string) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func deleteAllOrphans(t *testing.T, db *sql.DB) (vectors, blobs int64) {
	t.Helper()
	ctx := context.Background()
	vectors, err := storage.DeleteOrphanVectors(ctx, db, func(int64) {})
	if err != nil {
		t.Fatalf("DeleteOrphanVectors: %v", err)
	}
	blobs, err = storage.DeleteOrphanBlobs(ctx, db, func(int64) {})
	if err != nil {
		t.Fatalf("DeleteOrphanBlobs: %v", err)
	}
	return vectors, blobs
}

func TestDeleteOrphans_KeepsLiveContent(t *testing.T) {
	db := orphanDB(t)
	found, err := storage.CountOrphans(context.Background(), db)
	if err != nil {
		t.Fatalf("CountOrphans: %v", err)
	}
	if found.Vectors != 4 || found.Blobs == 0 || found.BlobBytes == 0 {
		t.Fatalf("CountOrphans = %+v, want 4 vectors and some content", found)
	}

	vectors, blobs := deleteAllOrphans(t, db)
	if vectors != found.Vectors || blobs != found.Blobs {
		t.Errorf("deleted %d vectors and %d blobs, counted %+v", vectors, blobs, found)
	}
	for query, want := range map[string]int64{
		"SELECT count(*) FROM documents":         2,
		"SELECT count(*) FROM chunk_views":       2,
		"SELECT count(*) FROM embeddings":        2,
		"SELECT count(*) FROM embedding_vectors": 2,
	} {
		if got := scanInt(t, db, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	if left, err := storage.CountOrphans(context.Background(), db); err != nil || left != (storage.OrphanCounts{}) {
		t.Errorf("after cleanup: %+v, %v", left, err)
	}
}

// The delete statements check again, because a link can be committed after the rows
// were chosen. Without that check the cascade would remove the live embedding.
func TestDeleteOrphans_RecheckKeepsLiveRows(t *testing.T) {
	ctx := context.Background()
	db := orphanDB(t)
	q := sqlc.New(db)
	var vectors, blobs []int64
	for _, r := range []struct {
		query string
		ids   *[]int64
	}{
		{"SELECT vector_id FROM embeddings", &vectors},
		{"SELECT blob_id FROM embedding_vectors", &blobs},
	} {
		rows, err := db.Query(r.query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			*r.ids = append(*r.ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := q.DeleteOrphanVectors(ctx, vectors); err != nil || n != 0 {
		t.Errorf("DeleteOrphanVectors on live rows = %d, %v", n, err)
	}
	if n, err := q.DeleteOrphanBlobs(ctx, blobs); err != nil || n != 0 {
		t.Errorf("DeleteOrphanBlobs on blobs with vectors = %d, %v", n, err)
	}
	if n := scanInt(t, db, "SELECT count(*) FROM embeddings"); n != 2 {
		t.Errorf("%d embeddings left, want 2", n)
	}
}

func TestDeleteOrphans_RunsUntilNothingIsLeft(t *testing.T) {
	db := orphanDB(t)
	mustExec(t, db, `SELECT intern_content_blob('unused ' || g) FROM generate_series(1, 2500) g`)
	if _, blobs := deleteAllOrphans(t, db); blobs < 2500 {
		t.Errorf("deleted %d blobs, want at least 2500", blobs)
	}
	if left, err := storage.CountOrphans(context.Background(), db); err != nil || left != (storage.OrphanCounts{}) {
		t.Errorf("after cleanup: %+v, %v", left, err)
	}
}

// A vector that a running server is linking again must survive, and so must the link.
func TestDeleteOrphans_SkipsVectorBeingReused(t *testing.T) {
	db := orphanDB(t)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `UPDATE embeddings SET vector_id = (SELECT min(v.id) FROM embedding_vectors v
		WHERE NOT EXISTS (SELECT 1 FROM embeddings e WHERE e.vector_id = v.id))
		WHERE id = (SELECT id FROM embeddings LIMIT 1)`)

	if vectors, _ := deleteAllOrphans(t, db); vectors != 3 {
		t.Errorf("deleted %d vectors, want 3", vectors)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit reuse: %v", err)
	}
	if n := scanInt(t, db, `SELECT count(*) FROM embeddings e JOIN embedding_vectors v ON v.id = e.vector_id`); n != 2 {
		t.Errorf("%d live embeddings, want 2", n)
	}
}

func TestDeleteOrphans_SkipsBlobBeingReused(t *testing.T) {
	db := orphanDB(t)
	mustExec(t, db, `SELECT intern_content_blob('coming back')`)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var blob int64
	if err := tx.QueryRow(`SELECT intern_content_blob('coming back')`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	deleteAllOrphans(t, db)
	mustExec(t, tx, `UPDATE documents SET blob_id = $1 WHERE id = (SELECT id FROM documents LIMIT 1)`, blob)
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit reuse: %v", err)
	}
}
