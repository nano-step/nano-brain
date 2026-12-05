//go:build integration

package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
)

// Issue #768: prune-missing CLI reconciliation. Exercises
// pruneMissingCollection directly against real Postgres — dry-run deletes
// nothing, live files are kept, missing files lose documents+chunks+graph
// rows, and a missing collection root is never destructive.

func setupPruneTest(t *testing.T) (*sql.DB, string) {
	t.Helper()
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	ws := "ws-prune-768"
	if _, err := db.Exec(
		`INSERT INTO workspaces (hash, name, path) VALUES ($1, $1, '/tmp/'||$1)
		 ON CONFLICT (hash) DO NOTHING`, ws); err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}
	return db, ws
}

func seedPruneDoc(t *testing.T, db *sql.DB, ws, sourcePath string) {
	t.Helper()
	q := sqlc.New(db)
	doc, err := q.UpsertDocumentBySourcePath(context.Background(), sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: ws,
		ContentHash:   "hash-" + sourcePath,
		Content:       "body of " + sourcePath,
		Title:         filepath.Base(sourcePath),
		SourcePath:    sourcePath,
		Collection:    "code",
	})
	if err != nil {
		t.Fatalf("seed doc %q: %v", sourcePath, err)
	}
	if _, err := q.UpsertChunk(context.Background(), sqlc.UpsertChunkParams{
		DocumentID:    doc.ID,
		WorkspaceHash: ws,
		ContentHash:   "chunkhash-" + sourcePath,
		Content:       "chunk body of " + sourcePath,
	}); err != nil {
		t.Fatalf("seed chunk %q: %v", sourcePath, err)
	}
}

func pruneDocExists(t *testing.T, db *sql.DB, ws, sourcePath string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(
		`SELECT count(*) FROM documents WHERE workspace_hash = $1 AND source_path = $2`,
		ws, sourcePath).Scan(&n); err != nil {
		t.Fatalf("count doc: %v", err)
	}
	return n > 0
}

func registerPruneCollection(t *testing.T, db *sql.DB, ws, root string) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO collections (workspace_hash, name, path, glob_pattern, update_mode)
		 VALUES ($1, 'code', $2, '**/*', 'auto')
		 ON CONFLICT (name, workspace_hash) DO UPDATE SET path = EXCLUDED.path`, ws, root); err != nil {
		t.Fatalf("register collection: %v", err)
	}
}

func writePruneFile(t *testing.T, root, rel string) string {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("export function x() { return 1; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPruneMissingCollectionDryRunThenDelete(t *testing.T) {
	db, ws := setupPruneTest(t)
	root := t.TempDir()
	registerPruneCollection(t, db, ws, root)

	live := writePruneFile(t, root, "live.ts")
	dead := writePruneFile(t, root, "gone/dead.ts")
	seedPruneDoc(t, db, ws, live)
	seedPruneDoc(t, db, ws, dead)
	symDead := dead + "?symbol=dead&kind=function"
	seedPruneDoc(t, db, ws, symDead)

	if err := os.RemoveAll(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}

	// Dry run reports but deletes nothing.
	if n := pruneMissingCollection(context.Background(), db, ws, "code", root, true); n != 2 {
		t.Fatalf("dry-run count = %d, want 2 (file doc + symbol doc of dead.ts)", n)
	}
	for _, sp := range []string{dead, symDead} {
		if !pruneDocExists(t, db, ws, sp) {
			t.Errorf("dry-run deleted %q", sp)
		}
	}

	// Real run deletes exactly the missing files' documents.
	if n := pruneMissingCollection(context.Background(), db, ws, "code", root, false); n != 2 {
		t.Fatalf("delete count = %d, want 2", n)
	}
	for _, sp := range []string{dead, symDead} {
		if pruneDocExists(t, db, ws, sp) {
			t.Errorf("doc %q survived prune", sp)
		}
	}
	if !pruneDocExists(t, db, ws, live) {
		t.Error("live doc was pruned")
	}
	// Exactly one chunk survives: the live file's. The dead file's and its
	// symbol doc's chunks must be gone.
	var chunks int
	if err := db.QueryRow(`SELECT count(*) FROM chunks WHERE workspace_hash = $1`, ws).Scan(&chunks); err != nil {
		t.Fatalf("count chunks: %v", err)
	}
	if chunks != 1 {
		t.Errorf("chunks after prune = %d, want exactly 1 (the live file's)", chunks)
	}
}

func TestPruneMissingCollectionSkipsMissingRoot(t *testing.T) {
	db, ws := setupPruneTest(t)
	root := t.TempDir()
	registerPruneCollection(t, db, ws, root)

	live := writePruneFile(t, root, "live.ts")
	seedPruneDoc(t, db, ws, live)

	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if n := pruneMissingCollection(context.Background(), db, ws, "code", root, false); n != 0 {
		t.Fatalf("missing root pruned %d docs — must delete nothing", n)
	}
	if !pruneDocExists(t, db, ws, live) {
		t.Error("missing collection root wiped the index")
	}
}

func TestResolvePruneWorkspace(t *testing.T) {
	db, ws := setupPruneTest(t)

	if got, err := resolvePruneWorkspace(context.Background(), db, ws); err != nil || got != ws {
		t.Errorf("exact hash: got %q err %v", got, err)
	}
	if got, err := resolvePruneWorkspace(context.Background(), db, ws[:8]); err != nil || got != ws {
		t.Errorf("hash prefix: got %q err %v", got, err)
	}
	if got, err := resolvePruneWorkspace(context.Background(), db, "no-such-workspace"); err != nil || got != "" {
		t.Errorf("unknown: got %q err %v, want empty", got, err)
	}
}
