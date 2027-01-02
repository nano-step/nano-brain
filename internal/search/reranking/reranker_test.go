package reranking_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/search"
	"github.com/nano-brain/nano-brain/internal/search/reranking"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNoopReranker(t *testing.T) {
	cfg := config.RerankingConfig{Enabled: false}
	logger := zerolog.Nop()
	reranker := reranking.NewReranker(cfg, logger)

	docs := []search.Result{
		{ID: "1", Snippet: "doc1", Score: 0.5},
		{ID: "2", Snippet: "doc2", Score: 0.3},
	}

	result, err := reranker.Rerank(context.Background(), "test query", docs, 10)
	require.NoError(t, err)
	assert.Equal(t, docs, result)
}

func TestUnknownProvider(t *testing.T) {
	cfg := config.RerankingConfig{
		Enabled:  true,
		Provider: "unknown",
		APIKey:   "test-key",
		TopK:     20,
	}
	logger := zerolog.Nop()
	reranker := reranking.NewReranker(cfg, logger)

	docs := []search.Result{
		{ID: "1", Snippet: "doc1", Score: 0.5},
		{ID: "2", Snippet: "doc2", Score: 0.3},
	}

	result, err := reranker.Rerank(context.Background(), "test query", docs, 10)
	require.NoError(t, err)
	assert.Equal(t, docs, result)
}

func TestCohereNoAPIKey(t *testing.T) {
	cfg := config.RerankingConfig{
		Enabled:  true,
		Provider: "cohere",
		APIKey:   "",
		TopK:     20,
	}
	logger := zerolog.Nop()
	reranker := reranking.NewReranker(cfg, logger)

	docs := []search.Result{
		{ID: "1", Snippet: "doc1", Score: 0.5},
		{ID: "2", Snippet: "doc2", Score: 0.3},
	}

	result, err := reranker.Rerank(context.Background(), "test query", docs, 10)
	require.NoError(t, err)
	assert.Equal(t, docs, result)
}

func TestEmptyDocs(t *testing.T) {
	cfg := config.RerankingConfig{
		Enabled:  true,
		Provider: "cohere",
		APIKey:   "test-key",
		TopK:     20,
	}
	logger := zerolog.Nop()
	reranker := reranking.NewReranker(cfg, logger)

	result, err := reranker.Rerank(context.Background(), "test query", nil, 10)
	require.NoError(t, err)
	assert.Nil(t, result)
}

func TestJinaNoAPIKey(t *testing.T) {
	cfg := config.RerankingConfig{
		Enabled:  true,
		Provider: "jina",
		APIKey:   "",
		TopK:     20,
	}
	logger := zerolog.Nop()
	reranker := reranking.NewReranker(cfg, logger)

	docs := []search.Result{
		{ID: "1", Snippet: "doc1", Score: 0.5},
	}

	result, err := reranker.Rerank(context.Background(), "test query", docs, 10)
	require.NoError(t, err)
	assert.Equal(t, docs, result)
}

func TestJinaCustomEndpoint(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/custom/rerank", r.URL.Path)
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var body struct {
			Model           string   `json:"model"`
			Query           string   `json:"query"`
			Documents       []string `json:"documents"`
			TopN            int      `json:"top_n"`
			ReturnDocuments *bool    `json:"return_documents"`
		}
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		assert.Equal(t, "jina-reranker-v1-turbo", body.Model)
		assert.Equal(t, "test query", body.Query)
		assert.Equal(t, []string{"doc1", "doc2"}, body.Documents)
		assert.Equal(t, 2, body.TopN)
		if assert.NotNil(t, body.ReturnDocuments) {
			assert.False(t, *body.ReturnDocuments)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"index":1,"relevance_score":0.95},{"index":0,"relevance_score":0.7}]}`))
	}))
	defer server.Close()

	cfg := config.RerankingConfig{
		Enabled:      true,
		Provider:     "jina",
		ProviderURL:  server.URL + "/custom/rerank",
		APIKey:       "test-key",
		Model:        "jina-reranker-v1-turbo",
		TopK:         10,
		MinScore:     0.5,
		MaxLatencyMs: 3000,
	}
	reranker := reranking.NewReranker(cfg, zerolog.Nop())
	docs := []search.Result{
		{ID: "1", Snippet: "doc1", Score: 0.5},
		{ID: "2", Snippet: "doc2", Score: 0.3},
	}

	result, err := reranker.Rerank(context.Background(), "test query", docs, 10)
	require.NoError(t, err)
	assert.Equal(t, []search.Result{docs[1], docs[0]}, result)
	assert.Equal(t, int32(1), requests.Load())
}

func TestJinaCustomEndpointFallback(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/custom/rerank", r.URL.Path)
		http.Error(w, "invalid request", http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := config.RerankingConfig{
		Enabled:      true,
		Provider:     "jina",
		ProviderURL:  server.URL + "/custom/rerank",
		APIKey:       "test-key",
		Model:        "jina-reranker-v1-turbo",
		TopK:         10,
		MinScore:     0.5,
		MaxLatencyMs: 3000,
	}
	reranker := reranking.NewReranker(cfg, zerolog.Nop())
	docs := []search.Result{
		{ID: "1", Snippet: "doc1", Score: 0.5},
		{ID: "2", Snippet: "doc2", Score: 0.3},
	}

	result, err := reranker.Rerank(context.Background(), "test query", docs, 10)
	require.NoError(t, err)
	assert.Equal(t, docs, result)
	assert.Equal(t, int32(1), requests.Load()) // HTTP 400 is not retryable.
}
