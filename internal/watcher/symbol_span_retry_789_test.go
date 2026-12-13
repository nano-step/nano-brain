package watcher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/symbol"
)

type symbolSpanRetryQuerier struct {
	*mockQuerier
	base           *mockQuerier
	queryFailures  atomic.Int32
	queryCalls     atomic.Int32
	deleteFailures atomic.Int32
}

func (q *symbolSpanRetryQuerier) ListFilesWithStaleSymbolSpans(ctx context.Context, arg sqlc.ListFilesWithStaleSymbolSpansParams) ([]sqlc.ListFilesWithStaleSymbolSpansRow, error) {
	q.queryCalls.Add(1)
	if q.queryFailures.Load() > 0 {
		q.queryFailures.Add(-1)
		return nil, errors.New("temporary stale-span query failure")
	}
	return q.mockQuerier.ListFilesWithStaleSymbolSpans(ctx, arg)
}

func (q *symbolSpanRetryQuerier) DeleteStaleSymbolSpanDocs(ctx context.Context, arg sqlc.DeleteStaleSymbolSpanDocsParams) (int64, error) {
	q.base.deleteStaleCalls.Add(1)
	if q.deleteFailures.Load() > 0 {
		q.deleteFailures.Add(-1)
		return 0, errors.New("temporary stale-span delete failure")
	}
	return 0, nil
}

func newSymbolSpanRetryFixture(t *testing.T) (*Watcher, *symbolSpanRetryQuerier, collectionKey, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "stale.go")
	base := newMockQuerier()
	base.staleRows = []sqlc.ListFilesWithStaleSymbolSpansRow{{FilePath: path, ParentIndexed: false}}
	q := &symbolSpanRetryQuerier{mockQuerier: base, base: base}
	w := New(nil, q, testLogger(), testConfig(100, 3600)).WithSymbolRegistry(symbol.NewRegistry(fakeExtractor{ext: ".go"}))
	if err := w.Watch("code", dir, "ws", "**/*"); err != nil {
		t.Fatal(err)
	}
	return w, q, collectionKey{workspaceHash: "ws", dirPath: dir}, path
}

func TestStartupStaleSpanQueryFailureRemainsPending(t *testing.T) {
	w, q, key, path := newSymbolSpanRetryFixture(t)
	q.queryFailures.Store(1)
	w.startupAdmitted = map[collectionKey]map[string]bool{key: {path: true}}

	w.backfillSymbolSpans(context.Background())

	if w.startupBackfillPending[key] == nil {
		t.Fatal("transient stale-span query failure did not remain pending")
	}
}

func TestPartialStartupScanRetriesSpanRepairWithoutFilesystemEvent(t *testing.T) {
	w, q, key, _ := newSymbolSpanRetryFixture(t)
	if err := os.RemoveAll(key.dirPath); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.startupAdmitted = make(map[collectionKey]map[string]bool)
	w.startupCollectAll = true
	w.mu.Unlock()
	w.processWorkspace(context.Background(), key.workspaceHash, []collectionKey{key}, false, true)
	w.mu.Lock()
	w.startupAdmitted = nil
	w.startupCollectAll = false
	state := w.startupBackfillPending[key]
	w.mu.Unlock()
	if state == nil || state.failures != 1 {
		t.Fatalf("partial startup scan state = %+v, want one scheduled retry", state)
	}
	if err := os.MkdirAll(key.dirPath, 0o700); err != nil {
		t.Fatal(err)
	}

	expireStartupBackfillRetry(w, key)
	w.processDueStartupBackfills(context.Background(), time.Now())

	if q.queryCalls.Load() != 2 || q.base.deleteStaleCalls.Load() == 0 {
		t.Fatalf("retry without filesystem events: queries=%d stale-deletes=%d pending=%+v dirty=%v upserts=%d", q.queryCalls.Load(), q.base.deleteStaleCalls.Load(), w.startupBackfillPending[key], w.dirty, q.base.upsertDocCalls.Load())
	}
	if w.startupBackfillPending[key] != nil {
		t.Fatalf("successful retry retained pending state: %+v", w.startupBackfillPending[key])
	}
}

