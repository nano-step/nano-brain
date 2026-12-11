//go:build integration

package handlers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/labstack/echo/v4"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/server/handlers"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/nano-brain/nano-brain/internal/watcher"
	"github.com/rs/zerolog"
)

type pausedResetExtractor struct{ entered, release chan struct{} }

func (*pausedResetExtractor) Supports(ext string) bool { return ext == ".js" }
func (e *pausedResetExtractor) ExtractEdges(string, []byte) ([]graph.Edge, error) {
	close(e.entered)
	<-e.release
	return nil, nil
}

func TestResetHandlerCancellationWithPausedWriter(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte("const a = 1;"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: "ws", Name: "ws", Path: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: "ws", ContentHash: "hash", Title: "app.js", Content: "body", SourcePath: filepath.Join(dir, "app.js"), Collection: "code"}); err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	cfg.Storage.MaxFileSize = 1024 * 1024
	ex := &pausedResetExtractor{entered: make(chan struct{}), release: make(chan struct{})}
	w := watcher.New(db, q, zerolog.Nop(), cfg).WithGraphRegistry(graph.NewRegistry(ex), q)
	if err := w.WatchWithFilter("code", dir, "ws", "**/*", nil, []string{".js"}); err != nil {
		t.Fatal(err)
	}
	writerDone := make(chan struct{})
	go func() { w.ReextractEdgesForWorkspace(ctx, "ws"); close(writerDone) }()
	<-ex.entered
	requestCtx, cancel := context.WithCancel(ctx)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/reset-workspace", strings.NewReader(`{"workspace":"ws"}`)).WithContext(requestCtx)
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	e := echo.New()
	done := make(chan error, 1)
	go func() {
		done <- handlers.ResetWorkspace(q, db, w, zerolog.Nop())(e.NewContext(req, httptest.NewRecorder()))
	}()
	cancel()
	err := <-done
	he, ok := err.(*echo.HTTPError)
	if !ok || he.Code != http.StatusServiceUnavailable {
		t.Errorf("got %v, want 503", err)
	}
	count, err := q.CountDocumentsByWorkspace(ctx, "ws")
	if err != nil || count != 1 {
		t.Errorf("documents after cancelled reset: %d, %v", count, err)
	}
	close(ex.release)
	<-writerDone
}

// TestResetWorkspaceDeletesGraphRows covers #782: a reset removes the
// workspace's documents, chunks, graph edges and flowcharts, and leaves
// another workspace's rows alone. It runs without a watcher (serve-only).
func TestResetWorkspaceDeletesGraphRows(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	ctx := context.Background()

	seed := func(ws string) {
		if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: ws, Name: ws, Path: "/data/workspaces/" + ws}); err != nil {
			t.Fatal(err)
		}
		doc, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{
			WorkspaceHash: ws, ContentHash: ws + "-h", Title: "app.js", Content: "body",
			SourcePath: "/data/workspaces/" + ws + "/app.js", Collection: "code",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID: doc.ID, WorkspaceHash: ws, ContentHash: ws + "-c", Content: "body", ChunkType: "code",
		}); err != nil {
			t.Fatal(err)
		}
		if err := q.UpsertGraphEdge(ctx, sqlc.UpsertGraphEdgeParams{
			WorkspaceHash: ws, SourceNode: "app.js::a", TargetNode: "app.js::b", EdgeType: "calls", SourceFile: "app.js", Metadata: []byte(`{}`),
		}); err != nil {
			t.Fatal(err)
		}
		if err := q.UpsertFunctionFlowchart(ctx, sqlc.UpsertFunctionFlowchartParams{
			WorkspaceHash: ws, Entry: "app.js::a", SourceFile: "app.js", StartLine: 1, EndLine: 2, Status: "complete", Cfg: []byte(`{}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(ws string) [4]int {
		var c [4]int
		for i, s := range []string{
			`SELECT count(*) FROM documents WHERE workspace_hash = $1`,
			`SELECT count(*) FROM chunks WHERE workspace_hash = $1`,
			`SELECT count(*) FROM graph_edge_views WHERE workspace_hash = $1`,
			`SELECT count(*) FROM function_flowcharts WHERE workspace_hash = $1`,
		} {
			if err := db.QueryRowContext(ctx, s, ws).Scan(&c[i]); err != nil {
				t.Fatal(err)
			}
		}
		return c
	}
	seed("ws-reset")
	seed("ws-keep")
	if got := count("ws-reset"); got != [4]int{1, 1, 1, 1} {
		t.Fatalf("setup: documents, chunks, edges, flowcharts = %v", got)
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/reset-workspace", strings.NewReader(`{"workspace":"ws-reset"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	if err := handlers.ResetWorkspace(q, db, (*watcher.Watcher)(nil), zerolog.Nop())(e.NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if got := count("ws-reset"); got != [4]int{} {
		t.Errorf("after reset: documents, chunks, edges, flowcharts = %v, want none", got)
	}
	if got := count("ws-keep"); got != [4]int{1, 1, 1, 1} {
		t.Errorf("other workspace: documents, chunks, edges, flowcharts = %v, want untouched", got)
	}
}
