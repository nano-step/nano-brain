//go:build integration

package watcher

import (
	"context"
	"sync"
	"testing"

	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
)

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

	if err := f.w.ResetWorkspace(ctx, f.ws, wipeWorkspace(f.q, f.ws)); err != nil {
		t.Fatal(err)
	}
	if got := countIndex(t, f, f.ws); got != (indexCounts{}) {
		t.Fatalf("after reset: %+v, want nothing left", got)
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
	if otherBefore.docs == 0 || otherBefore.edges == 0 || otherBefore.cached == 0 {
		t.Fatalf("setup: %+v", otherBefore)
	}

	if err := f.w.ResetWorkspace(ctx, f.ws, wipeWorkspace(f.q, f.ws)); err != nil {
		t.Fatal(err)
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
