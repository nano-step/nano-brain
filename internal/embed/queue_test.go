package embed

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nano-brain/nano-brain/internal/eventbus"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
)

type mockEmbedder struct {
	mu      sync.Mutex
	embedFn func(ctx context.Context, text string) ([]float32, error)
	calls   int
}

type mockPublisher struct {
	events []eventbus.Event
}

func (m *mockPublisher) Publish(event eventbus.Event) {
	m.events = append(m.events, event)
}

func (m *mockEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	if m.embedFn != nil {
		return m.embedFn(ctx, text)
	}
	return []float32{0.1, 0.2, 0.3}, nil
}

func (m *mockEmbedder) Dimension() int { return 3 }

func (m *mockEmbedder) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

type mockQuerier struct {
	mu                              sync.Mutex
	getChunkByIDFn                  func(ctx context.Context, id uuid.UUID) (sqlc.GetChunkByIDRow, error)
	getPendingChunksAllWorkspacesFn func(ctx context.Context, arg sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error)
	getFailedChunksAllWorkspacesFn  func(ctx context.Context, limit int32) ([]uuid.UUID, error)
	pendingStore                    []scanTestRow
	failedStore                     []uuid.UUID
	pendingParams                   []sqlc.GetPendingChunksAllWorkspacesParams
	failedCalls                     int
	insertEmbeddingFn               func(ctx context.Context, arg sqlc.InsertEmbeddingParams) (sqlc.Embedding, error)
	markChunkEmbeddedFn             func(ctx context.Context, arg sqlc.MarkChunkEmbeddedParams) error
	markChunkEmbedFailedFn          func(ctx context.Context, arg sqlc.MarkChunkEmbedFailedParams) error
	insertEmbeddingCalls            int
	markChunkEmbeddedCalls          int
	markChunkEmbedFailedCalls       int
}

func (m *mockQuerier) GetChunkByID(ctx context.Context, id uuid.UUID) (sqlc.GetChunkByIDRow, error) {
	if m.getChunkByIDFn != nil {
		return m.getChunkByIDFn(ctx, id)
	}
	return sqlc.GetChunkByIDRow{
		ID:            id,
		WorkspaceHash: "ws1",
		Content:       "test content",
	}, nil
}

func (m *mockQuerier) GetPendingChunksAllWorkspaces(ctx context.Context, arg sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
	m.mu.Lock()
	m.pendingParams = append(m.pendingParams, arg)
	m.mu.Unlock()
	if m.getPendingChunksAllWorkspacesFn != nil {
		return m.getPendingChunksAllWorkspacesFn(ctx, arg)
	}
	var out []sqlc.GetPendingChunksAllWorkspacesRow
	for _, r := range m.pendingStore {
		if !scanRowAfterCursor(r, arg.AfterCreatedAt, arg.AfterID) {
			continue
		}
		out = append(out, sqlc.GetPendingChunksAllWorkspacesRow{ID: r.id, CreatedAt: r.createdAt})
		if int32(len(out)) >= arg.Lim {
			break
		}
	}
	return out, nil
}

func (m *mockQuerier) GetFailedChunksAllWorkspaces(ctx context.Context, limit int32) ([]uuid.UUID, error) {
	m.mu.Lock()
	m.failedCalls++
	m.mu.Unlock()
	if m.getFailedChunksAllWorkspacesFn != nil {
		return m.getFailedChunksAllWorkspacesFn(ctx, limit)
	}
	n := int(limit)
	if n > len(m.failedStore) {
		n = len(m.failedStore)
	}
	return m.failedStore[:n], nil
}

func (m *mockQuerier) recordedPendingParams() []sqlc.GetPendingChunksAllWorkspacesParams {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]sqlc.GetPendingChunksAllWorkspacesParams(nil), m.pendingParams...)
}

func (m *mockQuerier) recordedFailedCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failedCalls
}

type scanTestRow struct {
	id        uuid.UUID
	createdAt time.Time
}

func sortedScanRows(n int, sharedTS int) []scanTestRow {
	rows := make([]scanTestRow, 0, n)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		ts := base.Add(time.Duration(i) * time.Second)
		if i < sharedTS {
			ts = base
		}
		rows = append(rows, scanTestRow{id: uuid.New(), createdAt: ts})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].createdAt.Equal(rows[j].createdAt) {
			return rows[i].id.String() < rows[j].id.String()
		}
		return rows[i].createdAt.Before(rows[j].createdAt)
	})
	return rows
}

func scanRowAfterCursor(r scanTestRow, afterTS time.Time, afterID uuid.UUID) bool {
	if r.createdAt.After(afterTS) {
		return true
	}
	if r.createdAt.Equal(afterTS) && r.id.String() > afterID.String() {
		return true
	}
	return false
}

var scanRowBaseTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func pendRows(ids ...uuid.UUID) []sqlc.GetPendingChunksAllWorkspacesRow {
	rows := make([]sqlc.GetPendingChunksAllWorkspacesRow, len(ids))
	for i, id := range ids {
		rows[i] = sqlc.GetPendingChunksAllWorkspacesRow{ID: id, CreatedAt: scanRowBaseTime}
	}
	return rows
}

func (m *mockQuerier) InsertEmbedding(ctx context.Context, arg sqlc.InsertEmbeddingParams) (sqlc.Embedding, error) {
	m.mu.Lock()
	m.insertEmbeddingCalls++
	m.mu.Unlock()
	if m.insertEmbeddingFn != nil {
		return m.insertEmbeddingFn(ctx, arg)
	}
	return sqlc.Embedding{}, nil
}

func (m *mockQuerier) MarkChunkEmbedded(ctx context.Context, arg sqlc.MarkChunkEmbeddedParams) error {
	m.mu.Lock()
	m.markChunkEmbeddedCalls++
	m.mu.Unlock()
	if m.markChunkEmbeddedFn != nil {
		return m.markChunkEmbeddedFn(ctx, arg)
	}
	return nil
}

func (m *mockQuerier) MarkChunkEmbedFailed(ctx context.Context, arg sqlc.MarkChunkEmbedFailedParams) error {
	m.mu.Lock()
	m.markChunkEmbedFailedCalls++
	m.mu.Unlock()
	if m.markChunkEmbedFailedFn != nil {
		return m.markChunkEmbedFailedFn(ctx, arg)
	}
	return nil
}

func newTestQueue(e Embedder, q QueueQuerier) *Queue {
	return NewQueue(e, q, zerolog.Nop(), "test-provider", "test-model", 2)
}

func TestQueue_Enqueue(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	id := uuid.New()
	if !eq.Enqueue(id) {
		t.Fatal("expected Enqueue to return true")
	}
	select {
	case got := <-eq.ch:
		if got != id {
			t.Errorf("got %s, want %s", got, id)
		}
	default:
		t.Fatal("channel should have one item")
	}
}

