package watcher

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestExpressBackfillDelayGrowsAndCaps(t *testing.T) {
	oldBase, oldMax := expressBackfillRetry, expressBackfillMax
	expressBackfillRetry, expressBackfillMax = time.Minute, time.Hour
	t.Cleanup(func() { expressBackfillRetry, expressBackfillMax = oldBase, oldMax })

	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour}
	for i, w := range want {
		if got := expressBackfillDelay(i + 1); got != w {
			t.Errorf("delay after %d failures = %v, want %v", i+1, got, w)
		}
	}
}

func TestExpressBackfillRunsOncePerWorkspaceAtATime(t *testing.T) {
	w := &Watcher{}
	var started atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := w.beginExpressBackfill("ws"); ok {
				started.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := started.Load(); got != 1 {
		t.Fatalf("%d concurrent callers started a backfill, want exactly 1", got)
	}
	if _, ok := w.beginExpressBackfill("other"); !ok {
		t.Error("a backfill for one workspace must not block another workspace")
	}
}

func TestExpressBackfillCompletionOwnsBackoffState(t *testing.T) {
	old := expressBackfillRetry
	expressBackfillRetry = time.Hour
	t.Cleanup(func() { expressBackfillRetry = old })
	w := &Watcher{}

	st, ok := w.beginExpressBackfill("ws")
	if !ok {
		t.Fatal("first caller must start")
	}
	if next := w.finishExpressBackfill("ws", st, false); next != time.Hour {
		t.Errorf("retry delay after the first failure = %v, want 1h", next)
	}
	if w.expressBackfill["ws"].failures != 1 || w.expressBackfill["ws"].running {
		t.Errorf("state after a failed run = %+v", *w.expressBackfill["ws"])
	}
	if _, ok := w.beginExpressBackfill("ws"); ok {
		t.Error("a caller inside the backoff window must skip")
	}

	expressBackfillRetry = 0
	st, ok = w.beginExpressBackfill("ws")
	if !ok {
		t.Fatal("a caller after the backoff window must start")
	}
	w.finishExpressBackfill("ws", st, true)
	if _, kept := w.expressBackfill["ws"]; kept {
		t.Error("a complete run must clear the backoff entry")
	}
}

func TestExpressBackfillStaleCompletionAfterUnwatchChangesNothing(t *testing.T) {
	w := &Watcher{}
	stale, _ := w.beginExpressBackfill("ws")
	if err := w.UnwatchWorkspace("ws"); err != nil {
		t.Fatal(err)
	}
	if _, kept := w.expressBackfill["ws"]; kept {
		t.Fatal("UnwatchWorkspace must drop the backoff entry")
	}

	fresh, ok := w.beginExpressBackfill("ws")
	if !ok {
		t.Fatal("a re-added workspace must be able to start")
	}
	w.finishExpressBackfill("ws", stale, false)
	if got := w.expressBackfill["ws"]; got != fresh || got.failures != 0 || !got.running {
		t.Errorf("a stale completion disturbed the new run's state: %+v", got)
	}
	w.finishExpressBackfill("ws", stale, true)
	if w.expressBackfill["ws"] != fresh {
		t.Error("a stale completion removed the new run's entry")
	}
}

func TestExpressBackfillStateClearedOnLastCollectionUnwatchAndReset(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	newWatcher := func() *Watcher {
		w := &Watcher{dirty: map[collectionKey]bool{}, collections: map[collectionKey]watchedCollection{
			{workspaceHash: "ws", dirPath: dir}:   {workspaceHash: "ws", dirPath: dir},
			{workspaceHash: "ws", dirPath: other}: {workspaceHash: "ws", dirPath: other},
		}}
		if _, ok := w.beginExpressBackfill("ws"); !ok {
			t.Fatal("setup: begin failed")
		}
		return w
	}

	w := newWatcher()
	if err := w.UnwatchCollection("ws", dir); err != nil {
		t.Fatal(err)
	}
	if _, kept := w.expressBackfill["ws"]; !kept {
		t.Error("the workspace still has a collection, so its backoff must stay")
	}
	if err := w.UnwatchCollection("ws", other); err != nil {
		t.Fatal(err)
	}
	if _, kept := w.expressBackfill["ws"]; kept {
		t.Error("unwatching the last collection must drop the backoff entry")
	}

	w = newWatcher()
	// A backfill runs under the workspace lease, so the gate exists by now.
	_, release := w.leaseWorkspace(context.Background(), "ws")
	release()
	w.finishExpressBackfill("ws", w.expressBackfill["ws"], false)
	if err := w.ResetWorkspace(context.Background(), "ws", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, kept := w.expressBackfill["ws"]; kept {
		t.Error("a workspace reset must drop the backoff entry")
	}
}

func TestExpressBackfillStateLifecycleIsRaceFree(t *testing.T) {
	dir := t.TempDir()
	w := &Watcher{dirty: map[collectionKey]bool{}, collections: map[collectionKey]watchedCollection{
		{workspaceHash: "ws", dirPath: dir}: {workspaceHash: "ws", dirPath: dir},
	}}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			if st, ok := w.beginExpressBackfill("ws"); ok {
				w.finishExpressBackfill("ws", st, i%2 == 0)
			}
		}()
		go func() {
			defer wg.Done()
			_ = w.ResetWorkspace(context.Background(), "ws", func(context.Context) error { return nil })
		}()
		go func() {
			defer wg.Done()
			_ = w.UnwatchCollection("ws", dir)
		}()
	}
	wg.Wait()
}

