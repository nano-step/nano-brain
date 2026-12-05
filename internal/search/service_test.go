package search

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
	"github.com/sqlc-dev/pqtype"
)

type mockQuerier struct {
	mu                      sync.Mutex
	bm25WithTagsCalled      bool
	bm25AllWithTagsCalled   bool
	vectorWithTagsCalled    bool
	vectorAllWithTagsCalled bool
	capturedTags            []string
	capturedQuery           string
	orCalled                bool
	orParams                sqlc.BM25SearchORParams
}

func (m *mockQuerier) BM25Search(ctx context.Context, arg sqlc.BM25SearchParams) ([]sqlc.BM25SearchRow, error) {
	m.mu.Lock()
	m.capturedQuery = arg.Query
	m.mu.Unlock()
	return []sqlc.BM25SearchRow{}, nil
}

func (m *mockQuerier) BM25SearchAll(ctx context.Context, arg sqlc.BM25SearchAllParams) ([]sqlc.BM25SearchAllRow, error) {
	return []sqlc.BM25SearchAllRow{}, nil
}

func (m *mockQuerier) BM25SearchWithTags(ctx context.Context, arg sqlc.BM25SearchWithTagsParams) ([]sqlc.BM25SearchWithTagsRow, error) {
	m.bm25WithTagsCalled = true
	m.capturedTags = arg.Tags
	return []sqlc.BM25SearchWithTagsRow{}, nil
}

func (m *mockQuerier) BM25SearchAllWithTags(ctx context.Context, arg sqlc.BM25SearchAllWithTagsParams) ([]sqlc.BM25SearchAllWithTagsRow, error) {
	m.bm25AllWithTagsCalled = true
	m.capturedTags = arg.Tags
	return []sqlc.BM25SearchAllWithTagsRow{}, nil
}

func (m *mockQuerier) BM25SearchOR(ctx context.Context, arg sqlc.BM25SearchORParams) ([]sqlc.BM25SearchORRow, error) {
	m.mu.Lock()
	m.orCalled = true
	m.orParams = arg
	m.mu.Unlock()
	return []sqlc.BM25SearchORRow{}, nil
}

func (m *mockQuerier) BM25SearchAllOR(ctx context.Context, arg sqlc.BM25SearchAllORParams) ([]sqlc.BM25SearchAllORRow, error) {
	return []sqlc.BM25SearchAllORRow{}, nil
}

func (m *mockQuerier) VectorSearch(ctx context.Context, arg sqlc.VectorSearchParams) ([]sqlc.VectorSearchRow, error) {
	return []sqlc.VectorSearchRow{}, nil
}

func (m *mockQuerier) VectorSearchAll(ctx context.Context, arg sqlc.VectorSearchAllParams) ([]sqlc.VectorSearchAllRow, error) {
	return []sqlc.VectorSearchAllRow{}, nil
}

func (m *mockQuerier) VectorSearchWithTags(ctx context.Context, arg sqlc.VectorSearchWithTagsParams) ([]sqlc.VectorSearchWithTagsRow, error) {
	m.vectorWithTagsCalled = true
	return []sqlc.VectorSearchWithTagsRow{}, nil
}

func (m *mockQuerier) VectorSearchAllWithTags(ctx context.Context, arg sqlc.VectorSearchAllWithTagsParams) ([]sqlc.VectorSearchAllWithTagsRow, error) {
	m.vectorAllWithTagsCalled = true
	return []sqlc.VectorSearchAllWithTagsRow{}, nil
}

type mockEmbedder struct{}

func (m *mockEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return make([]float32, 1536), nil
}

func (m *mockEmbedder) Dimension() int {
	return 1536
}

// countingEmbedder tracks how many times Embed was actually called, so tests
// can assert the query-embedding cache (issue #539 Finding 4) suppresses
// redundant embedding-provider round-trips for repeated identical queries.
type countingEmbedder struct {
	mu    sync.Mutex
	calls int
}

func (c *countingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return make([]float32, 1536), nil
}

func (c *countingEmbedder) Dimension() int {
	return 1536
}

func (c *countingEmbedder) CallCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// recordingEmbedder records the text of the most recent Embed call, so tests
// can assert which text (raw query vs. HyDE hypothetical vs. agent-supplied
// hypothetical) was actually sent to the vector leg (issue #588).
type recordingEmbedder struct {
	mu       sync.Mutex
	lastText string
}

