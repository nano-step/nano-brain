//go:build integration

package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

// Issue #768: documents of deleted files/directories must not stay in the
// index. Covers the two reconciliation paths — event-driven cleanup of a
// removed path (file or directory, exact doc + `?symbol=` docs + subtree)
// and the scan-time sweep of files deleted while the server was stopped —
// plus the sweep's hard safety gates (incomplete walk, missing root).

func write768(t *testing.T, root, rel, content string) string {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func scanAll768(t *testing.T, w *Watcher) {
	t.Helper()
	ctx := context.Background()
	w.mu.Lock()
	cols := make([]watchedCollection, 0, len(w.collections))
	for _, col := range w.collections {
		cols = append(cols, col)
	}
	w.mu.Unlock()
	for _, col := range cols {
		w.scanCollection(ctx, col)
	}
}

func docExists768(t *testing.T, w *Watcher, ws, sourcePath string) bool {
	t.Helper()
	var n int
	if err := w.db.QueryRow(
		`SELECT count(*) FROM documents WHERE workspace_hash = $1 AND source_path = $2`,
		ws, sourcePath).Scan(&n); err != nil {
		t.Fatalf("count doc %q: %v", sourcePath, err)
	}
	return n > 0
}

func chunkCount768(t *testing.T, w *Watcher, ws string) int {
	t.Helper()
	var n int
	if err := w.db.QueryRow(
		`SELECT count(*) FROM chunks WHERE workspace_hash = $1`, ws).Scan(&n); err != nil {
		t.Fatalf("count chunks: %v", err)
	}
	return n
}

func seedSymbolDoc768(t *testing.T, w *Watcher, ws, filePath, sym string) string {
	t.Helper()
	q := sqlc.New(w.db)
	sp := filePath + "?symbol=" + sym + "&kind=function"
	_, err := q.UpsertDocumentBySourcePath(context.Background(), sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: ws,
		ContentHash:   "hash-" + sp,
		Content:       "symbol body",
		Title:         sym,
		SourcePath:    sp,
		Collection:    "code",
	})
	if err != nil {
		t.Fatalf("seed symbol doc: %v", err)
	}
	return sp
}

