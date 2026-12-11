//go:build integration

package harvest_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/summarize"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

// echoLLM answers every request with a summary that quotes the transcript, so
// a stored summary shows which records it was produced from.
type echoLLM struct{}

func (echoLLM) ChatCompletion(_ context.Context, _, user string) (string, summarize.TokenUsage, error) {
	return "## Goal\n" + user, summarize.TokenUsage{}, nil
}

func atomicTranscript(t *testing.T, dir, name string, parts ...[2]string) {
	t.Helper()
	var sb strings.Builder
	for _, p := range parts {
		cwd, tag := p[0], p[1]
		for i := 0; i < 3; i++ {
			for _, rec := range []map[string]any{
				{"type": "user", "timestamp": "2026-01-01T10:00:00Z", "cwd": cwd, "message": map[string]any{"role": "user", "content": fmt.Sprintf("%s-q%d", tag, i)}},
				{"type": "assistant", "timestamp": "2026-01-01T10:00:01Z", "cwd": cwd, "message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": fmt.Sprintf("%s-a%d", tag, i)}}}},
			} {
				line, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				sb.Write(line)
				sb.WriteByte('\n')
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSummarizedReconciliationIsAtomic runs the production summary persistence
// path (HarvestSummarizer over a real Persister): when the second owner's write
// fails, the previous state is fully intact, and the next cycle converges.
func TestSummarizedReconciliationIsAtomic(t *testing.T) {
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)

	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	child := filepath.Join(parent, "child")
	for _, p := range []string{child} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hashes := map[string]string{}
	register := func(name, path string) {
		hash, err := storage.WorkspaceHash(path)
		if err != nil {
			t.Fatal(err)
		}
		hashes[name] = hash
		if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: hash, Path: path, Name: "atomic-" + name}); err != nil {
			t.Fatal(err)
		}
	}
	register("parent", parent)

	baseDir := filepath.Join(root, "projects")
	leaf := filepath.Join(baseDir, harvest.EncodeClaudeProjectsDir(parent))
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	atomicTranscript(t, leaf, "ses_atomic", [2]string{parent, "parentPart"}, [2]string{child, "childPart"})
	atomicTranscript(t, leaf, "ses_allchild", [2]string{child, "onlyChild"})

	persister := summarize.NewPersister(db, nil, false, "", zerolog.Nop())
	summarizer := summarize.NewHarvestSummarizer(summarize.NewPipeline(echoLLM{}, nil, 1, zerolog.Nop()), persister, zerolog.Nop())
	h := harvest.NewClaudeCodeDiscoveryHarvester(db, zerolog.Nop(), func() []string { return []string{baseDir} })
	h.SetSummarizerForTest(summarizer)

	stored := func(name, session string) *sqlc.DocumentView {
		t.Helper()
		row, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: "summary://claude/" + session, WorkspaceHash: hashes[name]})
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return &row
	}
	if _, _, errCount := h.HarvestAll(ctx, nil); errCount != 0 {
		t.Fatalf("cycle 1 errors = %d", errCount)
	}
	splitBefore, allBefore := stored("parent", "ses_atomic"), stored("parent", "ses_allchild")
	if splitBefore == nil || !strings.Contains(splitBefore.Content, "childPart") || allBefore == nil {
		t.Fatal("precondition: the parent holds both summaries, child records included")
	}

	register("child", child)
	fail := []string{
		`CREATE FUNCTION inject_doc_failure() RETURNS trigger AS $$ BEGIN
			IF NEW.workspace_hash = '` + hashes["child"] + `' THEN RAISE EXCEPTION 'injected document write failure'; END IF;
			RETURN NEW; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER inject_doc_failure BEFORE INSERT OR UPDATE ON documents FOR EACH ROW EXECUTE FUNCTION inject_doc_failure()`,
	}
	for _, s := range fail {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, errCount := h.HarvestAll(ctx, nil); errCount == 0 {
		t.Fatal("cycle 2 must report the injected failure of the child's write")
	}
	for session, before := range map[string]*sqlc.DocumentView{"ses_atomic": splitBefore, "ses_allchild": allBefore} {
		after := stored("parent", session)
		if after == nil || after.ID != before.ID || after.ContentHash != before.ContentHash || after.Content != before.Content {
			t.Fatalf("%s: the parent's previous summary must be untouched when the child's write fails", session)
		}
		if stored("child", session) != nil {
			t.Fatalf("%s: nothing may be stored for the child when its write failed", session)
		}
	}
	var queued int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("queued removals = %d (err %v), want 0 after a rollback", queued, err)
	}

	for _, s := range []string{`DROP TRIGGER inject_doc_failure ON documents`, `DROP FUNCTION inject_doc_failure()`} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, errCount := h.HarvestAll(ctx, nil); errCount != 0 {
		t.Fatalf("cycle 3 errors = %d", errCount)
	}
	if d := stored("child", "ses_atomic"); d == nil || !strings.Contains(d.Content, "childPart") || strings.Contains(d.Content, "parentPart") {
		t.Fatal("child must hold its own records only after the retry")
	}
	if d := stored("parent", "ses_atomic"); d == nil || !strings.Contains(d.Content, "parentPart") || strings.Contains(d.Content, "childPart") {
		t.Fatal("parent must hold its own records only after the retry")
	}
	if stored("parent", "ses_allchild") != nil || stored("child", "ses_allchild") == nil {
		t.Fatal("a transcript entirely in the child moves from the parent to the child")
	}
}