func (r *recordingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	r.mu.Lock()
	r.lastText = text
	r.mu.Unlock()
	return make([]float32, 1536), nil
}

func (r *recordingEmbedder) Dimension() int {
	return 1536
}

func (r *recordingEmbedder) LastText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastText
}

// fakeHydeGenerator is a HyDEGenerator test double that counts calls, so
// tests can assert server-side HyDE is (or isn't) invoked.
type fakeHydeGenerator struct {
	mu           sync.Mutex
	calls        int
	hypothetical string
}

func (f *fakeHydeGenerator) Generate(ctx context.Context, query string, workspace string) (string, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return f.hypothetical, nil
}

func (f *fakeHydeGenerator) CallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestUpdateConfig_ChangesAppliedToSubsequentSearches(t *testing.T) {
	logger := zerolog.Nop()
	initialCfg := config.SearchConfig{
		RrfK:                60,
		RecencyWeight:       0.3,
		RecencyHalfLifeDays: 180,
		Limit:               20,
	}

	service := NewSearchService(&mockQuerier{}, &mockEmbedder{}, initialCfg, logger)

	service.configMutex.RLock()
	if service.config.RrfK != 60 {
		t.Errorf("initial RrfK should be 60, got %v", service.config.RrfK)
	}
	service.configMutex.RUnlock()

	newCfg := config.SearchConfig{
		RrfK:                45,
		RecencyWeight:       0.5,
		RecencyHalfLifeDays: 90,
		Limit:               15,
	}
	service.UpdateConfig(newCfg)

	service.configMutex.RLock()
	if service.config.RrfK != 45 {
		t.Errorf("updated RrfK should be 45, got %v", service.config.RrfK)
	}
	if service.config.RecencyWeight != 0.5 {
		t.Errorf("updated RecencyWeight should be 0.5, got %v", service.config.RecencyWeight)
	}
	if service.config.RecencyHalfLifeDays != 90 {
		t.Errorf("updated RecencyHalfLifeDays should be 90, got %d", service.config.RecencyHalfLifeDays)
	}
	if service.config.Limit != 15 {
		t.Errorf("updated Limit should be 15, got %d", service.config.Limit)
	}
	service.configMutex.RUnlock()
}

func TestUpdateConfig_ConcurrentReadersAndWriters(t *testing.T) {
	logger := zerolog.Nop()
	initialCfg := config.SearchConfig{
		RrfK:                60,
		RecencyWeight:       0.3,
		RecencyHalfLifeDays: 180,
		Limit:               20,
	}

	service := NewSearchService(&mockQuerier{}, &mockEmbedder{}, initialCfg, logger)
	ctx := context.Background()

	var wg sync.WaitGroup
	errors := make(chan error, 20)

	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			newCfg := config.SearchConfig{
				RrfK:                float64(50 + idx),
				RecencyWeight:       0.3,
				RecencyHalfLifeDays: 180,
				Limit:               20,
			}
			service.UpdateConfig(newCfg)
		}(i)
	}

	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := service.HybridSearch(ctx, "test", "workspace", 10, nil, nil, "", "")
			if err != nil {
				errors <- err
			}
		}()
	}

	wg.Wait()
	close(errors)

	for err := range errors {
		t.Errorf("concurrent operation failed: %v", err)
	}
}

func TestHybridSearch_RepeatedQuery_EmbedsOnce(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}
	emb := &countingEmbedder{}
	service := NewSearchService(&mockQuerier{}, emb, cfg, logger)

	for i := 0; i < 3; i++ {
		if _, err := service.HybridSearch(context.Background(), "same query text", "ws1", 10, nil, nil, "", ""); err != nil {
			t.Fatalf("unexpected error on call %d: %v", i, err)
		}
	}

	if got := emb.CallCount(); got != 1 {
		t.Errorf("expected embedder.Embed to be called once for repeated identical queries, got %d calls", got)
	}
}

