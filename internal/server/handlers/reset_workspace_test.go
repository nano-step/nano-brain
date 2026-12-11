package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/nano-brain/nano-brain/internal/server/handlers"
	"github.com/nano-brain/nano-brain/internal/watcher"
	"github.com/rs/zerolog"
)

type mockResetQuerier struct {
	countFn        func(ctx context.Context, hash string) (int64, error)
	delDocsFn      func(ctx context.Context, hash string) error
	delWsFn        func(ctx context.Context, hash string) error
	docDelCalled   bool
	wsDelCalled    bool
	graphDelCalled bool
	flowDelCalled  bool
}

func (m *mockResetQuerier) DeleteGraphEdgesByWorkspace(ctx context.Context, hash string) error {
	m.graphDelCalled = true
	return nil
}

func (m *mockResetQuerier) DeleteAllFunctionFlowcharts(ctx context.Context, hash string) error {
	m.flowDelCalled = true
	return nil
}

type recordingResetter struct{ wiped bool }

type busyResetter struct{}

func (busyResetter) ResetWorkspace(context.Context, string, func(context.Context) error) error {
	return watcher.ErrResetBusy
}

func TestResetWorkspaceBusyReturnsServiceUnavailable(t *testing.T) {
	q := &mockResetQuerier{}
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/reset", strings.NewReader(`{"workspace":"ws"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	err := handlers.ResetWorkspace(q, nil, busyResetter{}, zerolog.Nop())(e.NewContext(req, httptest.NewRecorder()))
	he, ok := err.(*echo.HTTPError)
	if !ok || he.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %v, want 503", err)
	}
	if q.docDelCalled || q.graphDelCalled || q.flowDelCalled {
		t.Fatal("busy reset wiped data")
	}
}

func (r *recordingResetter) ResetWorkspace(ctx context.Context, ws string, wipe func(context.Context) error) error {
	err := wipe(ctx)
	r.wiped = err == nil
	return err
}

func (m *mockResetQuerier) CountDocumentsByWorkspace(ctx context.Context, hash string) (int64, error) {
	if m.countFn != nil {
		return m.countFn(ctx, hash)
	}
	return 5, nil
}

func (m *mockResetQuerier) DeleteDocumentsByWorkspace(ctx context.Context, hash string) error {
	m.docDelCalled = true
	if m.delDocsFn != nil {
		return m.delDocsFn(ctx, hash)
	}
	return nil
}

func (m *mockResetQuerier) DeleteWorkspace(ctx context.Context, hash string) error {
	m.wsDelCalled = true
	if m.delWsFn != nil {
		return m.delWsFn(ctx, hash)
	}
	return nil
}

func (m *mockResetQuerier) DeleteCodeSummarizationUsageByWorkspace(ctx context.Context, hash string) error {
	return nil
}

func (m *mockResetQuerier) DeleteCodeSummarizationFailuresByWorkspace(ctx context.Context, hash string) error {
	return nil
}

func TestResetWorkspace_NonTxPath(t *testing.T) {
	q := &mockResetQuerier{}
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/reset", strings.NewReader(`{"workspace":"ws1"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	h := handlers.ResetWorkspace(q, nil, nil, zerolog.Nop())
	if err := h(c); err != nil {
		t.Fatalf("handler returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
	if !q.docDelCalled || !q.graphDelCalled || !q.flowDelCalled {
		t.Errorf("expected documents, graph edges and flowcharts deleted: docs=%v graph=%v flow=%v", q.docDelCalled, q.graphDelCalled, q.flowDelCalled)
	}
	if q.wsDelCalled {
		t.Errorf("workspace should NOT be deleted: ws=%v", q.wsDelCalled)
	}
	var resp map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp["workspace"] != "ws1" {
		t.Errorf("workspace mismatch: %v", resp["workspace"])
	}
}

func TestResetWorkspace_RunsWipeThroughWatcher(t *testing.T) {
	for name, fw := range map[string]handlers.WorkspaceResetter{
		"watcher":                 &recordingResetter{},
		"serve-only nil *Watcher": (*watcher.Watcher)(nil),
	} {
		t.Run(name, func(t *testing.T) {
			q := &mockResetQuerier{}
			e := echo.New()
			req := httptest.NewRequest(http.MethodPost, "/reset", strings.NewReader(`{"workspace":"ws1"}`))
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			rec := httptest.NewRecorder()
			if err := handlers.ResetWorkspace(q, nil, fw, zerolog.Nop())(e.NewContext(req, rec)); err != nil {
				t.Fatalf("handler returned error: %v", err)
			}
			if rec.Code != http.StatusOK || !q.docDelCalled || !q.graphDelCalled || !q.flowDelCalled {
				t.Errorf("code=%d docs=%v graph=%v flow=%v", rec.Code, q.docDelCalled, q.graphDelCalled, q.flowDelCalled)
			}
			if r, ok := fw.(*recordingResetter); ok && !r.wiped {
				t.Error("the wipe did not run inside the watcher's ResetWorkspace")
			}
		})
	}
}

func TestResetWorkspace_MissingWorkspace(t *testing.T) {
	q := &mockResetQuerier{}
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/reset", strings.NewReader(`{}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	h := handlers.ResetWorkspace(q, nil, nil, zerolog.Nop())
	err := h(c)
	if err == nil {
		t.Fatal("expected error for missing workspace")
	}
	if he, ok := err.(*echo.HTTPError); !ok || he.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %v", err)
	}
}
