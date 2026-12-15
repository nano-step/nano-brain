package embed

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	pgvector "github.com/pgvector/pgvector-go"
	"github.com/rs/zerolog"

	"github.com/nano-brain/nano-brain/internal/eventbus"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

const (
	channelCapacity    = 10000
	defaultConcurrency = 4
	scanBatchSize      = 1000
	rescanInterval     = 5 * time.Minute
	embedTimeout       = 2 * time.Minute
	backoffBase        = 5 * time.Second
	backoffMultiplier  = 1.5
	backoffMax         = 30 * time.Second
	rejectionThreshold = 50000
	maxRetries         = 9
	// defaultMaxEmbedChars is the fallback char budget when EmbeddingConfig.MaxChars
	// is unset. SentencePiece tokenizes dense CSV/code at ~1 char/token, so 3000 chars
	// stays well under nomic-embed-text's 2048-token limit (worst case ~2300 tokens).
	// Override via config (embedding.max_chars) or env (NANO_BRAIN_EMBED_MAX_CHARS).
	// History: 8000 → 4000 → 3000 across issues #208 and prior. Do not raise without
	// confirming via real ollama tokenization on dense CSV input.
	defaultMaxEmbedChars = 3000
)

type QueueQuerier interface {
	GetChunkByID(ctx context.Context, id uuid.UUID) (sqlc.GetChunkByIDRow, error)
	GetPendingChunksAllWorkspaces(ctx context.Context, arg sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error)
	GetFailedChunksAllWorkspaces(ctx context.Context, limit int32) ([]uuid.UUID, error)
	InsertEmbedding(ctx context.Context, arg sqlc.InsertEmbeddingParams) (sqlc.Embedding, error)
	MarkChunkEmbedded(ctx context.Context, arg sqlc.MarkChunkEmbeddedParams) error
	MarkChunkEmbedFailed(ctx context.Context, arg sqlc.MarkChunkEmbedFailedParams) error
}

type Queue struct {
	ch              chan uuid.UUID
	embedder        Embedder
	queries         QueueQuerier
	logger          zerolog.Logger
	provider        string
	model           string
	concurrency     int
	maxChars        int
	backoff         backoffState
	recovered       chan struct{}
	after           func(time.Duration) <-chan time.Time
	mu              sync.Mutex
	pending         atomic.Int64
	inflight        sync.Map
	retries         map[uuid.UUID]int
	retriesMu       sync.Mutex
	lastCapacityLog time.Time
	pub             eventbus.Publisher
	lastPubTime     time.Time
}

type backoffState struct {
	current time.Duration
}

func NewQueue(embedder Embedder, queries QueueQuerier, logger zerolog.Logger, provider, model string, concurrency int) *Queue {
	if concurrency <= 0 {
		concurrency = defaultConcurrency
	}
	return &Queue{
		ch:          make(chan uuid.UUID, channelCapacity),
		embedder:    embedder,
		queries:     queries,
		logger:      logger.With().Str("component", "embed-queue").Logger(),
		provider:    provider,
		model:       model,
		concurrency: concurrency,
		maxChars:    defaultMaxEmbedChars,
		backoff:     backoffState{current: 0},
		recovered:   make(chan struct{}),
		after:       time.After,
		retries:     make(map[uuid.UUID]int),
	}
}

// WithPublisher sets the event bus publisher for embed_queue status events.
func (q *Queue) WithPublisher(pub eventbus.Publisher) *Queue {
	q.pub = pub
	return q
}

func (q *Queue) WithMaxChars(n int) *Queue {
	if n > 0 {
		q.maxChars = n
	}
	return q
}

func (q *Queue) Enqueue(chunkID uuid.UUID) bool {
	if q.pending.Load() >= rejectionThreshold {
		q.logger.Warn().Str("chunk_id", chunkID.String()).
			Int64("pending", q.pending.Load()).
			Msg("backpressure: rejecting enqueue")
		return false
	}
	if _, loaded := q.inflight.LoadOrStore(chunkID, struct{}{}); loaded {
		q.logger.Trace().Str("chunk_id", chunkID.String()).Msg("skip enqueue: chunk already in-flight")
		return false
	}
	select {
	case q.ch <- chunkID:
		q.pending.Add(1)
		q.logger.Debug().Str("chunk_id", chunkID.String()).Msg("chunk enqueued")
		q.publishStatus()
		return true
	default:
		q.inflight.Delete(chunkID)
		q.logger.Warn().Str("chunk_id", chunkID.String()).Msg("queue full, chunk dropped")
		return false
	}
}