func TestHybridSearch_DifferentQueries_EmbedsEach(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}
	emb := &countingEmbedder{}
	service := NewSearchService(&mockQuerier{}, emb, cfg, logger)

	if _, err := service.HybridSearch(context.Background(), "query one", "ws1", 10, nil, nil, "", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := service.HybridSearch(context.Background(), "query two", "ws1", 10, nil, nil, "", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := emb.CallCount(); got != 2 {
		t.Errorf("expected embedder.Embed to be called once per distinct query, got %d calls", got)
	}
}

// TestHybridSearch_Hypothetical_OverridesHyDE covers AC-1/AC-2 (issue #588):
// when the caller supplies hypothetical, the vector leg embeds it (not a
// server-side HyDE generation) and the BM25 leg still sees the raw query.
func TestHybridSearch_Hypothetical_OverridesHyDE(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{
		RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20,
		HyDE: config.HyDEConfig{Enabled: true},
	}
	q := &mockQuerier{}
	emb := &recordingEmbedder{}
	service := NewSearchService(q, emb, cfg, logger)
	hydeGen := &fakeHydeGenerator{hypothetical: "server-side hyde output should not be used"}
	service.SetHydeGenerator(hydeGen)

	_, err := service.HybridSearch(context.Background(), "raw query text", "ws1", 10, nil, nil, "", "agent-supplied hypothetical")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := hydeGen.CallCount(); got != 0 {
		t.Errorf("expected HyDE generator NOT to be called when hypothetical is supplied, got %d calls", got)
	}
	if got := emb.LastText(); got != "agent-supplied hypothetical" {
		t.Errorf("expected embedder to embed the supplied hypothetical, got %q", got)
	}
	if got := q.capturedQuery; got != "raw query text" {
		t.Errorf("expected BM25 leg to receive the raw query, got %q", got)
	}
}

// TestHybridSearch_NoHypothetical_HyDEStillRuns covers AC-3 (issue #588):
// omitting hypothetical is byte-identical to today's behavior — server-side
// HyDE still runs when enabled.
func TestHybridSearch_NoHypothetical_HyDEStillRuns(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{
		RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20,
		HyDE: config.HyDEConfig{Enabled: true},
	}
	q := &mockQuerier{}
	emb := &recordingEmbedder{}
	service := NewSearchService(q, emb, cfg, logger)
	hydeGen := &fakeHydeGenerator{hypothetical: "generated hypothetical"}
	service.SetHydeGenerator(hydeGen)

	_, err := service.HybridSearch(context.Background(), "raw query text", "ws1", 10, nil, nil, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := hydeGen.CallCount(); got != 1 {
		t.Errorf("expected HyDE generator to be called once when hypothetical is empty and hyde enabled, got %d calls", got)
	}
	if got := emb.LastText(); got != "generated hypothetical" {
		t.Errorf("expected embedder to embed the HyDE-generated text, got %q", got)
	}
}

func TestHybridSearch_ORFallback_RespectsTimeRangeAndTags(t *testing.T) {
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}
	after := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	before := after.Add(24 * time.Hour)
	tr := &TimeRangeFilter{CreatedAfter: &after, CreatedBefore: &before}
	query := "work done tickets investigation"

	t.Run("time range passed to OR leg", func(t *testing.T) {
		q := &mockQuerier{}
		service := NewSearchService(q, &mockEmbedder{}, cfg, zerolog.Nop())
		if _, err := service.HybridSearch(context.Background(), query, "ws1", 10, nil, tr, "", ""); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !q.orCalled {
			t.Fatal("expected OR fallback to run when AND leg is empty")
		}
		p := q.orParams
		if !p.CreatedAfter.Valid || !p.CreatedAfter.Time.Equal(after) || !p.CreatedBefore.Valid || !p.CreatedBefore.Time.Equal(before) {
			t.Errorf("OR leg dropped time range: %+v", p)
		}
	})

	t.Run("OR fallback skipped when tags set", func(t *testing.T) {
		q := &mockQuerier{}
		service := NewSearchService(q, &mockEmbedder{}, cfg, zerolog.Nop())
		if _, err := service.HybridSearch(context.Background(), query, "ws1", 10, []string{"decision"}, tr, "", ""); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if q.orCalled {
			t.Error("OR fallback has no tag filter and must not run when tags are set")
		}
	})
}

func TestHybridSearch_WithTags_DispatchesToWithTagsQueries(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}
	q := &mockQuerier{}
	service := NewSearchService(q, &mockEmbedder{}, cfg, logger)

	_, err := service.HybridSearch(context.Background(), "test", "ws1", 10, []string{"decision", "auth"}, nil, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !q.bm25WithTagsCalled {
		t.Error("expected BM25SearchWithTags to be called when tags provided with workspace")
	}
	if q.bm25AllWithTagsCalled {
		t.Error("BM25SearchAllWithTags should not be called for specific workspace")
	}
	if len(q.capturedTags) != 2 || q.capturedTags[0] != "decision" || q.capturedTags[1] != "auth" {
		t.Errorf("expected tags=[decision,auth], got %v", q.capturedTags)
	}
	if !q.vectorWithTagsCalled {
		t.Error("expected VectorSearchWithTags to be called when tags provided with workspace")
	}
	if q.vectorAllWithTagsCalled {
		t.Error("VectorSearchAllWithTags should not be called for specific workspace")
	}
}

func TestHybridSearch_WithTags_ScopeAll_DispatchesToAllWithTagsQueries(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}
	q := &mockQuerier{}
	service := NewSearchService(q, &mockEmbedder{}, cfg, logger)

	_, err := service.HybridSearch(context.Background(), "test", "all", 10, []string{"decision"}, nil, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !q.bm25AllWithTagsCalled {
		t.Error("expected BM25SearchAllWithTags to be called when tags provided with scope=all")
	}
	if q.bm25WithTagsCalled {
		t.Error("BM25SearchWithTags should not be called for scope=all")
	}
	if !q.vectorAllWithTagsCalled {
		t.Error("expected VectorSearchAllWithTags to be called when tags provided with scope=all")
	}
	if q.vectorWithTagsCalled {
		t.Error("VectorSearchWithTags should not be called for scope=all")
	}
}

func TestHybridSearch_NoTags_DispatchesToBaseQueries(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}
	q := &mockQuerier{}
	service := NewSearchService(q, &mockEmbedder{}, cfg, logger)

	_, err := service.HybridSearch(context.Background(), "test", "ws1", 10, nil, nil, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if q.bm25WithTagsCalled || q.bm25AllWithTagsCalled {
		t.Error("WithTags queries should not be called when tags is nil")
	}
	if q.vectorWithTagsCalled || q.vectorAllWithTagsCalled {
		t.Error("VectorWithTags queries should not be called when tags is nil")
	}
}

type debugMockQuerier struct {
	bm25Results map[string][]sqlc.BM25SearchRow
	bm25Err     error
	vectorErr   error
}

func (m *debugMockQuerier) BM25Search(ctx context.Context, arg sqlc.BM25SearchParams) ([]sqlc.BM25SearchRow, error) {
	if rows, ok := m.bm25Results[arg.Query]; ok {
		return rows, nil
	}
	if m.bm25Err != nil {
		return nil, m.bm25Err
	}
	return nil, nil
}

func (m *debugMockQuerier) BM25SearchAll(ctx context.Context, arg sqlc.BM25SearchAllParams) ([]sqlc.BM25SearchAllRow, error) {
	return nil, nil
}

func (m *debugMockQuerier) BM25SearchWithTags(ctx context.Context, arg sqlc.BM25SearchWithTagsParams) ([]sqlc.BM25SearchWithTagsRow, error) {
	if m.bm25Err != nil {
		return nil, m.bm25Err
	}
	key := arg.Query + ":" + strings.Join(arg.Tags, ",")
	if rows, ok := m.bm25Results[key]; ok {
		out := make([]sqlc.BM25SearchWithTagsRow, 0, len(rows))
		for _, r := range rows {
			out = append(out, sqlc.BM25SearchWithTagsRow{
				ID: r.ID, DocumentID: r.DocumentID,
				WorkspaceHash: r.WorkspaceHash, Title: r.Title,
				Content: r.Content, SourcePath: r.SourcePath,
				Collection: r.Collection, Tags: r.Tags,
				Score: r.Score, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			})
		}
		return out, nil
	}
	return nil, nil
}

func (m *debugMockQuerier) BM25SearchAllWithTags(ctx context.Context, arg sqlc.BM25SearchAllWithTagsParams) ([]sqlc.BM25SearchAllWithTagsRow, error) {
	return nil, nil
}

func (m *debugMockQuerier) BM25SearchOR(ctx context.Context, arg sqlc.BM25SearchORParams) ([]sqlc.BM25SearchORRow, error) {
	if rows, ok := m.bm25Results[arg.Query]; ok {
		out := make([]sqlc.BM25SearchORRow, 0, len(rows))
		for _, r := range rows {
			out = append(out, sqlc.BM25SearchORRow{
				ID: r.ID, DocumentID: r.DocumentID,
				WorkspaceHash: r.WorkspaceHash, Title: r.Title,
				Content: r.Content, SourcePath: r.SourcePath,
				Collection: r.Collection, Tags: r.Tags,
				Score: r.Score, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			})
		}
		return out, nil
	}
	return nil, nil
}

func (m *debugMockQuerier) BM25SearchAllOR(ctx context.Context, arg sqlc.BM25SearchAllORParams) ([]sqlc.BM25SearchAllORRow, error) {
	return nil, nil
}

func (m *debugMockQuerier) VectorSearch(ctx context.Context, arg sqlc.VectorSearchParams) ([]sqlc.VectorSearchRow, error) {
	if m.vectorErr != nil {
		return nil, m.vectorErr
	}
	return nil, nil
}

func (m *debugMockQuerier) VectorSearchAll(ctx context.Context, arg sqlc.VectorSearchAllParams) ([]sqlc.VectorSearchAllRow, error) {
	return nil, nil
}

func (m *debugMockQuerier) VectorSearchWithTags(ctx context.Context, arg sqlc.VectorSearchWithTagsParams) ([]sqlc.VectorSearchWithTagsRow, error) {
	if m.vectorErr != nil {
		return nil, m.vectorErr
	}
	return nil, nil
}

func (m *debugMockQuerier) VectorSearchAllWithTags(ctx context.Context, arg sqlc.VectorSearchAllWithTagsParams) ([]sqlc.VectorSearchAllWithTagsRow, error) {
	return nil, nil
}

func makeBM25Row(id, docID, title, content, collection string) sqlc.BM25SearchRow {
	return sqlc.BM25SearchRow{
		ID:         uuid.MustParse(id),
		DocumentID: uuid.MustParse(docID),
		Title:      title,
		Content:    content,
		Collection: collection,
		Score:      0.5,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
		Metadata:   pqtype.NullRawMessage{},
	}
}

func TestDebugSearch_ReturnsResults(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	codeRow := makeBM25Row("00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000011", "tax.go", "calculateTax function", "code")
	sessionRow := makeBM25Row("00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000012", "debug session", "tax was wrong due to rounding", "session-summary")

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{
			"tax": {codeRow},
			"tax debug session error:session,summary": {sessionRow},
		},
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.DebugSearch(context.Background(), "tax", "ws1", 10, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) < 2 {
		t.Errorf("expected at least 2 results from parallel search, got %d", len(results))
	}
}

func TestDebugSearch_PartialFailureReturnsSuccessfulResults(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	codeRow := makeBM25Row("00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000011", "error.go", "connection refused", "code")

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{
			"connection refused": {codeRow},
		},
		bm25Err: fmt.Errorf("bm25 connection timeout"),
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.DebugSearch(context.Background(), "connection refused", "ws1", 10, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) < 1 {
		t.Errorf("expected at least 1 result despite partial failure, got %d", len(results))
	}
}

func TestDebugSearch_AllEmptyReturnsNil(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{},
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.DebugSearch(context.Background(), "nonexistent", "ws1", 10, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if results != nil {
		t.Errorf("expected nil results for all-empty searches, got %v", results)
	}
}

func TestDebugSearch_RRFMergeDeduplicates(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	sameRow := makeBM25Row("00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000011", "config.go", "rate limiting config", "config")

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{
			"rate limiting": {sameRow},
			"rate limiting debug session error:session,summary": {sameRow},
		},
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.DebugSearch(context.Background(), "rate limiting", "ws1", 10, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) == 0 {
		t.Fatal("expected at least 1 result")
	}
}

// TestDebugSearch_TagsResultsWithSourceLabel verifies each DebugSearch leg's
// results carry the correct Source label ("code"/"session"/"config") after
// the RRF merge — the core fix for #543 (DebugSearch dropped leg origin).
func TestDebugSearch_TagsResultsWithSourceLabel(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	codeRow := makeBM25Row("00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000011", "tax.go", "calculateTax function", "code")
	sessionRow := makeBM25Row("00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000012", "debug session", "tax was wrong due to rounding", "session-summary")
	configRow := makeBM25Row("00000000-0000-0000-0000-000000000003", "00000000-0000-0000-0000-000000000013", "tax-config.md", "tax rate config value", "config")

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{
			"tax": {codeRow},
			"tax debug session error:session,summary": {sessionRow},
			"tax:config,memory":                       {configRow},
		},
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.DebugSearch(context.Background(), "tax", "ws1", 10, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sourceByID := make(map[string]string, len(results))
	for _, r := range results {
		sourceByID[r.ID] = r.Source
	}

	want := map[string]string{
		"00000000-0000-0000-0000-000000000001": "code",
		"00000000-0000-0000-0000-000000000002": "session",
		"00000000-0000-0000-0000-000000000003": "config",
	}
	for id, wantSource := range want {
		got, ok := sourceByID[id]
		if !ok {
			t.Errorf("result %s missing from DebugSearch output", id)
			continue
		}
		if got != wantSource {
			t.Errorf("result %s: Source = %q, want %q", id, got, wantSource)
		}
	}
}

// TestDebugSearch_MultiLegMatch_SourceTieBreak verifies the tie rule: when
// the same chunk is returned by more than one leg, the merged/deduplicated
// result keeps exactly one Source label — the first-seen leg in merge order
// (code, then session, then config), matching RRFMerge's existing
// "metadata kept from first occurrence" convention.
func TestDebugSearch_MultiLegMatch_SourceTieBreak(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	sharedRow := makeBM25Row("00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000011", "rate.go", "rate limiting logic", "code")

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{
			"rate limiting": {sharedRow},
			"rate limiting debug session error:session,summary": {sharedRow},
			"rate limiting:config,memory":                       {sharedRow},
		},
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.DebugSearch(context.Background(), "rate limiting", "ws1", 10, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("expected exactly 1 deduplicated result, got %d", len(results))
	}
	if results[0].Source != "code" {
		t.Errorf("expected deterministic tie-break to keep %q (first-seen leg), got %q", "code", results[0].Source)
	}
}

// TestDebugSearch_SessionLegRestrictedToSessionDocs verifies the session leg
// passes the session/summary tag filter, so a code-collection doc is never
// labeled "session".
func TestDebugSearch_SessionLegRestrictedToSessionDocs(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	codeRow := makeBM25Row("00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000011", "tax.go", "calculateTax function", "code")
	sessionRow := makeBM25Row("00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000012", "debug session", "tax was wrong due to rounding", "sessions")

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{
			"tax":                     {codeRow},
			"tax debug session error": {codeRow},
			"tax debug session error:session,summary": {sessionRow},
		},
	}
	service := NewSearchService(q, &mockEmbedder{}, cfg, logger)

	results, err := service.DebugSearch(context.Background(), "tax", "ws1", 10, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, r := range results {
		if r.Collection == "code" && r.Source == "session" {
			t.Errorf("code-collection result %s labeled %q", r.ID, r.Source)
		}
		if r.Collection == "sessions" && r.Source != "session" {
			t.Errorf("session result %s: Source = %q, want %q", r.ID, r.Source, "session")
		}
	}
	if len(results) != 2 {
		t.Errorf("expected 2 results, got %d", len(results))
	}
}

func TestBuildORQuery_RemovesStopWords(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"the quick brown fox", "quick | brown | fox"},
		{"what is the error", "error"},
		{"explain how to trace the function call", "to | function | call"},
		{"single", "single"},
		{"the a an is are was were", ""},
		{"HOW debug the connection", "connection"},
	}
	for _, tt := range tests {
		got := buildORQuery(tt.input)
		if got != tt.want {
			t.Errorf("buildORQuery(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestHybridSearch_ORFallback_WhenBM25ReturnsZero(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	fallbackRow := makeBM25Row(
		"00000000-0000-0000-0000-000000000001",
		"00000000-0000-0000-0000-000000000011",
		"auth.go", "handleLogin validates credentials", "code",
	)

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{
			"quick | brown | fox": {fallbackRow},
		},
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.HybridSearch(context.Background(), "the quick brown fox", "ws1", 10, nil, nil, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) == 0 {
		t.Error("expected OR fallback to return results when initial BM25 returns 0")
	}
}

func TestHybridSearch_ORFallback_NotTriggeredForShortQuery(t *testing.T) {
	logger := zerolog.Nop()
	cfg := config.SearchConfig{RrfK: 60, RecencyWeight: 0.3, RecencyHalfLifeDays: 180, Limit: 20}

	q := &debugMockQuerier{
		bm25Results: map[string][]sqlc.BM25SearchRow{},
	}
	embedder := &mockEmbedder{}
	service := NewSearchService(q, embedder, cfg, logger)

	results, err := service.HybridSearch(context.Background(), "error", "ws1", 10, nil, nil, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 0 {
		t.Errorf("expected 0 results for short query with no BM25 match, got %d", len(results))
	}
}