func setupWatchedWorkspace768(t *testing.T) (*Watcher, string, string) {
	t.Helper()
	w, db := newSweepTestWatcher(t)
	ws := "ws-768"
	resetWorkspace(t, db, ws)
	dir := t.TempDir()
	if err := w.Watch("code", dir, ws, "**/*"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	return w, ws, dir
}

// A directory removed on disk must lose every document beneath it — the
// pre-fix behavior deleted nothing because the exact-path lookup misses.
func TestCleanupDeletedPathRemovesDirectoryTree(t *testing.T) {
	w, ws, dir := setupWatchedWorkspace768(t)

	live := write768(t, dir, "live.ts", "export function live() { return 1; }\n")
	dead := write768(t, dir, "gone/dead.ts", "export function dead() { return 2; }\n")
	nested := write768(t, dir, "gone/sub/nested.ts", "export function nested() { return 3; }\n")

	scanAll768(t, w)
	for _, p := range []string{live, dead, nested} {
		if !docExists768(t, w, ws, p) {
			t.Fatalf("setup: doc missing for %s", p)
		}
	}
	symDead := seedSymbolDoc768(t, w, ws, dead, "dead")
	symNested := seedSymbolDoc768(t, w, ws, nested, "nested")
	seedEdge(t, w.db, ws, filepath.Join(dir, "gone", "dead.ts"), "calls")

	// fsnotify reports the directory removal as ONE event for the directory
	// itself; no per-file events follow.
	w.cleanupDeletedPath(filepath.Join(dir, "gone"))

	for _, p := range []string{dead, nested, symDead, symNested} {
		if docExists768(t, w, ws, p) {
			t.Errorf("doc %q survived directory removal", p)
		}
	}
	if !docExists768(t, w, ws, live) {
		t.Error("unrelated live doc was deleted")
	}
	if n := chunkCount768(t, w, ws); n == 0 {
		t.Error("live file chunks were deleted")
	}
	if got := edgeFiles(t, w.db, ws); len(got) != 0 {
		t.Errorf("graph edges under removed directory survived: %v", got)
	}
}

// Removing a single file must delete its own document AND its synthetic
// symbol documents — a pure path+"/" prefix matches neither.
func TestCleanupDeletedPathRemovesFileAndSymbols(t *testing.T) {
	w, ws, dir := setupWatchedWorkspace768(t)

	victim := write768(t, dir, "victim.ts", "export function victim() { return 1; }\n")
	sibling := write768(t, dir, "victim2.ts", "export function sibling() { return 2; }\n")

	scanAll768(t, w)
	symVictim := seedSymbolDoc768(t, w, ws, victim, "victim")
	seedEdge(t, w.db, ws, victim, "calls")

	w.cleanupDeletedPath(victim)

	if docExists768(t, w, ws, victim) {
		t.Error("file doc survived file removal")
	}
	if docExists768(t, w, ws, symVictim) {
		t.Error("symbol doc survived file removal")
	}
	if !docExists768(t, w, ws, sibling) {
		t.Error("sibling file victim2.ts was deleted by prefix over-match")
	}
	if got := edgeFiles(t, w.db, ws); len(got) != 0 {
		t.Errorf("graph edges of removed file survived: %v", got)
	}
}

// A file deleted while the server was stopped must disappear on the next
// startup scan; live docs must survive the same sweep.
func TestScanSweepRemovesFilesDeletedWhileStopped(t *testing.T) {
	w, ws, dir := setupWatchedWorkspace768(t)

	live := write768(t, dir, "live.ts", "export function live() { return 1; }\n")
	dead := write768(t, dir, "dead.ts", "export function dead() { return 2; }\n")
	deadInDir := write768(t, dir, "sub/dead.ts", "export function dead2() { return 3; }\n")

	scanAll768(t, w)
	symDead := seedSymbolDoc768(t, w, ws, dead, "dead")
	symDead2 := seedSymbolDoc768(t, w, ws, deadInDir, "dead2")
	seedEdge(t, w.db, ws, deadInDir, "calls")

	// Server stopped: files vanish without any fsnotify event.
	if err := os.Remove(dead); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}

	scanAll768(t, w)

	for _, p := range []string{dead, deadInDir, symDead, symDead2} {
		if docExists768(t, w, ws, p) {
			t.Errorf("stale doc %q survived startup scan", p)
		}
	}
	if !docExists768(t, w, ws, live) {
		t.Error("live doc was swept")
	}
	if got := edgeFiles(t, w.db, ws); len(got) != 0 {
		t.Errorf("graph edges of missing file survived sweep: %v", got)
	}
}

// A missing collection root (unmounted volume, removed worktree root) must
// disable the sweep entirely — otherwise every document looks deleted and
// the whole collection is wiped.
func TestScanSweepNeverRunsWhenRootMissing(t *testing.T) {
	w, ws, dir := setupWatchedWorkspace768(t)

	live := write768(t, dir, "live.ts", "export function live() { return 1; }\n")
	scanAll768(t, w)
	if !docExists768(t, w, ws, live) {
		t.Fatal("setup: live doc missing")
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	scanAll768(t, w)

	if !docExists768(t, w, ws, live) {
		t.Error("missing collection root wiped the index — sweep must have been disabled")
	}
}

// A file whose stat fails for reasons other than ENOENT is kept, but the
// more important conservative case is covered structurally: a file that
// still exists on disk is never swept even though the scan admitted it
// unchanged (hash fast path skipped re-indexing).
func TestScanSweepKeepsExistingUnchangedFiles(t *testing.T) {
	w, ws, dir := setupWatchedWorkspace768(t)

	live := write768(t, dir, "live.ts", "export function live() { return 1; }\n")
	scanAll768(t, w)
	sym := seedSymbolDoc768(t, w, ws, live, "live")

	// Second scan over an unchanged tree: nothing may be swept.
	scanAll768(t, w)

	if !docExists768(t, w, ws, live) {
		t.Error("unchanged live doc swept")
	}
	if !docExists768(t, w, ws, sym) {
		t.Error("symbol doc of existing file swept")
	}
}