func TestStaleSpanQueryRetriesUseCappedBackoffAndRecoverWithoutFilesystemEvent(t *testing.T) {
	w, q, key, path := newSymbolSpanRetryFixture(t)
	q.queryFailures.Store(3)
	w.startupAdmitted = map[collectionKey]map[string]bool{key: {path: true}}
	w.backfillSymbolSpans(context.Background())
	if got := w.startupBackfillPending[key].failures; got != 1 {
		t.Fatalf("failures after startup query error = %d, want 1", got)
	}

	expireStartupBackfillRetry(w, key)
	w.processDueStartupBackfills(context.Background(), time.Now())
	if got := w.startupBackfillPending[key].failures; got != 2 {
		t.Fatalf("failures after first retry = %d, want 2", got)
	}
	queries := q.queryCalls.Load()
	w.processDueStartupBackfills(context.Background(), time.Now())
	if q.queryCalls.Load() != queries {
		t.Fatal("retry ran again before its backoff elapsed")
	}

	expireStartupBackfillRetry(w, key)
	w.processDueStartupBackfills(context.Background(), time.Now())
	if got := w.startupBackfillPending[key].failures; got != 3 {
		t.Fatalf("failures after second retry = %d, want 3", got)
	}
	expireStartupBackfillRetry(w, key)
	w.processDueStartupBackfills(context.Background(), time.Now())
	if w.startupBackfillPending[key] != nil || q.base.deleteStaleCalls.Load() == 0 {
		t.Fatalf("successful query retry did not clear/repair: pending=%+v deletes=%d", w.startupBackfillPending[key], q.base.deleteStaleCalls.Load())
	}
}

func TestStartupBackfillRetryDelayCapsAndStateCleansUp(t *testing.T) {
	for failures, want := range map[int]time.Duration{
		1:  time.Minute,
		2:  2 * time.Minute,
		3:  4 * time.Minute,
		7:  time.Hour,
		20: time.Hour,
	} {
		if got := startupBackfillRetryDelay(failures); got != want {
			t.Errorf("retry delay after %d failures = %v, want %v", failures, got, want)
		}
	}

	w, q, key, path := newSymbolSpanRetryFixture(t)
	q.queryFailures.Store(1)
	w.startupAdmitted = map[collectionKey]map[string]bool{key: {path: true}}
	w.backfillSymbolSpans(context.Background())
	if w.startupBackfillPending[key] == nil {
		t.Fatal("test setup did not create pending retry")
	}
	if err := w.UnwatchCollection(key.workspaceHash, key.dirPath); err != nil {
		t.Fatal(err)
	}
	if w.startupBackfillPending[key] != nil {
		t.Fatal("unwatch retained pending startup repair state")
	}

	w, q, key, path = newSymbolSpanRetryFixture(t)
	q.queryFailures.Store(1)
	w.startupAdmitted = map[collectionKey]map[string]bool{key: {path: true}}
	w.backfillSymbolSpans(context.Background())
	if err := w.ResetWorkspace(context.Background(), key.workspaceHash, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if w.startupBackfillPending[key] != nil {
		t.Fatal("successful reset retained pending startup repair state")
	}
}

type scriptedSpanExtractor struct {
	failures atomic.Int32
	calls    atomic.Int32
}

func (e *scriptedSpanExtractor) Supports(ext string) bool { return ext == ".go" }

func (e *scriptedSpanExtractor) Extract(filePath string, _ []byte) ([]symbol.Symbol, error) {
	e.calls.Add(1)
	if e.failures.Load() > 0 {
		e.failures.Add(-1)
		return nil, errors.New("temporary extraction failure")
	}
	return []symbol.Symbol{{Name: "Foo", Kind: symbol.KindFunction, File: filePath, Signature: "func Foo()", Language: "go"}}, nil
}

func TestAdmittingCachedScanRecoversSpanRepairInBothGraphModes(t *testing.T) {
	for _, graphEnabled := range []bool{false, true} {
		name := "graph-disabled"
		if graphEnabled {
			name = "graph-enabled"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "cached.go")
			if err := os.WriteFile(path, []byte("package cached\nfunc Foo() {}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			base := newMockQuerier()
			base.staleRows = []sqlc.ListFilesWithStaleSymbolSpansRow{{FilePath: path, ParentIndexed: true}}
			q := &symbolSpanRetryQuerier{mockQuerier: base, base: base}
			extractor := &scriptedSpanExtractor{}
			w := New(nil, q, testLogger(), testConfig(100, 3600)).WithSymbolRegistry(symbol.NewRegistry(extractor))
			if err := w.Watch("code", dir, "ws", "**/*"); err != nil {
				t.Fatal(err)
			}
			key := collectionKey{workspaceHash: "ws", dirPath: dir}
			w.processFile(context.Background(), w.collections[key], path)
			if graphEnabled {
				w.WithGraphRegistry(graph.NewRegistry(), &mockGraphQuerier{})
			}
			primedLookups := base.getDocBySourcePathCalls.Load()
			primedExtractions := extractor.calls.Load()
			w.mu.Lock()
			w.startupCollectAll = true
			w.startupAdmitted = make(map[collectionKey]map[string]bool)
			w.mu.Unlock()
			q.queryFailures.Store(1)
			w.processWorkspace(context.Background(), key.workspaceHash, []collectionKey{key}, false, true)
			w.backfillSymbolSpans(context.Background())
			w.mu.Lock()
			state := w.startupBackfillPending[key]
			admitted := w.startupAdmitted[key][path]
			w.mu.Unlock()
			if state == nil || state.failures != 1 || !admitted {
				t.Fatalf("failed span query state=%+v admitted=%v", state, admitted)
			}
			if got := extractor.calls.Load(); got != primedExtractions {
				t.Fatalf("the admitting production scan missed the cached file: extractor calls=%d", extractor.calls.Load())
			}
			if got := base.getDocBySourcePathCalls.Load(); got != primedLookups {
				t.Fatalf("production scan missed cache: document lookups=%d, primed=%d", got, primedLookups)
			}
			after, err := os.Stat(path)
			if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("file fingerprint changed during test: before=%v after=%v err=%v", before, after, err)
			}

			q.queryFailures.Store(0)
			extractor.failures.Store(1)
			expireStartupBackfillRetry(w, key)
			w.processDueStartupBackfills(context.Background(), time.Now())
			if w.startupBackfillPending[key] == nil || base.deleteStaleCalls.Load() != 0 {
				t.Fatalf("transient extraction failure cleared retry or deleted stale docs: pending=%+v deletes=%d", w.startupBackfillPending[key], base.deleteStaleCalls.Load())
			}
			queries := q.queryCalls.Load()
			w.processDueStartupBackfills(context.Background(), time.Now())
			if q.queryCalls.Load() != queries {
				t.Fatal("retry ran before backoff elapsed")
			}
			expireStartupBackfillRetry(w, key)
			w.processDueStartupBackfills(context.Background(), time.Now())
			if w.startupBackfillPending[key] != nil || base.deleteStaleCalls.Load() != 1 {
				t.Fatalf("recovered zero-row delete did not complete retry: pending=%+v deletes=%d", w.startupBackfillPending[key], base.deleteStaleCalls.Load())
			}
			queries = q.queryCalls.Load()
			w.processDueStartupBackfills(context.Background(), time.Now())
			if q.queryCalls.Load() != queries {
				t.Fatal("completed retry ran again on next due tick")
			}
			after, err = os.Stat(path)
			if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("file fingerprint changed during recovery: before=%v after=%v err=%v", before, after, err)
			}
		})
	}
}