type nulLLM struct{ echoLLM }

func (nulLLM) ChatCompletion(ctx context.Context, sys, user string) (string, summarize.TokenUsage, error) {
	out, usage, err := echoLLM{}.ChatCompletion(ctx, sys, user)
	return out + "\x00tail", usage, err
}

// TestSummaryWithNulDoesNotBlockTheReconciliation: a provider answer PostgreSQL
// would reject is cleaned before the transaction, so every owner still gets
// its share.
func TestSummaryWithNulDoesNotBlockTheReconciliation(t *testing.T) {
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	root := t.TempDir()
	alpha, beta := filepath.Join(root, "alpha"), filepath.Join(root, "beta")
	hashes := map[string]string{}
	for name, path := range map[string]string{"alpha": alpha, "beta": beta} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		hash, err := storage.WorkspaceHash(path)
		if err != nil {
			t.Fatal(err)
		}
		hashes[name] = hash
		if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: hash, Path: path, Name: "nul-" + name}); err != nil {
			t.Fatal(err)
		}
	}
	baseDir := filepath.Join(root, "projects")
	leaf := filepath.Join(baseDir, harvest.EncodeClaudeProjectsDir(alpha))
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	atomicTranscript(t, leaf, "ses_nul", [2]string{alpha, "alphaPart"}, [2]string{beta, "betaPart"})

	persister := summarize.NewPersister(db, nil, false, "", zerolog.Nop())
	h := harvest.NewClaudeCodeDiscoveryHarvester(db, zerolog.Nop(), func() []string { return []string{baseDir} })
	h.SetSummarizerForTest(summarize.NewHarvestSummarizer(summarize.NewPipeline(nulLLM{}, nil, 1, zerolog.Nop()), persister, zerolog.Nop()))
	if _, _, errCount := h.HarvestAll(ctx, nil); errCount != 0 {
		t.Fatalf("errors = %d, want 0", errCount)
	}
	for name, phrase := range map[string]string{"alpha": "alphaPart", "beta": "betaPart"} {
		row, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: "summary://claude/ses_nul", WorkspaceHash: hashes[name]})
		if err != nil {
			t.Fatalf("%s: no document: %v", name, err)
		}
		if strings.ContainsRune(row.Content, 0) || !strings.Contains(row.Content, phrase) {
			t.Fatalf("%s: stored summary must be NUL-free and carry %q", name, phrase)
		}
	}
}