func TestQueue_EnqueueFull(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	for i := 0; i < channelCapacity; i++ {
		if !eq.Enqueue(uuid.New()) {
			t.Fatalf("enqueue failed at %d", i)
		}
	}
	if eq.Enqueue(uuid.New()) {
		t.Fatal("expected Enqueue to return false when channel is full")
	}
}

func TestQueue_ProcessChunk_Success(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &mockQuerier{}

	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.processChunk(context.Background(), chunkID)

	if me.callCount() != 1 {
		t.Errorf("embed calls = %d, want 1", me.callCount())
	}
	mq.mu.Lock()
	defer mq.mu.Unlock()
	if mq.insertEmbeddingCalls != 1 {
		t.Errorf("insertEmbedding calls = %d, want 1", mq.insertEmbeddingCalls)
	}
	if mq.markChunkEmbeddedCalls != 1 {
		t.Errorf("markChunkEmbedded calls = %d, want 1", mq.markChunkEmbeddedCalls)
	}
}

func TestQueue_ProcessChunk_EmbedFailure(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			return nil, fmt.Errorf("provider down")
		},
	}
	mq := &mockQuerier{}

	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.processChunk(context.Background(), chunkID)

	mq.mu.Lock()
	defer mq.mu.Unlock()
	if mq.insertEmbeddingCalls != 0 {
		t.Errorf("insertEmbedding calls = %d, want 0", mq.insertEmbeddingCalls)
	}
	if mq.markChunkEmbeddedCalls != 0 {
		t.Errorf("markChunkEmbedded calls = %d, want 0", mq.markChunkEmbeddedCalls)
	}
}

func TestQueue_Backoff(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})

	if eq.backoff.current != 0 {
		t.Fatalf("initial backoff = %v, want 0", eq.backoff.current)
	}

	eq.increaseBackoff()
	if eq.backoff.current != backoffBase {
		t.Errorf("after first failure = %v, want %v", eq.backoff.current, backoffBase)
	}

	eq.increaseBackoff()
	want := time.Duration(float64(backoffBase) * backoffMultiplier)
	if eq.backoff.current != want {
		t.Errorf("after second failure = %v, want %v", eq.backoff.current, want)
	}

	eq.resetBackoff()
	if eq.backoff.current != 0 {
		t.Errorf("after reset = %v, want 0", eq.backoff.current)
	}
}

func TestQueue_BackoffMax(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})

	for i := 0; i < 100; i++ {
		eq.increaseBackoff()
	}
	if eq.backoff.current > backoffMax {
		t.Errorf("backoff %v exceeds max %v", eq.backoff.current, backoffMax)
	}
}

func TestQueue_ScanPendingSingleBatch(t *testing.T) {
	pending := []uuid.UUID{uuid.New(), uuid.New()}
	mq := &mockQuerier{
		getPendingChunksAllWorkspacesFn: func(_ context.Context, _ sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
			return pendRows(pending...), nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.scanPending(context.Background())

	if len(eq.ch) != 2 {
		t.Errorf("channel len = %d, want 2", len(eq.ch))
	}
}

func TestQueue_ScanPendingMultiBatch(t *testing.T) {
	callCount := 0
	mq := &mockQuerier{
		getPendingChunksAllWorkspacesFn: func(_ context.Context, _ sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
			callCount++
			if callCount == 1 {
				ids := make([]uuid.UUID, scanBatchSize)
				for i := range ids {
					ids[i] = uuid.New()
				}
				return pendRows(ids...), nil
			}
			return pendRows(uuid.New(), uuid.New()), nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.scanPending(context.Background())

	if callCount != 2 {
		t.Errorf("GetPendingChunksAllWorkspaces called %d times, want 2", callCount)
	}
	if len(eq.ch) != scanBatchSize+2 {
		t.Errorf("channel len = %d, want %d", len(eq.ch), scanBatchSize+2)
	}
}

func TestQueue_ScanPendingStopsWhenQueueFull(t *testing.T) {
	mq := &mockQuerier{
		getPendingChunksAllWorkspacesFn: func(_ context.Context, _ sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
			ids := make([]uuid.UUID, scanBatchSize)
			for i := range ids {
				ids[i] = uuid.New()
			}
			return pendRows(ids...), nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)

	prefill := channelCapacity - 5
	for i := 0; i < prefill; i++ {
		eq.ch <- uuid.New()
	}

	eq.scanPending(context.Background())

	if len(eq.ch) != channelCapacity {
		t.Errorf("channel len = %d, want %d (full)", len(eq.ch), channelCapacity)
	}
}

func TestQueue_RunContextCancellation(t *testing.T) {
	mq := &mockQuerier{}
	eq := newTestQueue(&mockEmbedder{}, mq)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan error, 1)
	go func() { done <- eq.Run(ctx) }()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run() = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after context cancellation")
	}
}

func TestQueue_ProcessChunk_EmbedHasDeadline(t *testing.T) {
	chunkID := uuid.New()
	var capturedDeadline time.Time
	var hasDeadline bool
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			capturedDeadline, hasDeadline = ctx.Deadline()
			return []float32{0.1, 0.2, 0.3}, nil
		},
	}
	mq := &mockQuerier{}

	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.processChunk(context.Background(), chunkID)

	if !hasDeadline {
		t.Fatal("embed context should have a deadline")
	}
	remaining := time.Until(capturedDeadline)
	if remaining > embedTimeout || remaining < 0 {
		t.Errorf("deadline remaining = %v, expected within (0, %v]", remaining, embedTimeout)
	}
}

func TestNewQueue_DefaultConcurrency(t *testing.T) {
	eq := NewQueue(&mockEmbedder{}, &mockQuerier{}, zerolog.Nop(), "p", "m", 0)
	if eq.concurrency != defaultConcurrency {
		t.Errorf("concurrency = %d, want %d", eq.concurrency, defaultConcurrency)
	}
}

func TestNewQueue_NegativeConcurrency(t *testing.T) {
	eq := NewQueue(&mockEmbedder{}, &mockQuerier{}, zerolog.Nop(), "p", "m", -1)
	if eq.concurrency != defaultConcurrency {
		t.Errorf("concurrency = %d, want %d", eq.concurrency, defaultConcurrency)
	}
}

func TestQueue_RetryAndFail(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(_ context.Context, _ string) ([]float32, error) {
			return nil, fmt.Errorf("provider down")
		},
	}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)

	eq.pending.Store(1)

	for i := 0; i < maxRetries; i++ {
		eq.resetBackoff()
		eq.processChunk(context.Background(), chunkID)
	}

	mq.mu.Lock()
	failedCalls := mq.markChunkEmbedFailedCalls
	mq.mu.Unlock()
	if failedCalls != 1 {
		t.Errorf("MarkChunkEmbedFailed calls = %d, want 1", failedCalls)
	}

	if eq.pending.Load() != 0 {
		t.Errorf("pending = %d, want 0 after embed_failed", eq.pending.Load())
	}

	eq.retriesMu.Lock()
	_, exists := eq.retries[chunkID]
	eq.retriesMu.Unlock()
	if exists {
		t.Error("retry entry should be cleared after marking embed_failed")
	}
}

