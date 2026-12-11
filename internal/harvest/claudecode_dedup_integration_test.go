//go:build integration

package harvest

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

// countingSummarizer records how many times SummarizeAndPersist runs and, like
// the real persister, writes a summary document so the next harvest cycle can
// detect it and skip (presence-based dedup).
type countingSummarizer struct {
	db    *sqlc.Queries
	calls atomic.Int64
}

type nonTransactionalSummarizer struct{ calls int }

func (s *nonTransactionalSummarizer) SummarizeAndPersist(context.Context, string, SummaryMeta) error {
	s.calls++
	return nil
}

func TestClaudeHarvesterRejectsNonTransactionalSummarizer(t *testing.T) {
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	dir := t.TempDir()
	const workspace = "nontransactional-test"
	if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "test", Path: dir}); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"role":"user","content":"hello"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "session.jsonl"), []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	s := &nonTransactionalSummarizer{}
	h := NewClaudeCodeHarvester(db, zerolog.Nop(), dir, workspace).WithSummarizer(s)
	_, _, failures := h.HarvestAll(ctx, nil)
	if failures != 1 || s.calls != 0 {
		t.Fatalf("failures=%d summarizer calls=%d", failures, s.calls)
	}
}

func (c *countingSummarizer) PrepareSummary(_ context.Context, _ string, _ SummaryMeta) (string, error) {
	c.calls.Add(1)
	return "# summary\nstored", nil
}

func (c *countingSummarizer) PersistPreparedInTx(ctx context.Context, tx *sql.Tx, summary string, meta SummaryMeta) (func(), error) {
	_, err := sqlc.New(tx).UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: meta.WorkspaceHash,
		ContentHash:   "summary-hash-" + meta.SessionID,
		Title:         "Summary: " + meta.Title,
		Content:       summary,
		SourcePath:    "summary://claude/" + meta.SessionID,
		Collection:    "sessions",
		Tags:          meta.Tags,
	})
	return nil, err
}

func (c *countingSummarizer) SummarizeAndPersist(ctx context.Context, content string, meta SummaryMeta) error {
	c.calls.Add(1)
	_, err := c.db.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: meta.WorkspaceHash,
		ContentHash:   "summary-hash-" + meta.SessionID,
		Title:         "Summary: " + meta.Title,
		Content:       "# summary\nstored",
		SourcePath:    "summary://claude/" + meta.SessionID,
		Collection:    "sessions",
	})
	return err
}

// TestClaudeHarvester_PresenceBasedSkip proves that once a session has been
// summarized, a second harvest cycle skips it (does NOT re-run the summarizer).
// Before the fix the skip compared transcript-hash vs summary-hash (never
// matched) and re-summarized every session every cycle.
func TestClaudeHarvester_PresenceBasedSkip(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	ctx := context.Background()

	dir := t.TempDir()
	wsHash, err := storage.WorkspaceHash(dir)
	if err != nil {
		t.Fatalf("workspace hash: %v", err)
	}
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: wsHash, Path: dir, Name: "dedup-test"}); err != nil {
		t.Fatalf("register workspace: %v", err)
	}

	// One real-schema transcript line so parseJSONLFile yields a session.
	line, _ := json.Marshal(map[string]any{
		"type": "user", "timestamp": "2026-01-01T10:00:00Z",
		"message": map[string]any{"role": "user", "content": "hello"},
	})
	if err := os.WriteFile(filepath.Join(dir, "ses_dedup.jsonl"), append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}

	sum := &countingSummarizer{db: q}
	h := NewClaudeCodeHarvester(db, zerolog.Nop(), dir, wsHash).WithSummarizer(sum)

	// First cycle: no existing doc → summarize once.
	h.HarvestAll(ctx, nil)
	if got := sum.calls.Load(); got != 1 {
		t.Fatalf("first cycle: summarizer calls = %d, want 1", got)
	}

	// Second cycle: doc now exists → presence-based skip, summarizer NOT called again.
	_, skipped, _ := h.HarvestAll(ctx, nil)
	if got := sum.calls.Load(); got != 1 {
		t.Errorf("second cycle re-summarized (calls=%d) — presence-based skip not working", got)
	}
	if skipped < 1 {
		t.Errorf("second cycle skipped=%d, want >=1", skipped)
	}
}

// TestClaudeHarvester_TagsTicketsAtHarvestTime proves a session whose content
// mentions a ticket id is stored with a "ticket:<ID>" tag.
func TestClaudeHarvester_TagsTicketsAtHarvestTime(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	ctx := context.Background()

	dir := t.TempDir()
	wsHash, err := storage.WorkspaceHash(dir)
	if err != nil {
		t.Fatalf("workspace hash: %v", err)
	}
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: wsHash, Path: dir, Name: "ticket-tag-test"}); err != nil {
		t.Fatalf("register workspace: %v", err)
	}

	line, _ := json.Marshal(map[string]any{
		"type": "user", "timestamp": "2026-01-01T10:00:00Z",
		"message": map[string]any{"role": "user", "content": "please fix DEV-1234"},
	})
	if err := os.WriteFile(filepath.Join(dir, "ses_ticket.jsonl"), append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}

	h := NewClaudeCodeHarvester(db, zerolog.Nop(), dir, wsHash)
	h.HarvestAll(ctx, nil)

	doc, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    "summary://claude/ses_ticket",
		WorkspaceHash: wsHash,
	})
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if !slices.Contains(doc.Tags, "ticket:DEV-1234") {
		t.Errorf("tags = %v, want to contain ticket:DEV-1234", doc.Tags)
	}
}