// ForceEnqueue bypasses the inflight dedup check and always enqueues the chunk.
// It deletes any existing inflight entry first, then enqueues. Returns true if successful.
func (q *Queue) ForceEnqueue(chunkID uuid.UUID) bool {
	if q.pending.Load() >= rejectionThreshold {
		q.logger.Warn().Str("chunk_id", chunkID.String()).
			Int64("pending", q.pending.Load()).
			Msg("backpressure: rejecting force-enqueue")
		return false
	}
	q.inflight.Delete(chunkID)
	select {
	case q.ch <- chunkID:
		q.pending.Add(1)
		q.logger.Debug().Str("chunk_id", chunkID.String()).Msg("chunk force-enqueued")
		q.publishStatus()
		return true
	default:
		q.logger.Warn().Str("chunk_id", chunkID.String()).Msg("queue full, chunk dropped")
		return false
	}
}

// Depth returns the current channel length.
func (q *Queue) Depth() int { return len(q.ch) }

// Capacity returns the channel capacity.
func (q *Queue) Capacity() int { return channelCapacity }

// Status is advisory; reads are not atomic across fields.
func (q *Queue) Status() string {
	if q.pending.Load() >= rejectionThreshold {
		return "rejecting"
	}
	depth := len(q.ch)
	if depth == 0 {
		return "nominal"
	}
	if float64(depth) >= float64(channelCapacity)*0.6 {
		return "backpressure"
	}
	return "busy"
}

// IsPressured returns true when the total pending backlog reaches the rejection threshold.
func (q *Queue) IsPressured() bool {
	return q.pending.Load() >= rejectionThreshold
}

// PendingCount returns the current pending backlog size (for monitoring/testing).
func (q *Queue) PendingCount() int64 {
	return q.pending.Load()
}

func (q *Queue) Run(ctx context.Context) error {
	q.scanPending(ctx)

	rescanTicker := time.NewTicker(rescanInterval)
	defer rescanTicker.Stop()

	sem := make(chan struct{}, q.concurrency)
	var wg sync.WaitGroup
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return nil
		case <-rescanTicker.C:
			q.scanPending(ctx)
		case chunkID := <-q.ch:
			q.checkCapacity()
			sem <- struct{}{}
			wg.Add(1)
			go func(id uuid.UUID) {
				defer wg.Done()
				defer func() { <-sem }()
				q.processChunk(ctx, id)
			}(chunkID)
		}
	}
}

func (q *Queue) scanPending(ctx context.Context) {
	recovered, skippedFailed := q.scanFailedChunks(ctx)
	total, skipped := q.scanPendingChunks(ctx)
	q.logger.Info().
		Int("pending", total).
		Int("recovered", recovered).
		Int("skipped_inflight", skipped+skippedFailed).
		Msg("scan complete")
}

func (q *Queue) scanPendingChunks(ctx context.Context) (enqueued int, skipped int) {
	afterCreatedAt := time.Time{}
	afterID := uuid.Nil
	for {
		if ctx.Err() != nil {
			return enqueued, skipped
		}
		rows, err := q.queries.GetPendingChunksAllWorkspaces(ctx, sqlc.GetPendingChunksAllWorkspacesParams{
			AfterCreatedAt: afterCreatedAt,
			AfterID:        afterID,
			Lim:            scanBatchSize,
		})
		if err != nil {
			q.logger.Error().Err(err).Bool("failed", false).Msg("failed to scan chunks")
			return enqueued, skipped
		}
		for _, row := range rows {
			if !q.Enqueue(row.ID) {
				if q.pending.Load() >= rejectionThreshold || len(q.ch) >= channelCapacity {
					q.logger.Info().Int("total", enqueued).Bool("failed", false).Msg("scan stopped (queue full)")
					return enqueued, skipped
				}
				skipped++
				continue
			}
			enqueued++
		}
		if len(rows) < scanBatchSize {
			break
		}
		last := rows[len(rows)-1]
		// The cursor must only ever advance to values returned by the query:
		// pgx truncates timestamptz to microseconds, so a Go-side timestamp
		// could skip rows.
		afterCreatedAt = last.CreatedAt
		afterID = last.ID
	}
	return enqueued, skipped
}

func (q *Queue) scanFailedChunks(ctx context.Context) (enqueued int, skipped int) {
	ids, err := q.queries.GetFailedChunksAllWorkspaces(ctx, scanBatchSize)
	if err != nil {
		q.logger.Error().Err(err).Bool("failed", true).Msg("failed to scan chunks")
		return enqueued, skipped
	}
	for _, id := range ids {
		q.clearRetries(id)
		if !q.Enqueue(id) {
			if q.pending.Load() >= rejectionThreshold || len(q.ch) >= channelCapacity {
				q.logger.Info().Int("total", enqueued).Bool("failed", true).Msg("scan stopped (queue full)")
				return enqueued, skipped
			}
			skipped++
			continue
		}
		enqueued++
	}
	return enqueued, skipped
}