func TestQueue_PendingCounter(t *testing.T) {
	me := &mockEmbedder{}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)

	id1 := uuid.New()
	id2 := uuid.New()

	if !eq.Enqueue(id1) {
		t.Fatal("enqueue id1 failed")
	}
	if eq.pending.Load() != 1 {
		t.Errorf("pending after enqueue = %d, want 1", eq.pending.Load())
	}

	if !eq.Enqueue(id2) {
		t.Fatal("enqueue id2 failed")
	}
	if eq.pending.Load() != 2 {
		t.Errorf("pending after second enqueue = %d, want 2", eq.pending.Load())
	}

	<-eq.ch
	eq.processChunk(context.Background(), id1)
	if eq.pending.Load() != 1 {
		t.Errorf("pending after success = %d, want 1", eq.pending.Load())
	}
}

func TestQueue_BackpressureReject(t *testing.T) {
	me := &mockEmbedder{}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)

	eq.pending.Store(rejectionThreshold)

	if eq.Enqueue(uuid.New()) {
		t.Fatal("expected Enqueue to return false at rejection threshold")
	}

	if eq.pending.Load() != rejectionThreshold {
		t.Errorf("pending should not change on rejection, got %d", eq.pending.Load())
	}
}

func TestQueue_IsPressured(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})

	if eq.IsPressured() {
		t.Fatal("should not be pressured at zero pending")
	}

	eq.pending.Store(rejectionThreshold - 1)
	if eq.IsPressured() {
		t.Fatal("should not be pressured below threshold")
	}

	eq.pending.Store(rejectionThreshold)
	if !eq.IsPressured() {
		t.Fatal("should be pressured at threshold")
	}

	eq.pending.Store(rejectionThreshold + 100)
	if !eq.IsPressured() {
		t.Fatal("should be pressured above threshold")
	}
}

func TestQueue_RetryReenqueue(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(_ context.Context, _ string) ([]float32, error) {
			return nil, fmt.Errorf("provider down")
		},
	}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.resetBackoff()

	eq.processChunk(context.Background(), chunkID)

	eq.retriesMu.Lock()
	count := eq.retries[chunkID]
	eq.retriesMu.Unlock()
	if count != 1 {
		t.Errorf("retry count = %d, want 1", count)
	}

	mq.mu.Lock()
	failedCalls := mq.markChunkEmbedFailedCalls
	mq.mu.Unlock()
	if failedCalls != 0 {
		t.Errorf("MarkChunkEmbedFailed should not be called on first failure, got %d", failedCalls)
	}
}

func TestQueue_PendingDecrementsOnGetChunkError(t *testing.T) {
	mq := &mockQuerier{
		getChunkByIDFn: func(_ context.Context, _ uuid.UUID) (sqlc.GetChunkByIDRow, error) {
			return sqlc.GetChunkByIDRow{}, fmt.Errorf("not found")
		},
	}
	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.pending.Store(1)

	eq.processChunk(context.Background(), uuid.New())

	if eq.pending.Load() != 0 {
		t.Errorf("pending = %d, want 0 after GetChunkByID error", eq.pending.Load())
	}
}

func TestQueue_PendingDecrementsOnInsertEmbeddingError(t *testing.T) {
	mq := &mockQuerier{
		insertEmbeddingFn: func(_ context.Context, _ sqlc.InsertEmbeddingParams) (sqlc.Embedding, error) {
			return sqlc.Embedding{}, fmt.Errorf("db error")
		},
	}
	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.pending.Store(1)

	eq.processChunk(context.Background(), uuid.New())

	if eq.pending.Load() != 0 {
		t.Errorf("pending = %d, want 0 after InsertEmbedding error", eq.pending.Load())
	}
}

func TestQueue_ProcessChunk_skipsStaleEmbeddingResult(t *testing.T) {
	// Given
	chunkID := uuid.New()
	mq := &mockQuerier{
		insertEmbeddingFn: func(_ context.Context, _ sqlc.InsertEmbeddingParams) (sqlc.Embedding, error) {
			return sqlc.Embedding{}, sql.ErrNoRows
		},
	}
	q := newTestQueue(&mockEmbedder{}, mq)
	pub := &mockPublisher{}
	q.WithPublisher(pub)
	q.pending.Store(1)
	q.retries[chunkID] = 2

	// When
	q.processChunk(context.Background(), chunkID)

	// Then
	if got := q.pending.Load(); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}
	if _, ok := q.retries[chunkID]; ok {
		t.Fatalf("stale chunk retry state was not cleared")
	}
	mq.mu.Lock()
	defer mq.mu.Unlock()
	if mq.markChunkEmbeddedCalls != 0 {
		t.Fatalf("MarkChunkEmbedded calls = %d, want 0", mq.markChunkEmbeddedCalls)
	}
	if len(pub.events) != 1 {
		t.Fatalf("published status events = %d, want 1", len(pub.events))
	}
}

func TestQueue_Depth(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	if eq.Depth() != 0 {
		t.Errorf("initial depth = %d, want 0", eq.Depth())
	}

	eq.Enqueue(uuid.New())
	eq.Enqueue(uuid.New())
	if eq.Depth() != 2 {
		t.Errorf("depth after 2 enqueues = %d, want 2", eq.Depth())
	}

	<-eq.ch
	if eq.Depth() != 1 {
		t.Errorf("depth after 1 dequeue = %d, want 1", eq.Depth())
	}
}

func TestQueue_Capacity(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	if eq.Capacity() != channelCapacity {
		t.Errorf("capacity = %d, want %d", eq.Capacity(), channelCapacity)
	}
}

func TestQueue_Status_Nominal(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	if s := eq.Status(); s != "nominal" {
		t.Errorf("status = %q, want nominal", s)
	}
}

func TestQueue_Status_Busy(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	eq.ch <- uuid.New()
	if s := eq.Status(); s != "busy" {
		t.Errorf("status = %q, want busy", s)
	}
}

func TestQueue_Status_Backpressure(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	threshold := int(float64(channelCapacity) * 0.6)
	for i := 0; i < threshold; i++ {
		eq.ch <- uuid.New()
	}
	if s := eq.Status(); s != "backpressure" {
		t.Errorf("status = %q, want backpressure", s)
	}
}

func TestQueue_Status_Rejecting(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	eq.pending.Store(rejectionThreshold)
	if s := eq.Status(); s != "rejecting" {
		t.Errorf("status = %q, want rejecting", s)
	}
}

