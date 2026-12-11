//go:build integration

package watcher

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/symbol"
	"github.com/rs/zerolog"
)

type startupResetQuerier struct {
	*sqlc.Queries
	backfill chan string
	upserts  chan sqlc.UpsertDocumentBySourcePathParams
}

func (q *startupResetQuerier) ListFilesWithStaleSymbolSpans(ctx context.Context, p sqlc.ListFilesWithStaleSymbolSpansParams) ([]sqlc.ListFilesWithStaleSymbolSpansRow, error) {
	rows, err := q.Queries.ListFilesWithStaleSymbolSpans(ctx, p)
	q.backfill <- p.WorkspaceHash
	return rows, err
}

func (q *startupResetQuerier) UpsertDocumentBySourcePath(ctx context.Context, p sqlc.UpsertDocumentBySourcePathParams) (sqlc.UpsertDocumentBySourcePathRow, error) {
	row, err := q.Queries.UpsertDocumentBySourcePath(ctx, p)
	q.upserts <- p
	return row, err
}

func TestRunStartupSkipsResetWorkspaceAndProcessesEvents(t *testing.T) {
	f := newMountFixture(t, map[string]string{}, zerolog.Nop())
	ctx := context.Background()
	const wsA, wsB = "!startup-reset-a", "startup-reset-b"
	dirA, dirB := t.TempDir(), t.TempDir()
	pathA, pathB := filepath.Join(dirA, "app.js"), filepath.Join(dirB, "app.js")
	for _, path := range []string{pathA, pathB} {
		if err := os.WriteFile(path, []byte("function before() {}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dirA, "package.json"), []byte(`{"dependencies":{"express":"^4.0.0"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []struct{ hash, dir string }{{wsA, dirA}, {wsB, dirB}} {
		if _, err := f.q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: ws.hash, Name: ws.hash, Path: ws.dir}); err != nil {
			t.Fatal(err)
		}
	}
	missingPath := filepath.Join(dirA, "missing.js")
	if _, err := f.q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: wsA, SourcePath: missingPath, Collection: "code", Title: "missing.js", Content: "old", ContentHash: "old"}); err != nil {
		t.Fatal(err)
	}
	q := &startupResetQuerier{Queries: f.q, backfill: make(chan string, 16), upserts: make(chan sqlc.UpsertDocumentBySourcePathParams, 128)}
	js, err := symbol.NewJavaScriptExtractor()
	if err != nil {
		t.Fatal(err)
	}
	w := New(f.db, q, zerolog.Nop(), config.Config{Watcher: config.WatcherConfig{DebounceMs: 1, ReindexInterval: 3600}, Storage: config.StorageConfig{MaxFileSize: 1 << 20}}).WithSymbolRegistry(symbol.NewRegistry(js)).WithGraphRegistry(f.w.graphRegistry, f.q).WithFrameworkDetector(f.w.frameworkDetector)
	for _, ws := range []struct{ hash, dir string }{{wsA, dirA}, {wsB, dirB}} {
		if err := w.Watch("code", ws.dir, ws.hash, "**/*"); err != nil {
			t.Fatal(err)
		}
	}
	w.mu.Lock()
	keyA := collectionKey{workspaceHash: wsA, dirPath: dirA}
	colA := w.collections[keyA]
	colA.detectedFrameworks = []string{"express"}
	w.collections[keyA] = colA
	w.mu.Unlock()
	entered, resume := make(chan struct{}), make(chan struct{})
	var resumeOnce sync.Once
	resetDone := make(chan error, 1)
	go func() {
		defer close(resetDone)
		resetDone <- w.ResetWorkspace(ctx, wsA, func(ctx context.Context) error { close(entered); <-resume; return wipeWorkspace(f.q, wsA)(ctx) })
	}()
	<-entered
	runCtx, cancel := context.WithCancel(ctx)
	runDone := make(chan error, 1)
	go func() { runDone <- w.Run(runCtx) }()
	t.Cleanup(func() { resumeOnce.Do(func() { close(resume) }); <-resetDone; cancel(); <-runDone })
	waitFor := func(ch <-chan string, want string) {
		t.Helper()
		for {
			select {
			case got := <-ch:
				if got == want {
					return
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("timed out waiting for %s", want)
			}
		}
	}
	waitFor(q.backfill, wsB)
	if _, err := f.q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{WorkspaceHash: wsA, SourcePath: missingPath}); err != nil {
		t.Fatalf("skipped initial scan swept workspace A: %v", err)
	}
	if got := countIndex(t, f, wsA); got.edges != 0 {
		t.Fatalf("skipped startup wrote graph marker: %+v", got)
	}
	if err := os.WriteFile(pathB, []byte("function after() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	seen := make(chan string, 1)
	go func() {
		for p := range q.upserts {
			if p.WorkspaceHash == wsB && p.Title == "after" {
				seen <- wsB
				return
			}
		}
	}()
	waitFor(seen, wsB)
	resumeOnce.Do(func() { close(resume) })
	if err := <-resetDone; err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case p := <-q.upserts:
			if p.WorkspaceHash == wsA && p.Title == "before" {
				return
			}
		case <-time.After(10 * time.Second):
			t.Fatal("workspace A was not indexed after reset")
		}
	}
}