func (q *Queue) processChunk(ctx context.Context, chunkID uuid.UUID) {
	requeued := false
	defer func() {
		if !requeued {
			q.inflight.Delete(chunkID)
		}
	}()
	if ctx.Err() != nil {
		q.pending.Add(-1)
		return
	}

	chunk, err := q.queries.GetChunkByID(ctx, chunkID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			q.logger.Debug().Str("chunk_id", chunkID.String()).Msg("embed-queue: chunk no longer exists (likely cascade-deleted), skipping")
			q.pending.Add(-1)
			q.clearRetries(chunkID)
			return
		}
		q.logger.Error().Err(err).Str("chunk_id", chunkID.String()).Msg("failed to fetch chunk")
		q.pending.Add(-1)
		return
	}

	if cacher, ok := q.queries.(interface {
		ReuseEmbeddingIfCached(ctx context.Context, arg sqlc.ReuseEmbeddingIfCachedParams) (uuid.UUID, error)
	}); ok {
		if _, cacheErr := cacher.ReuseEmbeddingIfCached(ctx, sqlc.ReuseEmbeddingIfCachedParams{
			ChunkID:       chunkID,
			WorkspaceHash: chunk.WorkspaceHash,
			Provider:      q.provider,
			Model:         q.model,
		}); cacheErr == nil {
			q.pending.Add(-1)
			q.clearRetries(chunkID)
			q.publishStatus()
			q.logger.Debug().
				Str("chunk_id", chunkID.String()).
				Str("file", chunk.SourcePath).
				Msg("reused cached blob embedding")
			return
		}
	}

	q.mu.Lock()
	delay := q.backoff.current
	recovered := q.recovered
	q.mu.Unlock()

	if delay > 0 {
		jitter := time.Duration(rand.Int63n(int64(delay / 4)))
		delay += jitter
		select {
		case <-ctx.Done():
			q.pending.Add(-1)
			return
		case <-recovered:
		case <-q.after(delay):
		}
	}

	q.logger.Info().
		Str("chunk_id", chunkID.String()).
		Str("file", chunk.SourcePath).
		Msg("embedding chunk")

	embedCtx, cancel := context.WithTimeout(ctx, embedTimeout)
	defer cancel()
	content := truncateToMaxChars(chunk.Content, q.maxChars)
	if len(content) < len(chunk.Content) {
		q.logger.Warn().
			Str("chunk_id", chunkID.String()).
			Int("original_len", len(chunk.Content)).
			Int("truncated_len", len(content)).
			Msg("chunk truncated before embedding (exceeds context limit)")
	}
	vec, err := q.embedder.Embed(embedCtx, content)
	if err != nil {
		q.logger.Error().Err(err).
			Str("chunk_id", chunkID.String()).
			Str("file", chunk.SourcePath).
			Msg("embedding failed")
		if isHardFailureEmbedError(err) {
			if mErr := q.queries.MarkChunkEmbedFailed(ctx, sqlc.MarkChunkEmbedFailedParams{
				ID:            chunkID,
				WorkspaceHash: chunk.WorkspaceHash,
			}); mErr != nil {
				q.logger.Error().Err(mErr).Str("chunk_id", chunkID.String()).Msg("mark embed_failed (hard) failed")
			}
			q.pending.Add(-1)
			q.clearRetries(chunkID)
			q.publishStatus()
			return
		}
		q.increaseBackoff()
		requeued = q.handleRetry(ctx, chunkID, chunk.WorkspaceHash)
		return
	}

	_, err = q.queries.InsertEmbedding(ctx, sqlc.InsertEmbeddingParams{
		ChunkID:       chunkID,
		WorkspaceHash: chunk.WorkspaceHash,
		Provider:      q.provider,
		Model:         q.model,
		Embedding:     pgvector.NewVector(vec),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			q.logger.Debug().Str("chunk_id", chunkID.String()).Msg("chunk deleted before embedding insert, skipping stale chunk")
			q.pending.Add(-1)
			q.clearRetries(chunkID)
			q.publishStatus()
			return
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			q.logger.Warn().Str("chunk_id", chunkID.String()).Msg("chunk deleted before embedding insert, skipping stale chunk")
			q.pending.Add(-1)
			q.clearRetries(chunkID)
			return
		}
		q.logger.Error().Err(err).Str("chunk_id", chunkID.String()).Msg("insert embedding failed")
		q.pending.Add(-1)
		return
	}

	if err := q.queries.MarkChunkEmbedded(ctx, sqlc.MarkChunkEmbeddedParams{
		ID:            chunkID,
		WorkspaceHash: chunk.WorkspaceHash,
	}); err != nil {
		q.logger.Error().Err(err).Str("chunk_id", chunkID.String()).Msg("mark embedded failed")
		q.pending.Add(-1)
		return
	}

	q.pending.Add(-1)
	q.clearRetries(chunkID)
	q.resetBackoff()
	q.publishStatus()
	q.logger.Info().
		Str("chunk_id", chunkID.String()).
		Str("file", chunk.SourcePath).
		Msg("chunk embedded")
}