func TestQueue_ScanPendingRecoversFailed(t *testing.T) {
	failedID := uuid.New()
	mq := &mockQuerier{
		getFailedChunksAllWorkspacesFn: func(ctx context.Context, limit int32) ([]uuid.UUID, error) {
			return []uuid.UUID{failedID}, nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.retries[failedID] = maxRetries

	eq.scanPending(context.Background())

	eq.retriesMu.Lock()
	count := eq.retries[failedID]
	eq.retriesMu.Unlock()
	if count != 0 {
		t.Errorf("retries[failedID] = %d after scan, want 0 (cleared for fresh attempt)", count)
	}

	found := false
	for i := 0; i < len(eq.ch); i++ {
		id := <-eq.ch
		if id == failedID {
			found = true
			break
		}
	}
	if !found {
		t.Error("failedID not enqueued by scanPending, want it re-enqueued for retry")
	}
}

func TestQueue_PendingDecrementsOnMarkEmbeddedError(t *testing.T) {
	mq := &mockQuerier{
		markChunkEmbeddedFn: func(_ context.Context, _ sqlc.MarkChunkEmbeddedParams) error {
			return fmt.Errorf("db error")
		},
	}
	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.pending.Store(1)

	eq.processChunk(context.Background(), uuid.New())

	if eq.pending.Load() != 0 {
		t.Errorf("pending = %d, want 0 after MarkChunkEmbedded error", eq.pending.Load())
	}
}

func TestScanPending_WorkspaceScoped(t *testing.T) {
	mq := &mockQuerier{
		getPendingChunksAllWorkspacesFn: func(_ context.Context, _ sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
			return nil, nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.scanPending(context.Background())

	if len(eq.ch) != 0 {
		t.Errorf("channel len = %d, want 0: unregistered workspace chunks must not be enqueued", len(eq.ch))
	}
}

func TestScanPending_RegisteredOnly(t *testing.T) {
	id1 := uuid.New()
	id2 := uuid.New()
	mq := &mockQuerier{
		getPendingChunksAllWorkspacesFn: func(_ context.Context, _ sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
			return pendRows(id1, id2), nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.scanPending(context.Background())

	if len(eq.ch) != 2 {
		t.Errorf("channel len = %d, want 2: registered workspace chunks must be enqueued", len(eq.ch))
	}
}

func TestScanFailed_WorkspaceScoped(t *testing.T) {
	mq := &mockQuerier{
		getFailedChunksAllWorkspacesFn: func(ctx context.Context, limit int32) ([]uuid.UUID, error) {
			return nil, nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.scanPending(context.Background())

	if len(eq.ch) != 0 {
		t.Errorf("channel len = %d, want 0: failed chunks for unregistered workspace must not be enqueued", len(eq.ch))
	}
}

func TestProcessChunk_SkipsDeletedChunk(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &mockQuerier{
		getChunkByIDFn: func(ctx context.Context, id uuid.UUID) (sqlc.GetChunkByIDRow, error) {
			return sqlc.GetChunkByIDRow{}, sql.ErrNoRows
		},
	}

	var buf bytes.Buffer
	logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
	eq := NewQueue(me, mq, logger, "test-provider", "test-model", 1)
	eq.pending.Store(1)
	// Seed retry state so we can assert it's cleared (memory-leak fix per Gemini).
	eq.retriesMu.Lock()
	eq.retries[chunkID] = 2
	eq.retriesMu.Unlock()

	eq.processChunk(context.Background(), chunkID)

	if me.callCount() != 0 {
		t.Errorf("embed calls = %d, want 0 (deleted chunk should not be embedded)", me.callCount())
	}
	if got := eq.pending.Load(); got != 0 {
		t.Errorf("pending counter = %d, want 0 (must decrement on skip)", got)
	}

	eq.retriesMu.Lock()
	_, retryStillPresent := eq.retries[chunkID]
	eq.retriesMu.Unlock()
	if retryStillPresent {
		t.Errorf("expected retry entry for %s to be cleared (memory-leak fix), but it is still in q.retries", chunkID)
	}

	logs := buf.String()
	if strings.Contains(logs, `"level":"error"`) && strings.Contains(logs, "failed to fetch chunk") {
		t.Errorf("expected no ERROR log for deleted chunk, got:\n%s", logs)
	}
	if !strings.Contains(logs, `"level":"debug"`) || !strings.Contains(logs, "chunk no longer exists") {
		t.Errorf("expected DEBUG log 'chunk no longer exists', got:\n%s", logs)
	}
	if !strings.Contains(logs, chunkID.String()) {
		t.Errorf("expected DEBUG log to contain chunk_id %s, got:\n%s", chunkID, logs)
	}
}

func TestProcessChunk_OtherDBErrorStillLogsError(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &mockQuerier{
		getChunkByIDFn: func(ctx context.Context, id uuid.UUID) (sqlc.GetChunkByIDRow, error) {
			return sqlc.GetChunkByIDRow{}, fmt.Errorf("connection refused")
		},
	}

	var buf bytes.Buffer
	logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
	eq := NewQueue(me, mq, logger, "test-provider", "test-model", 1)
	eq.pending.Store(1)

	eq.processChunk(context.Background(), chunkID)

	logs := buf.String()
	if !strings.Contains(logs, `"level":"error"`) || !strings.Contains(logs, "failed to fetch chunk") {
		t.Errorf("expected ERROR log for non-ErrNoRows error, got:\n%s", logs)
	}
	if got := eq.pending.Load(); got != 0 {
		t.Errorf("pending counter = %d, want 0 (must decrement on error)", got)
	}
}

func TestIsHardFailureEmbedError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"ollama 400", fmt.Errorf("ollama: unexpected status 400: input length exceeds"), true},
		{"ollama 401", fmt.Errorf("ollama: unexpected status 401: unauthorized"), true},
		{"ollama 403", fmt.Errorf("ollama: unexpected status 403: forbidden"), true},
		{"ollama 413", fmt.Errorf("ollama: unexpected status 413: payload too large"), true},
		{"ollama 422", fmt.Errorf("ollama: unexpected status 422: invalid input"), true},
		{"voyageai 400", fmt.Errorf("voyageai: unexpected status 400: bad request"), true},
		{"voyageai 401", fmt.Errorf("voyageai: unexpected status 401: invalid key"), true},
		{"ollama 500", fmt.Errorf("ollama: unexpected status 500: internal error"), false},
		{"ollama 502", fmt.Errorf("ollama: unexpected status 502: bad gateway"), false},
		{"ollama 503", fmt.Errorf("ollama: unexpected status 503: unavailable"), false},
		{"connection refused", fmt.Errorf("connection refused"), false},
		{"context deadline", fmt.Errorf("context deadline exceeded"), false},
		{"empty string", fmt.Errorf(""), false},
		{"nil", nil, false},
		{"false-positive 4000-byte response (no colon)", fmt.Errorf("ollama: unexpected status 4000 bytes received"), false},
		{"false-positive 4xx-like substring mid-message", fmt.Errorf("error code 400 found in body"), false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := isHardFailureEmbedError(c.err)
			if got != c.want {
				t.Errorf("isHardFailureEmbedError(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

func TestWithMaxChars(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	if eq.maxChars != defaultMaxEmbedChars {
		t.Errorf("default maxChars = %d, want %d", eq.maxChars, defaultMaxEmbedChars)
	}
	eq.WithMaxChars(2000)
	if eq.maxChars != 2000 {
		t.Errorf("after WithMaxChars(2000), got %d", eq.maxChars)
	}
	eq.WithMaxChars(0)
	if eq.maxChars != 2000 {
		t.Errorf("WithMaxChars(0) should be no-op, got %d", eq.maxChars)
	}
	eq.WithMaxChars(-1)
	if eq.maxChars != 2000 {
		t.Errorf("WithMaxChars(-1) should be no-op, got %d", eq.maxChars)
	}
}

func TestProcessChunk_HardFailOn400(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			return nil, fmt.Errorf("ollama: unexpected status 400: input length exceeds context limit")
		},
	}
	mq := &mockQuerier{}

	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	// Seed retry counter so we can assert it's cleared on hard-fail.
	eq.retriesMu.Lock()
	eq.retries[chunkID] = 1
	eq.retriesMu.Unlock()
	backoffBefore := eq.backoff.current

	eq.processChunk(context.Background(), chunkID)

	mq.mu.Lock()
	defer mq.mu.Unlock()
	if mq.markChunkEmbedFailedCalls != 1 {
		t.Errorf("MarkChunkEmbedFailed calls = %d, want 1 (hard-fail must mark failed in DB)", mq.markChunkEmbedFailedCalls)
	}
	if eq.backoff.current != backoffBefore {
		t.Errorf("backoff changed (before=%v after=%v), hard-fail must NOT increaseBackoff", backoffBefore, eq.backoff.current)
	}
	if got := eq.pending.Load(); got != 0 {
		t.Errorf("pending = %d, want 0", got)
	}
	eq.retriesMu.Lock()
	_, retryStillPresent := eq.retries[chunkID]
	eq.retriesMu.Unlock()
	if retryStillPresent {
		t.Errorf("retry entry not cleared on hard-fail")
	}
}

func TestProcessChunk_TransientErrorRetries(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			return nil, fmt.Errorf("connection refused")
		},
	}
	mq := &mockQuerier{}

	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	backoffBefore := eq.backoff.current

	eq.processChunk(context.Background(), chunkID)

	mq.mu.Lock()
	defer mq.mu.Unlock()
	if mq.markChunkEmbedFailedCalls != 0 {
		t.Errorf("MarkChunkEmbedFailed should NOT be called for transient errors, got %d calls", mq.markChunkEmbedFailedCalls)
	}
	if eq.backoff.current <= backoffBefore {
		t.Errorf("backoff did not increase (before=%v after=%v), transient errors must call increaseBackoff", backoffBefore, eq.backoff.current)
	}
	eq.retriesMu.Lock()
	count, retryPresent := eq.retries[chunkID]
	eq.retriesMu.Unlock()
	if !retryPresent || count == 0 {
		t.Errorf("retry counter not incremented for transient error (present=%v count=%d)", retryPresent, count)
	}
}

func TestQueue_Enqueue_DedupSameID(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	id := uuid.New()

	first := eq.Enqueue(id)
	second := eq.Enqueue(id)

	if !first {
		t.Fatal("first Enqueue should return true")
	}
	if second {
		t.Fatal("second Enqueue of same ID should return false")
	}
	if len(eq.ch) != 1 {
		t.Errorf("channel len = %d, want 1", len(eq.ch))
	}
	if eq.pending.Load() != 1 {
		t.Errorf("pending = %d, want 1", eq.pending.Load())
	}
}

func TestQueue_Enqueue_DifferentIDsBothEnqueued(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	id1 := uuid.New()
	id2 := uuid.New()

	if !eq.Enqueue(id1) {
		t.Fatal("first Enqueue should succeed")
	}
	if !eq.Enqueue(id2) {
		t.Fatal("second Enqueue (different ID) should succeed")
	}
	if len(eq.ch) != 2 {
		t.Errorf("channel len = %d, want 2", len(eq.ch))
	}
}

func TestQueue_ProcessChunk_PanicCleansInflight(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			panic("simulated panic in embedder")
		},
	}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.inflight.Store(chunkID, struct{}{})

	func() {
		defer func() { _ = recover() }()
		eq.processChunk(context.Background(), chunkID)
	}()

	if _, ok := eq.inflight.Load(chunkID); ok {
		t.Error("inflight should be cleaned after panic")
	}
}

func TestQueue_ChannelFull_DeletesInflight(t *testing.T) {
	me := &mockEmbedder{}
	mq := &mockQuerier{}
	eq := NewQueue(me, mq, zerolog.Nop(), "test", "test", 1)

	for i := 0; i < channelCapacity; i++ {
		eq.ch <- uuid.New()
	}

	overflowID := uuid.New()
	result := eq.Enqueue(overflowID)

	if result {
		t.Fatal("Enqueue should return false when channel is full")
	}
	if _, ok := eq.inflight.Load(overflowID); ok {
		t.Error("inflight should not contain the rejected ID")
	}
}

func TestQueue_Enqueue_AfterProcessChunkDone_AllowsReEnqueue(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)

	if !eq.Enqueue(chunkID) {
		t.Fatal("first Enqueue should succeed")
	}
	<-eq.ch
	eq.processChunk(context.Background(), chunkID)

	if _, ok := eq.inflight.Load(chunkID); ok {
		t.Fatal("inflight should be empty after processChunk completes")
	}

	if !eq.Enqueue(chunkID) {
		t.Fatal("re-enqueue after processChunk should succeed")
	}
	if len(eq.ch) != 1 {
		t.Errorf("channel len = %d, want 1", len(eq.ch))
	}
}

func TestQueue_BackpressureRejects_DoesNotAddToInflight(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	eq.pending.Store(rejectionThreshold)

	id := uuid.New()
	result := eq.Enqueue(id)

	if result {
		t.Fatal("Enqueue should return false under backpressure")
	}
	if _, ok := eq.inflight.Load(id); ok {
		t.Error("backpressure-rejected ID should not be in inflight")
	}
}

func TestQueue_HandleRetry_KeepsInflightOnSuccessfulReenqueue(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			return nil, fmt.Errorf("provider down")
		},
	}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.inflight.Store(chunkID, struct{}{})
	eq.resetBackoff()

	eq.processChunk(context.Background(), chunkID)

	if _, ok := eq.inflight.Load(chunkID); !ok {
		t.Error("inflight should still contain chunkID after successful re-enqueue")
	}

	found := false
	for i := 0; i < len(eq.ch); i++ {
		id := <-eq.ch
		if id == chunkID {
			found = true
		}
	}
	if !found {
		t.Error("chunkID should be in the channel after successful re-enqueue")
	}
}

func TestQueue_HandleRetry_DeletesInflightOnChannelFull(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			return nil, fmt.Errorf("provider down")
		},
	}
	mq := &mockQuerier{}
	eq := NewQueue(me, mq, zerolog.Nop(), "test", "test", 1)

	for i := 0; i < channelCapacity; i++ {
		eq.ch <- uuid.New()
	}

	eq.pending.Store(1)
	eq.inflight.Store(chunkID, struct{}{})
	eq.resetBackoff()

	eq.processChunk(context.Background(), chunkID)

	if _, ok := eq.inflight.Load(chunkID); ok {
		t.Error("inflight should not contain chunkID after channel-full retry failure")
	}
	if eq.pending.Load() != 0 {
		t.Errorf("pending = %d, want 0 after channel-full retry", eq.pending.Load())
	}
}