// wipeWorkspace is the reset handler's delete set for one workspace.
func wipeWorkspace(q *sqlc.Queries, ws string) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := q.DeleteDocumentsByWorkspace(ctx, ws); err != nil {
			return err
		}
		if err := q.DeleteGraphEdgesByWorkspace(ctx, ws); err != nil {
			return err
		}
		return q.DeleteAllFunctionFlowcharts(ctx, ws)
	}
}

type indexCounts struct{ docs, chunks, edges, flowcharts, cached int }

func countIndex(t *testing.T, f mountFixture, ws string) indexCounts {
	t.Helper()
	var c indexCounts
	for _, s := range []struct {
		dst *int
		sql string
	}{
		{&c.docs, `SELECT count(*) FROM documents WHERE workspace_hash = $1`},
		{&c.chunks, `SELECT count(*) FROM chunks WHERE workspace_hash = $1`},
		{&c.edges, `SELECT count(*) FROM graph_edge_views WHERE workspace_hash = $1`},
		{&c.flowcharts, `SELECT count(*) FROM function_flowcharts WHERE workspace_hash = $1`},
	} {
		if err := f.db.QueryRowContext(context.Background(), s.sql, ws).Scan(s.dst); err != nil {
			t.Fatal(err)
		}
	}
	f.w.fileCacheMu.RLock()
	for _, byWorkspace := range f.w.fileCache {
		if _, ok := byWorkspace[ws]; ok {
			c.cached++
		}
	}
	f.w.fileCacheMu.RUnlock()
	return c
}

