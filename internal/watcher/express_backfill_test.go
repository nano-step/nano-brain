package watcher

import (
	"context"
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
		w := &Watcher{collections: map[collectionKey]watchedCollection{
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
	w.finishExpressBackfill("ws", w.expressBackfill["ws"], false)
	w.ResetWorkspaceState(context.Background(), "ws")
	if _, kept := w.expressBackfill["ws"]; kept {
		t.Error("a workspace reset must drop the backoff entry")
	}
}

func TestExpressBackfillStateLifecycleIsRaceFree(t *testing.T) {
	dir := t.TempDir()
	w := &Watcher{collections: map[collectionKey]watchedCollection{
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
			w.ResetWorkspaceState(context.Background(), "ws")
		}()
		go func() {
			defer wg.Done()
			_ = w.UnwatchCollection("ws", dir)
		}()
	}
	wg.Wait()
}

func TestExpressBackfillResetKeepsGuardUntilRunningRunExits(t *testing.T) {
	w := &Watcher{}
	st, ok := w.beginExpressBackfill("ws")
	if !ok {
		t.Fatal("setup: begin failed")
	}
	cancelled := make(chan struct{})
	w.attachExpressBackfillCancel(st, func() { close(cancelled) })

	resetDone := make(chan struct{})
	go func() {
		w.ResetWorkspaceState(context.Background(), "ws")
		close(resetDone)
	}()
	<-cancelled

	if _, ok := w.beginExpressBackfill("ws"); ok {
		t.Error("a reset deleted the in-flight guard: a second run could overlap the one still re-extracting")
	}
	select {
	case <-resetDone:
		t.Error("reset returned while the old run was still running")
	default:
	}

	w.finishExpressBackfill("ws", st, false)
	<-resetDone
	if _, kept := w.expressBackfill["ws"]; kept {
		t.Error("reset must drop the entry once the old run has exited")
	}
	if _, ok := w.beginExpressBackfill("ws"); !ok {
		t.Error("a new run must be able to start after the reset")
	}
}

func TestExpressBackfillResetDrainIsBounded(t *testing.T) {
	old := expressDrainTimeout
	expressDrainTimeout = 20 * time.Millisecond
	t.Cleanup(func() { expressDrainTimeout = old })

	w := &Watcher{}
	st, ok := w.beginExpressBackfill("ws")
	if !ok {
		t.Fatal("setup: begin failed")
	}
	w.attachExpressBackfillCancel(st, func() {})

	w.ResetWorkspaceState(context.Background(), "ws")
	if w.expressBackfill["ws"] == nil || !w.expressBackfill["ws"].running {
		t.Error("a run that did not exit keeps its in-flight marker after the bounded wait")
	}
}