func TestQueue_HandleRetry_DeletesInflightOnMaxRetries(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(ctx context.Context, text string) ([]float32, error) {
			return nil, fmt.Errorf("provider down")
		},
	}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.inflight.Store(chunkID, struct{}{})
	eq.resetBackoff()

	eq.retriesMu.Lock()
	eq.retries[chunkID] = maxRetries - 1
	eq.retriesMu.Unlock()

	eq.processChunk(context.Background(), chunkID)

	if _, ok := eq.inflight.Load(chunkID); ok {
		t.Error("inflight should not contain chunkID after max retries")
	}

	mq.mu.Lock()
	failedCalls := mq.markChunkEmbedFailedCalls
	mq.mu.Unlock()
	if failedCalls != 1 {
		t.Errorf("MarkChunkEmbedFailed calls = %d, want 1", failedCalls)
	}
	if eq.pending.Load() != 0 {
		t.Errorf("pending = %d, want 0 after max retries", eq.pending.Load())
	}
}

// TestScanByStatus_SkippedInflightCount verifies that scanPendingChunks correctly
// counts chunks skipped because they are already in-flight, without
// double-enqueuing them. This covers the fix in #345 / #341.
func TestScanByStatus_SkippedInflightCount(t *testing.T) {
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}

	mq := &mockQuerier{
		getPendingChunksAllWorkspacesFn: func(_ context.Context, _ sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
			return pendRows(ids...), nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)

	// Pre-load one chunk as already in-flight (simulates watcher having
	// enqueued it before scanPending fires).
	eq.inflight.Store(ids[0], struct{}{})

	enqueued, skipped := eq.scanPendingChunks(context.Background())

	if enqueued != 2 {
		t.Errorf("enqueued = %d, want 2", enqueued)
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1", skipped)
	}
	if len(eq.ch) != 2 {
		t.Errorf("channel len = %d, want 2 (in-flight chunk must not be re-enqueued)", len(eq.ch))
	}
}