func TestResetWorkspaceWaitsForLeaseAndCancelsOnlyThatWorkspace(t *testing.T) {
	w := &Watcher{dirty: map[collectionKey]bool{}}
	ctx, release := w.leaseWorkspace(context.Background(), "ws")
	otherCtx, releaseOther := w.leaseWorkspace(context.Background(), "other")
	defer releaseOther()

	wiped := make(chan struct{})
	resetDone := make(chan error, 1)
	go func() {
		resetDone <- w.ResetWorkspace(context.Background(), "ws", func(context.Context) error {
			close(wiped)
			return nil
		})
	}()
	<-ctx.Done()
	select {
	case <-wiped:
		t.Fatal("reset wiped the workspace while a writer still held its lease")
	default:
	}

	release()
	if err := <-resetDone; err != nil {
		t.Fatal(err)
	}
	if otherCtx.Err() != nil {
		t.Error("a reset cancelled another workspace's lease")
	}
	after, releaseAfter := w.leaseWorkspace(context.Background(), "ws")
	defer releaseAfter()
	if after.Err() != nil {
		t.Error("a lease taken after the reset must not be cancelled")
	}
}

func TestResetWorkspaceOfUnknownWorkspaceKeepsNoGate(t *testing.T) {
	w := &Watcher{dirty: map[collectionKey]bool{}}
	called := false
	if err := w.ResetWorkspace(context.Background(), "unknown", func(context.Context) error { called = true; return nil }); err != nil || !called {
		t.Fatalf("wipe must run: called=%v err=%v", called, err)
	}
	if len(w.gates) != 0 {
		t.Errorf("a reset of a workspace the watcher never leased kept %d gate(s)", len(w.gates))
	}
}

func TestResetCancellationDoesNotWipeHeldLease(t *testing.T) {
	w := &Watcher{dirty: map[collectionKey]bool{}}
	lease, release := w.leaseWorkspace(context.Background(), "ws")
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	wiped := false
	done := make(chan error, 1)
	go func() { done <- w.ResetWorkspace(ctx, "ws", func(context.Context) error { wiped = true; return nil }) }()
	<-lease.Done()
	cancel()
	if err := <-done; !errors.Is(err, ErrResetBusy) {
		t.Fatalf("got %v", err)
	}
	if wiped {
		t.Fatal("wipe ran while writer held the lease")
	}
}

func TestResetWakesOnlyAfterGateOpens(t *testing.T) {
	w := &Watcher{dirty: map[collectionKey]bool{}, hotRegisterCh: make(chan struct{}, 1)}
	_, release := w.leaseWorkspace(context.Background(), "ws")
	release()
	called := false
	beforeResetWake = func() {
		called = true
		_, done, ok := w.tryLeaseWorkspace(context.Background(), "ws")
		if !ok {
			t.Error("reset woke scans before opening its gate")
			return
		}
		done()
	}
	t.Cleanup(func() { beforeResetWake = nil })
	if err := w.ResetWorkspace(context.Background(), "ws", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("missing reset wake")
	}
	select {
	case <-w.hotRegisterCh:
	default:
		t.Fatal("missing wake notification")
	}
}

func TestUnknownResetDoesNotHoldWatcherMutex(t *testing.T) {
	w := &Watcher{dirty: map[collectionKey]bool{}}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- w.ResetWorkspace(context.Background(), "unknown", func(context.Context) error { close(entered); <-release; return nil })
	}()
	<-entered
	registered := make(chan struct{})
	go func() {
		w.mu.Lock()
		w.collections = map[collectionKey]watchedCollection{{workspaceHash: "other"}: {workspaceHash: "other"}}
		w.mu.Unlock()
		close(registered)
	}()
	<-registered
	_, finish, ok := w.tryLeaseWorkspace(context.Background(), "other")
	if !ok {
		t.Fatal("other workspace blocked")
	}
	finish()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestResetWorkspaceWithoutWatcherJustWipes(t *testing.T) {
	var w *Watcher
	called := false
	if err := w.ResetWorkspace(context.Background(), "ws", func(context.Context) error { called = true; return nil }); err != nil || !called {
		t.Fatalf("nil watcher must run the wipe: called=%v err=%v", called, err)
	}
}