func (q *Queue) increaseBackoff() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.backoff.current == 0 {
		q.backoff.current = backoffBase
	} else {
		q.backoff.current = time.Duration(float64(q.backoff.current) * backoffMultiplier)
	}
	if q.backoff.current > backoffMax {
		q.backoff.current = backoffMax
	}
}

func (q *Queue) resetBackoff() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.backoff.current == 0 {
		return
	}
	close(q.recovered)
	q.recovered = make(chan struct{})
	q.backoff.current = 0
}

func (q *Queue) handleRetry(ctx context.Context, chunkID uuid.UUID, workspaceHash string) bool {
	q.retriesMu.Lock()
	q.retries[chunkID]++
	count := q.retries[chunkID]
	q.retriesMu.Unlock()

	if count >= maxRetries {
		if err := q.queries.MarkChunkEmbedFailed(ctx, sqlc.MarkChunkEmbedFailedParams{
			ID:            chunkID,
			WorkspaceHash: workspaceHash,
		}); err != nil {
			q.logger.Error().Err(err).Str("chunk_id", chunkID.String()).Msg("mark embed_failed failed")
		}
		q.pending.Add(-1)
		q.clearRetries(chunkID)
		q.logger.Warn().Str("chunk_id", chunkID.String()).Int("retries", count).
			Msg("chunk marked embed_failed after max retries")
		return false
	}

	select {
	case q.ch <- chunkID:
		q.logger.Debug().Str("chunk_id", chunkID.String()).Int("retry", count).Msg("chunk re-enqueued for retry")
		return true
	default:
		q.pending.Add(-1)
		q.logger.Warn().Str("chunk_id", chunkID.String()).Msg("retry re-enqueue failed, will be picked up on scan")
		return false
	}
}

func (q *Queue) clearRetries(chunkID uuid.UUID) {
	q.retriesMu.Lock()
	delete(q.retries, chunkID)
	q.retriesMu.Unlock()
}

func truncateToMaxChars(s string, max int) string {
	if len(s) <= max {
		return s
	}
	truncated := s[:max]
	for len(truncated) > 0 && !utf8.ValidString(truncated) {
		truncated = truncated[:len(truncated)-1]
	}
	return truncated
}

// hardFailureStatusCodes is the set of HTTP status codes that indicate a
// permanent embed failure — retrying will not help. Provider strings are
// "ollama: unexpected status <N>: ..." and "voyageai: unexpected status <N>: ..."
// (verified in ollama.go:64 and voyageai.go:76). See issue #260.
var hardFailureStatusCodes = []string{
	"unexpected status 400:",
	"unexpected status 401:",
	"unexpected status 403:",
	"unexpected status 413:",
	"unexpected status 422:",
}

func isHardFailureEmbedError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, code := range hardFailureStatusCodes {
		if strings.Contains(msg, code) {
			return true
		}
	}
	return false
}

const embedPubDebounce = 500 * time.Millisecond

func (q *Queue) publishStatus() {
	if q.pub == nil {
		return
	}
	q.mu.Lock()
	if time.Since(q.lastPubTime) < embedPubDebounce {
		q.mu.Unlock()
		return
	}
	q.lastPubTime = time.Now()
	q.mu.Unlock()

	payload := fmt.Sprintf(`{"pending":%d,"status":%q}`, q.pending.Load(), q.Status())
	q.pub.Publish(eventbus.Event{
		Type:    "embed_queue",
		Payload: json.RawMessage(payload),
		TS:      time.Now(),
	})
}

func (q *Queue) checkCapacity() {
	depth := len(q.ch)
	threshold90 := int(float64(channelCapacity) * 0.9)
	threshold60 := int(float64(channelCapacity) * 0.6)

	if depth < threshold60 {
		return
	}

	now := time.Now()
	q.mu.Lock()
	if now.Sub(q.lastCapacityLog) < time.Minute {
		q.mu.Unlock()
		return
	}
	q.lastCapacityLog = now
	q.mu.Unlock()

	if depth >= threshold90 {
		q.logger.Error().Int("queue_depth", depth).Int64("pending_total", q.pending.Load()).
			Msg("queue at 90% capacity")
	} else {
		q.logger.Warn().Int("queue_depth", depth).Int64("pending_total", q.pending.Load()).
			Msg("queue at 60% capacity")
	}
}