// TestScanPending_SkippedInflightAggregated verifies that scanPending sums
// skipped counts across both pending and failed scans.
func TestScanPending_SkippedInflightAggregated(t *testing.T) {
	pendingID := uuid.New()
	failedID := uuid.New()

	mq := &mockQuerier{
		getPendingChunksAllWorkspacesFn: func(_ context.Context, _ sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
			return pendRows(pendingID), nil
		},
		getFailedChunksAllWorkspacesFn: func(ctx context.Context, limit int32) ([]uuid.UUID, error) {
			return []uuid.UUID{failedID}, nil
		},
	}

	eq := newTestQueue(&mockEmbedder{}, mq)

	// Both chunks already in-flight — full overlap.
	eq.inflight.Store(pendingID, struct{}{})
	eq.inflight.Store(failedID, struct{}{})

	// scanPending should complete without panic and not add anything to channel.
	eq.scanPending(context.Background())

	if len(eq.ch) != 0 {
		t.Errorf("channel len = %d, want 0 (all chunks were in-flight)", len(eq.ch))
	}
}

// TestForceEnqueue_BypassesInflight verifies that ForceEnqueue bypasses the
// inflight dedup check and always enqueues the chunk, even if it's already
// been marked in-flight by a prior Enqueue call.
func TestForceEnqueue_BypassesInflight(t *testing.T) {
	chunkID := uuid.New()

	mq := &mockQuerier{}
	eq := newTestQueue(&mockEmbedder{}, mq)

	// First Enqueue: marks inflight, returns true
	if !eq.Enqueue(chunkID) {
		t.Error("first Enqueue returned false, want true")
	}

	// Second Enqueue: detects inflight, returns false
	if eq.Enqueue(chunkID) {
		t.Error("second Enqueue returned true, want false (inflight dedup)")
	}

	// ForceEnqueue: bypasses dedup, returns true
	if !eq.ForceEnqueue(chunkID) {
		t.Error("ForceEnqueue returned false, want true")
	}

	// Verify channel has 2 items (one from first Enqueue, one from ForceEnqueue)
	if len(eq.ch) != 2 {
		t.Errorf("channel len = %d, want 2", len(eq.ch))
	}

	// Verify pending count is 2
	if p := eq.pending.Load(); p != 2 {
		t.Errorf("pending = %d, want 2", p)
	}
}

type cacheReuseQuerier struct {
	*mockQuerier
	reuseFn func(ctx context.Context, arg sqlc.ReuseEmbeddingIfCachedParams) (uuid.UUID, error)
}

func (m *cacheReuseQuerier) ReuseEmbeddingIfCached(ctx context.Context, arg sqlc.ReuseEmbeddingIfCachedParams) (uuid.UUID, error) {
	if m.reuseFn != nil {
		return m.reuseFn(ctx, arg)
	}
	return arg.ChunkID, nil
}

func neverAfter(calls *int) func(time.Duration) <-chan time.Time {
	return func(time.Duration) <-chan time.Time {
		*calls++
		return make(chan time.Time)
	}
}

func waitProcessChunk(eq *Queue, chunkID uuid.UUID) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		eq.processChunk(context.Background(), chunkID)
		close(done)
	}()
	return done
}

func TestProcessChunk_MissingChunkSkipsProviderBackoff(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &mockQuerier{
		getChunkByIDFn: func(context.Context, uuid.UUID) (sqlc.GetChunkByIDRow, error) {
			return sqlc.GetChunkByIDRow{}, sql.ErrNoRows
		},
	}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.backoff.current = backoffMax
	afterCalls := 0
	eq.after = neverAfter(&afterCalls)

	done := waitProcessChunk(eq, chunkID)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("processChunk did not return for missing chunk")
	}
	if got := eq.pending.Load(); got != 0 {
		t.Errorf("pending = %d, want 0", got)
	}
	if got := me.callCount(); got != 0 {
		t.Errorf("embed calls = %d, want 0", got)
	}
	if afterCalls != 0 {
		t.Errorf("after calls = %d, want 0", afterCalls)
	}
}

func TestProcessChunk_CachedChunkSkipsProviderBackoff(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &cacheReuseQuerier{mockQuerier: &mockQuerier{}}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.backoff.current = backoffMax
	afterCalls := 0
	eq.after = neverAfter(&afterCalls)

	done := waitProcessChunk(eq, chunkID)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("processChunk did not return for cached chunk")
	}
	if got := me.callCount(); got != 0 {
		t.Errorf("embed calls = %d, want 0", got)
	}
	if afterCalls != 0 {
		t.Errorf("after calls = %d, want 0", afterCalls)
	}
}