func seedResetFlowchart(t *testing.T, q *sqlc.Queries, ws string) {
	t.Helper()
	if err := q.UpsertFunctionFlowchart(context.Background(), sqlc.UpsertFunctionFlowchartParams{
		WorkspaceHash: ws, Entry: "api/app.js::main", SourceFile: "api/app.js",
		StartLine: 1, EndLine: 2, Status: "complete", Cfg: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResetWorkspaceReindexesUnchangedFilesWithoutRestart(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	f.w.processAll(ctx)
	seedResetFlowchart(t, f.q, f.ws)
	before := countIndex(t, f, f.ws)
	if before.docs == 0 || before.chunks == 0 || before.edges == 0 || before.flowcharts == 0 || before.cached == 0 {
		t.Fatalf("setup: %+v", before)
	}
	if _, ok := f.w.aliasIndexes.Load(collectionKey{workspaceHash: f.ws, dirPath: watchedCollection{dirPath: f.root}.withRealRoot().dirPath}); !ok {
		t.Fatal("setup: the scan did not build an alias map")
	}

	if err := f.w.ResetWorkspace(ctx, f.ws, wipeWorkspace(f.q, f.ws)); err != nil {
		t.Fatal(err)
	}
	if got := countIndex(t, f, f.ws); got != (indexCounts{}) {
		t.Fatalf("after reset: %+v, want nothing left", got)
	}
	realRoot := watchedCollection{dirPath: f.root}.withRealRoot().dirPath
	if _, ok := f.w.aliasIndexes.Load(collectionKey{workspaceHash: f.ws, dirPath: realRoot}); ok {
		t.Error("the alias map survived the reset, so a changed tsconfig alias would not be picked up")
	}

	f.w.processDirty(ctx)
	after := countIndex(t, f, f.ws)
	if after.docs != before.docs || after.chunks != before.chunks || after.edges != before.edges || after.cached != before.cached {
		t.Errorf("next scan without restart: %+v, want %+v (flowcharts aside)", after, before)
	}
}

func TestResetWorkspaceDrainsStalledScanWriter(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ex := &blockingExtractor{entered: make(chan struct{}), release: make(chan struct{})}
	f.w.WithGraphRegistry(graph.NewRegistry(ex), f.q)
	ctx := context.Background()
	seedResetFlowchart(t, f.q, f.ws)

	scanDone := make(chan struct{})
	go func() {
		f.w.processAll(ctx)
		close(scanDone)
	}()
	<-ex.entered

	started := gateResetStarted(f.w, f.ws)
	wiped := make(chan struct{})
	resetDone := make(chan error, 1)
	go func() {
		resetDone <- f.w.ResetWorkspace(ctx, f.ws, func(ctx context.Context) error {
			close(wiped)
			return wipeWorkspace(f.q, f.ws)(ctx)
		})
	}()
	<-started
	select {
	case <-wiped:
		t.Fatal("reset wiped while the scan writer was stalled")
	default:
	}

	close(ex.release)
	<-scanDone
	if err := <-resetDone; err != nil {
		t.Fatal(err)
	}
	if got := countIndex(t, f, f.ws); got != (indexCounts{}) {
		t.Errorf("a scan stalled across the reset left %+v behind", got)
	}
}

func TestResetWorkspaceDrainsStalledMarkerWrite(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	if _, err := f.db.ExecContext(ctx, `DELETE FROM graph_edges ge USING graph_nodes sf
		WHERE ge.workspace_id = resolve_workspace_short_id($1) AND ge.source_file_id = sf.id AND sf.node_key = $2`,
		f.ws, expressVersionFile); err != nil {
		t.Fatal(err)
	}

	paused, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var runCtx context.Context
	beforeExpressVersionWrite = func(ctx context.Context) {
		once.Do(func() {
			runCtx = ctx
			close(paused)
			<-resume
		})
	}
	t.Cleanup(func() { beforeExpressVersionWrite = nil })

	runDone := make(chan struct{})
	go func() {
		// The tick's Express pass finds no marker and runs the backfill.
		f.w.processWorkspace(ctx, f.ws, nil, false, false)
		close(runDone)
	}()
	<-paused

	resetDone := make(chan error, 1)
	go func() { resetDone <- f.w.ResetWorkspace(ctx, f.ws, wipeWorkspace(f.q, f.ws)) }()
	<-runCtx.Done()

	close(resume)
	<-runDone
	if err := <-resetDone; err != nil {
		t.Fatal(err)
	}
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("a marker write stalled across the reset survived it")
	}
	if got := countIndex(t, f, f.ws); got != (indexCounts{}) {
		t.Errorf("a backfill stalled across the reset left %+v behind", got)
	}
}

func TestProcessWorkspaceScansTheCurrentRegistration(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	key := collectionKey{workspaceHash: f.ws, dirPath: f.root}
	// The tick captured the key while the collection was still "code"; a
	// rename re-registers it before the scan runs.
	if err := f.w.UnwatchCollection(f.ws, f.root); err != nil {
		t.Fatal(err)
	}
	if err := f.w.WatchWithFilter("renamed", f.root, f.ws, "**/*", nil, []string{".js"}); err != nil {
		t.Fatal(err)
	}
	f.w.processWorkspace(ctx, f.ws, []collectionKey{key}, false, false)
	var oldName, newName int
	if err := f.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE collection = 'code'), count(*) FILTER (WHERE collection = 'renamed') FROM documents WHERE workspace_hash = $1`, f.ws).Scan(&oldName, &newName); err != nil {
		t.Fatal(err)
	}
	if oldName != 0 || newName == 0 {
		t.Errorf("documents under the old name = %d, under the new name = %d", oldName, newName)
	}
}

func TestResetWorkspaceLeavesWorkspaceSharingPathsUntouched(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	const other = "reset-782-other-workspace"
	if _, err := f.q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: other, Path: f.root, Name: "other"}); err != nil {
		t.Fatal(err)
	}
	if err := f.w.WatchWithFilter("code", f.root, other, "**/*", nil, []string{".js"}); err != nil {
		t.Fatal(err)
	}
	f.w.processAll(ctx)
	seedResetFlowchart(t, f.q, other)
	otherBefore := countIndex(t, f, other)
	aliasKey := collectionKey{workspaceHash: other, dirPath: watchedCollection{dirPath: f.root}.withRealRoot().dirPath}
	aliasBefore, ok := f.w.aliasIndexes.Load(aliasKey)
	if !ok {
		t.Fatal("other workspace alias cache missing")
	}
	if otherBefore.docs == 0 || otherBefore.edges == 0 || otherBefore.cached == 0 {
		t.Fatalf("setup: %+v", otherBefore)
	}

	if err := f.w.ResetWorkspace(ctx, f.ws, wipeWorkspace(f.q, f.ws)); err != nil {
		t.Fatal(err)
	}
	if aliasAfter, ok := f.w.aliasIndexes.Load(aliasKey); !ok || aliasAfter != aliasBefore {
		t.Error("reset evicted the other workspace alias cache")
	}
	if got := countIndex(t, f, other); got != otherBefore {
		t.Errorf("resetting one workspace changed the other: %+v, want %+v", got, otherBefore)
	}
	f.w.mu.Lock()
	for key := range f.w.dirty {
		if key.workspaceHash == other {
			t.Error("the other workspace was marked for re-index")
		}
	}
	f.w.mu.Unlock()
	if got := countIndex(t, f, f.ws); got != (indexCounts{}) {
		t.Errorf("reset workspace kept %+v", got)
	}
}

func TestDirtyScanSkipsResetAndIndexesOtherWorkspace(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	const blocked = "!blocked"
	key := collectionKey{workspaceHash: blocked, dirPath: f.root}
	f.w.mu.Lock()
	f.w.collections[key] = watchedCollection{workspaceHash: blocked, dirPath: f.root}
	f.w.dirty[key] = true
	f.w.dirty[collectionKey{workspaceHash: f.ws, dirPath: f.root}] = true
	f.w.mu.Unlock()
	entered, resume, resetDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		resetDone <- f.w.ResetWorkspace(ctx, blocked, func(context.Context) error { close(entered); <-resume; return nil })
	}()
	<-entered
	scanDone := make(chan struct{})
	go func() { f.w.processDirty(ctx); close(scanDone) }()
	<-scanDone
	if got := countIndex(t, f, f.ws); got.docs == 0 {
		t.Fatal("other workspace did not scan")
	}
	f.w.mu.Lock()
	dirty := f.w.dirty[key]
	f.w.mu.Unlock()
	if !dirty {
		t.Error("blocked workspace was not left dirty")
	}
	close(resume)
	if err := <-resetDone; err != nil {
		t.Fatal(err)
	}
}

func TestUnknownResetAllowsOtherRegistrationAndScan(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	entered, resume, resetDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		resetDone <- f.w.ResetWorkspace(ctx, "unknown", func(context.Context) error { close(entered); <-resume; return nil })
	}()
	<-entered
	scanDone := make(chan error, 1)
	go func() {
		if err := f.w.WatchWithFilter("code", f.root, f.ws, "**/*", nil, []string{".js"}); err != nil {
			scanDone <- err
			return
		}
		f.w.processAll(ctx)
		scanDone <- nil
	}()
	if err := <-scanDone; err != nil {
		t.Fatal(err)
	}
	if got := countIndex(t, f, f.ws); got.docs == 0 {
		t.Fatal("other workspace did not scan")
	}
	close(resume)
	if err := <-resetDone; err != nil {
		t.Fatal(err)
	}
}