func TestStaleSpanDeleteErrorRetainsRetryButZeroRowsCompletes(t *testing.T) {
	w, q, key, path := newSymbolSpanRetryFixture(t)
	q.base.staleRows = []sqlc.ListFilesWithStaleSymbolSpansRow{{FilePath: path, ParentIndexed: false}}
	q.queryFailures.Store(1)
	w.startupAdmitted = map[collectionKey]map[string]bool{key: {path: true}}
	w.backfillSymbolSpans(context.Background())
	q.deleteFailures.Store(1)
	expireStartupBackfillRetry(w, key)
	w.processDueStartupBackfills(context.Background(), time.Now())
	if w.startupBackfillPending[key] == nil || q.base.deleteStaleCalls.Load() != 1 {
		t.Fatalf("delete error did not retain retry: pending=%+v deletes=%d", w.startupBackfillPending[key], q.base.deleteStaleCalls.Load())
	}
	expireStartupBackfillRetry(w, key)
	w.processDueStartupBackfills(context.Background(), time.Now())
	if w.startupBackfillPending[key] != nil || q.base.deleteStaleCalls.Load() != 2 {
		t.Fatalf("successful zero-row deletion did not clear retry: pending=%+v deletes=%d", w.startupBackfillPending[key], q.base.deleteStaleCalls.Load())
	}
}

func TestStableUnsupportedSpanSkipDoesNotScheduleRetry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "readme.txt")
	if err := os.WriteFile(path, []byte("stable skip"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := newMockQuerier()
	base.staleRows = []sqlc.ListFilesWithStaleSymbolSpansRow{{FilePath: path, ParentIndexed: true}}
	q := &symbolSpanRetryQuerier{mockQuerier: base, base: base}
	w := New(nil, q, testLogger(), testConfig(100, 3600)).WithSymbolRegistry(symbol.NewRegistry(fakeExtractor{ext: ".go"}))
	if err := w.Watch("code", dir, "ws", "**/*"); err != nil {
		t.Fatal(err)
	}
	key := collectionKey{workspaceHash: "ws", dirPath: dir}
	w.startupAdmitted = map[collectionKey]map[string]bool{key: {path: true}}
	w.backfillSymbolSpans(context.Background())
	if w.startupBackfillPending[key] != nil || base.deleteStaleCalls.Load() != 0 {
		t.Fatalf("stable unsupported file scheduled retry or deleted spans: pending=%+v deletes=%d", w.startupBackfillPending[key], base.deleteStaleCalls.Load())
	}
}

func expireStartupBackfillRetry(w *Watcher, key collectionKey) {
	w.mu.Lock()
	defer w.mu.Unlock()
	state := w.startupBackfillPending[key]
	if state != nil {
		state.last = time.Now().Add(-startupBackfillRetryDelay(state.failures))
	}
}