func TestProcessChunk_BackoffWakesOnProviderRecovery(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.backoff.current = backoffMax
	afterInvoked := make(chan struct{})
	var invokeOnce sync.Once
	eq.after = func(time.Duration) <-chan time.Time {
		invokeOnce.Do(func() { close(afterInvoked) })
		return make(chan time.Time)
	}

	done := waitProcessChunk(eq, chunkID)
	select {
	case <-afterInvoked:
	case <-time.After(2 * time.Second):
		t.Fatal("processChunk did not enter provider backoff wait")
	}
	if got := me.callCount(); got != 0 {
		t.Fatalf("embed calls before recovery = %d, want 0", got)
	}
	eq.resetBackoff()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("processChunk did not wake after provider recovery")
	}
	if got := me.callCount(); got != 1 {
		t.Errorf("embed calls = %d, want 1", got)
	}
	mq.mu.Lock()
	markCalls := mq.markChunkEmbeddedCalls
	mq.mu.Unlock()
	if markCalls != 1 {
		t.Errorf("MarkChunkEmbedded calls = %d, want 1", markCalls)
	}
	if got := eq.pending.Load(); got != 0 {
		t.Errorf("pending = %d, want 0", got)
	}
}

func TestProcessChunk_BackoffTimerGatesProvider(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)
	eq.backoff.current = backoffMax
	timer := make(chan time.Time)
	afterInvoked := make(chan struct{})
	var invokeOnce sync.Once
	eq.after = func(time.Duration) <-chan time.Time {
		invokeOnce.Do(func() { close(afterInvoked) })
		return timer
	}

	done := waitProcessChunk(eq, chunkID)
	select {
	case <-afterInvoked:
	case <-time.After(2 * time.Second):
		t.Fatal("processChunk did not enter provider backoff wait")
	}
	if got := me.callCount(); got != 0 {
		t.Fatalf("embed calls before timer = %d, want 0", got)
	}
	close(timer)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("processChunk did not finish after backoff timer")
	}
	if got := me.callCount(); got != 1 {
		t.Errorf("embed calls = %d, want 1", got)
	}
}

func TestQueue_ResetBackoffClosesRecoveredOnlyWhenBackedOff(t *testing.T) {
	eq := newTestQueue(&mockEmbedder{}, &mockQuerier{})
	initial := eq.recovered
	eq.resetBackoff()
	if eq.recovered != initial {
		t.Fatal("resetBackoff with zero backoff replaced recovered channel")
	}
	select {
	case <-initial:
		t.Fatal("resetBackoff with zero backoff closed recovered channel")
	default:
	}

	eq.increaseBackoff()
	eq.resetBackoff()
	select {
	case <-initial:
	default:
		t.Fatal("resetBackoff did not close recovered channel while backed off")
	}
	if eq.recovered == initial {
		t.Fatal("resetBackoff did not install a fresh recovered channel")
	}
	select {
	case <-eq.recovered:
		t.Fatal("new recovered channel is closed")
	default:
	}
}

func TestProcessChunk_CacheHitDoesNotResetProviderBackoff(t *testing.T) {
	chunkID := uuid.New()
	mq := &cacheReuseQuerier{mockQuerier: &mockQuerier{}}
	eq := newTestQueue(&mockEmbedder{}, mq)
	eq.pending.Store(1)
	eq.backoff.current = backoffMax
	recovered := eq.recovered

	eq.processChunk(context.Background(), chunkID)

	if eq.backoff.current != backoffMax {
		t.Errorf("backoff = %v, want %v after cache hit", eq.backoff.current, backoffMax)
	}
	select {
	case <-recovered:
		t.Error("cache hit closed recovered channel")
	default:
	}
	if eq.recovered != recovered {
		t.Error("cache hit replaced recovered channel")
	}
}

func TestQueue_RetryBudgetCoversOldFirstRetryWindow(t *testing.T) {
	chunkID := uuid.New()
	me := &mockEmbedder{
		embedFn: func(_ context.Context, _ string) ([]float32, error) {
			return nil, fmt.Errorf("connection refused")
		},
	}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)

	var mu sync.Mutex
	var durations []time.Duration
	eq.after = func(d time.Duration) <-chan time.Time {
		mu.Lock()
		durations = append(durations, d)
		mu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- time.Now()
		return ch
	}

	failed := false
	for i := 0; i < 50 && !failed; i++ {
		eq.processChunk(context.Background(), chunkID)
		mq.mu.Lock()
		failed = mq.markChunkEmbedFailedCalls > 0
		mq.mu.Unlock()
		if failed {
			break
		}
		select {
		case <-eq.ch:
		case <-time.After(2 * time.Second):
			t.Fatal("chunk was not re-enqueued for retry")
		}
	}
	if !failed {
		t.Fatal("chunk was never marked embed_failed")
	}

	if got := me.callCount(); got != maxRetries {
		t.Errorf("embed calls = %d, want %d", got, maxRetries)
	}
	mq.mu.Lock()
	if mq.markChunkEmbedFailedCalls != 1 {
		t.Errorf("MarkChunkEmbedFailed calls = %d, want 1", mq.markChunkEmbedFailedCalls)
	}
	mq.mu.Unlock()

	mu.Lock()
	var total time.Duration
	for _, d := range durations {
		total += d
	}
	mu.Unlock()
	if total < 150*time.Second {
		t.Errorf("total backoff wait before giving up = %v, want >= 150s", total)
	}
}

func TestQueue_ChunkSurvivesBriefProviderOutage(t *testing.T) {
	chunkID := uuid.New()
	var callMu sync.Mutex
	calls := 0
	me := &mockEmbedder{
		embedFn: func(_ context.Context, _ string) ([]float32, error) {
			callMu.Lock()
			calls++
			n := calls
			callMu.Unlock()
			if n <= 3 {
				return nil, fmt.Errorf("connection refused")
			}
			return []float32{0.1, 0.2, 0.3}, nil
		},
	}
	mq := &mockQuerier{}
	eq := newTestQueue(me, mq)
	eq.pending.Store(1)

	eq.after = func(_ time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		ch <- time.Now()
		return ch
	}

	embedded := false
	for i := 0; i < 50 && !embedded; i++ {
		eq.processChunk(context.Background(), chunkID)
		mq.mu.Lock()
		embedded = mq.markChunkEmbeddedCalls > 0
		failedOut := mq.markChunkEmbedFailedCalls > 0
		mq.mu.Unlock()
		if embedded || failedOut {
			break
		}
		select {
		case <-eq.ch:
		case <-time.After(2 * time.Second):
			t.Fatal("chunk was not re-enqueued for retry")
		}
	}

	if !embedded {
		t.Fatal("chunk was never embedded after brief provider outage")
	}
	mq.mu.Lock()
	if mq.insertEmbeddingCalls != 1 {
		t.Errorf("InsertEmbedding calls = %d, want 1", mq.insertEmbeddingCalls)
	}
	if mq.markChunkEmbeddedCalls != 1 {
		t.Errorf("MarkChunkEmbedded calls = %d, want 1", mq.markChunkEmbeddedCalls)
	}
	if mq.markChunkEmbedFailedCalls != 0 {
		t.Errorf("MarkChunkEmbedFailed calls = %d, want 0", mq.markChunkEmbedFailedCalls)
	}
	mq.mu.Unlock()
	if eq.pending.Load() != 0 {
		t.Errorf("pending = %d, want 0", eq.pending.Load())
	}
}

func drainChannelIDs(eq *Queue) []uuid.UUID {
	n := len(eq.ch)
	ids := make([]uuid.UUID, 0, n)
	for i := 0; i < n; i++ {
		ids = append(ids, <-eq.ch)
	}
	return ids
}

func TestScanPending_DrainsMoreThanOneBatch(t *testing.T) {
	rows := sortedScanRows(2500, 1500)
	mq := &mockQuerier{pendingStore: rows}
	eq := newTestQueue(&mockEmbedder{}, mq)

	eq.scanPending(context.Background())

	ids := drainChannelIDs(eq)
	if len(ids) != 2500 {
		t.Errorf("enqueued = %d, want 2500", len(ids))
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			t.Errorf("chunk %s enqueued twice", id)
		}
		seen[id] = true
	}
	if len(seen) != 2500 {
		t.Errorf("distinct enqueued = %d, want 2500", len(seen))
	}

	params := mq.recordedPendingParams()
	if len(params) != 3 {
		t.Fatalf("pending queries = %d, want 3", len(params))
	}
	if !params[0].AfterCreatedAt.IsZero() || params[0].AfterID != uuid.Nil {
		t.Errorf("first cursor = (%v, %s), want (zero time, uuid.Nil)", params[0].AfterCreatedAt, params[0].AfterID)
	}
	for i, wantRow := range []scanTestRow{rows[999], rows[1999]} {
		got := params[i+1]
		if !got.AfterCreatedAt.Equal(wantRow.createdAt) || got.AfterID != wantRow.id {
			t.Errorf("cursor for query %d = (%v, %s), want previous page last row (%v, %s)",
				i+2, got.AfterCreatedAt, got.AfterID, wantRow.createdAt, wantRow.id)
		}
	}
}

func TestScanPending_ExactMultipleTerminates(t *testing.T) {
	rows := sortedScanRows(2000, 800)
	mq := &mockQuerier{pendingStore: rows}
	eq := newTestQueue(&mockEmbedder{}, mq)

	eq.scanPending(context.Background())

	ids := drainChannelIDs(eq)
	if len(ids) != 2000 {
		t.Errorf("enqueued = %d, want 2000", len(ids))
	}
	params := mq.recordedPendingParams()
	if len(params) != 3 {
		t.Fatalf("pending queries = %d, want 3 (1000 + 1000 + 0 rows)", len(params))
	}
	last := rows[1999]
	if !params[2].AfterCreatedAt.Equal(last.createdAt) || params[2].AfterID != last.id {
		t.Errorf("third query cursor = (%v, %s), want (%v, %s)", params[2].AfterCreatedAt, params[2].AfterID, last.createdAt, last.id)
	}
}

func TestScanPending_StopsAtChannelCapacity(t *testing.T) {
	rows := sortedScanRows(2000, 0)
	mq := &mockQuerier{pendingStore: rows}
	eq := newTestQueue(&mockEmbedder{}, mq)

	prefill := channelCapacity - 500
	for i := 0; i < prefill; i++ {
		eq.ch <- uuid.New()
	}

	eq.scanPending(context.Background())

	if len(eq.ch) != channelCapacity {
		t.Errorf("channel len = %d, want %d (full)", len(eq.ch), channelCapacity)
	}
	params := mq.recordedPendingParams()
	if len(params) != 1 {
		t.Errorf("pending queries = %d, want 1 (bounded, no spinning)", len(params))
	}
}

func TestScanPending_AllInFlightTerminates(t *testing.T) {
	rows := sortedScanRows(2500, 1500)
	mq := &mockQuerier{pendingStore: rows}
	eq := newTestQueue(&mockEmbedder{}, mq)
	for _, r := range rows {
		eq.inflight.Store(r.id, struct{}{})
	}

	eq.scanPending(context.Background())

	if len(eq.ch) != 0 {
		t.Errorf("channel len = %d, want 0 new sends (all rows in flight)", len(eq.ch))
	}
	params := mq.recordedPendingParams()
	if len(params) != 3 {
		t.Errorf("pending queries = %d, want ceil(2500/1000) = 3", len(params))
	}
}

func TestScanPending_CancelledContextStops(t *testing.T) {
	rows := sortedScanRows(2500, 1500)
	ctx, cancel := context.WithCancel(context.Background())
	mq := &mockQuerier{}
	mq.getPendingChunksAllWorkspacesFn = func(_ context.Context, arg sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error) {
		var out []sqlc.GetPendingChunksAllWorkspacesRow
		for _, r := range rows {
			if !scanRowAfterCursor(r, arg.AfterCreatedAt, arg.AfterID) {
				continue
			}
			out = append(out, sqlc.GetPendingChunksAllWorkspacesRow{ID: r.id, CreatedAt: r.createdAt})
			if int32(len(out)) >= arg.Lim {
				break
			}
		}
		cancel()
		return out, nil
	}
	eq := newTestQueue(&mockEmbedder{}, mq)

	eq.scanPending(ctx)

	params := mq.recordedPendingParams()
	if len(params) != 1 {
		t.Errorf("pending queries = %d, want 1 (no further query after cancel)", len(params))
	}
}

func TestScanPending_FailedFirstAndBounded(t *testing.T) {
	failedIDs := make([]uuid.UUID, 2500)
	for i := range failedIDs {
		failedIDs[i] = uuid.New()
	}
	pendingRows := sortedScanRows(20000, 100)
	mq := &mockQuerier{failedStore: failedIDs, pendingStore: pendingRows}
	eq := newTestQueue(&mockEmbedder{}, mq)

	eq.scanPending(context.Background())

	if got := mq.recordedFailedCalls(); got != 1 {
		t.Errorf("GetFailedChunksAllWorkspaces calls = %d, want 1", got)
	}
	if len(eq.ch) != channelCapacity {
		t.Errorf("channel len = %d, want %d (pending fills remaining capacity)", len(eq.ch), channelCapacity)
	}
	ids := drainChannelIDs(eq)
	for i := 0; i < scanBatchSize; i++ {
		if ids[i] != failedIDs[i] {
			t.Fatalf("channel position %d = %s, want failed id %s: failed page must be enqueued before any pending id", i, ids[i], failedIDs[i])
		}
	}
}
