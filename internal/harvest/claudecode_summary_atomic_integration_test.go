//go:build integration

package harvest_test

import (
	"bytes"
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

// atomicEnv is a parent workspace with a nested child to register later, one
// transcript split across both and one entirely in the child, summarized by the
// production HarvestSummarizer over a real Persister that exports to disk.
type atomicEnv struct {
	t      *testing.T
	ctx    context.Context
	db     *sql.DB
	q      *sqlc.Queries
	h      *harvest.ClaudeCodeDiscoveryHarvester
	hashes map[string]string
	paths  map[string]string
	out    string
	logs   *bytes.Buffer
}

func newAtomicEnv(t *testing.T) *atomicEnv {
	t.Helper()
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	root := t.TempDir()
	e := &atomicEnv{t: t, ctx: ctx, db: db, q: sqlc.New(db), hashes: map[string]string{}, paths: map[string]string{
		"parent": filepath.Join(root, "parent"), "child": filepath.Join(root, "parent", "child")},
		out: filepath.Join(root, "exports"), logs: &bytes.Buffer{}}
	if err := os.MkdirAll(e.paths["child"], 0o755); err != nil {
		t.Fatal(err)
	}
	e.register("parent")

	baseDir := filepath.Join(root, "projects")
	leaf := filepath.Join(baseDir, harvest.EncodeClaudeProjectsDir(e.paths["parent"]))
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	atomicTranscript(t, leaf, "ses_atomic", [2]string{e.paths["parent"], "parentPart"}, [2]string{e.paths["child"], "childPart"})
	atomicTranscript(t, leaf, "ses_allchild", [2]string{e.paths["child"], "onlyChild"})

	persister := summarize.NewPersister(db, nil, true, e.out, zerolog.New(e.logs))
	summarizer := summarize.NewHarvestSummarizer(summarize.NewPipeline(echoLLM{}, nil, 1, zerolog.Nop()), persister, zerolog.Nop())
	e.h = harvest.NewClaudeCodeDiscoveryHarvester(db, zerolog.Nop(), func() []string { return []string{baseDir} })
	e.h.SetSummarizerForTest(summarizer)
	return e
}

func (e *atomicEnv) register(name string) {
	e.t.Helper()
	hash, err := storage.WorkspaceHash(e.paths[name])
	if err != nil {
		e.t.Fatal(err)
	}
	e.hashes[name] = hash
	if _, err := e.q.UpsertWorkspace(e.ctx, sqlc.UpsertWorkspaceParams{Hash: hash, Path: e.paths[name], Name: "atomic-" + name}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *atomicEnv) harvestErrors() int {
	e.t.Helper()
	_, _, errCount := e.h.HarvestAll(e.ctx, nil)
	return errCount
}

func (e *atomicEnv) stored(name, session string) *sqlc.DocumentView {
	e.t.Helper()
	row, err := e.q.GetDocumentBySourcePath(e.ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: "summary://claude/" + session, WorkspaceHash: e.hashes[name]})
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return &row
}

// exports lists the export files of a workspace and their content.
func (e *atomicEnv) exports(name string) map[string]string {
	e.t.Helper()
	files, err := filepath.Glob(filepath.Join(e.out, summarize.WorkspaceFolderName("atomic-"+name, e.hashes[name]), "*.md"))
	if err != nil {
		e.t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			e.t.Fatal(err)
		}
		got[f] = string(b)
	}
	return got
}

func (e *atomicEnv) failChildWrites() (restore func()) {
	e.t.Helper()
	for _, s := range []string{
		`CREATE FUNCTION inject_doc_failure() RETURNS trigger AS $$ BEGIN
			IF NEW.workspace_hash = '` + e.hashes["child"] + `' THEN RAISE EXCEPTION 'injected document write failure'; END IF;
			RETURN NEW; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER inject_doc_failure BEFORE INSERT OR UPDATE ON documents FOR EACH ROW EXECUTE FUNCTION inject_doc_failure()`,
	} {
		if _, err := e.db.ExecContext(e.ctx, s); err != nil {
			e.t.Fatal(err)
		}
	}
	return func() {
		for _, s := range []string{`DROP TRIGGER inject_doc_failure ON documents`, `DROP FUNCTION inject_doc_failure()`} {
			if _, err := e.db.ExecContext(e.ctx, s); err != nil {
				e.t.Fatal(err)
			}
		}
	}
}

// TestSummarizedReconciliationIsAtomic runs the production summary persistence
// path: when the second owner's write fails, the previous state (documents and
// exports) is fully intact, and the next cycle converges and removes the
// parent's obsolete exports after the commit.
func TestSummarizedReconciliationIsAtomic(t *testing.T) {
	e := newAtomicEnv(t)
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("cycle 1 errors = %d", n)
	}
	splitBefore, allBefore := e.stored("parent", "ses_atomic"), e.stored("parent", "ses_allchild")
	exportsBefore := e.exports("parent")
	if splitBefore == nil || !strings.Contains(splitBefore.Content, "childPart") || allBefore == nil || len(exportsBefore) != 2 {
		t.Fatalf("precondition: the parent holds both summaries (child records included) and exports both, exports = %d", len(exportsBefore))
	}

	e.register("child")
	restore := e.failChildWrites()
	if n := e.harvestErrors(); n == 0 {
		t.Fatal("cycle 2 must report the injected failure of the child's write")
	}
	for session, before := range map[string]*sqlc.DocumentView{"ses_atomic": splitBefore, "ses_allchild": allBefore} {
		after := e.stored("parent", session)
		if after == nil || after.ID != before.ID || after.ContentHash != before.ContentHash || after.Content != before.Content {
			t.Fatalf("%s: the parent's previous summary must be untouched when the child's write fails", session)
		}
		if e.stored("child", session) != nil {
			t.Fatalf("%s: nothing may be stored for the child when its write failed", session)
		}
	}
	if got := e.exports("parent"); fmt.Sprint(got) != fmt.Sprint(exportsBefore) {
		t.Fatalf("the parent's exports must not change before a commit, got %v", got)
	}

	restore()
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("cycle 3 errors = %d", n)
	}
	if d := e.stored("child", "ses_atomic"); d == nil || !strings.Contains(d.Content, "childPart") || strings.Contains(d.Content, "parentPart") {
		t.Fatal("child must hold its own records only after the retry")
	}
	if d := e.stored("parent", "ses_atomic"); d == nil || !strings.Contains(d.Content, "parentPart") || strings.Contains(d.Content, "childPart") {
		t.Fatal("parent must hold its own records only after the retry")
	}
	if e.stored("parent", "ses_allchild") != nil || e.stored("child", "ses_allchild") == nil {
		t.Fatal("a transcript entirely in the child moves from the parent to the child")
	}
	// Exports follow the database: nothing of the child's records stays in the
	// parent's folder, and the child has its own.
	for path, content := range e.exports("parent") {
		if strings.Contains(content, "childPart") || strings.Contains(content, "onlyChild") {
			t.Fatalf("obsolete export left in the parent's folder: %s", path)
		}
	}
	if n := len(e.exports("parent")); n != 1 {
		t.Fatalf("parent exports = %d, want 1 (ses_atomic revised, ses_allchild removed)", n)
	}
	if n := len(e.exports("child")); n != 2 {
		t.Fatalf("child exports = %d, want 2", n)
	}
	if strings.Contains(e.logs.String(), "left on disk") {
		t.Fatalf("no export removal should have failed: %s", e.logs.String())
	}
}

func TestUnreadableExportFolderDoesNotBlockReconciliation(t *testing.T) {
	e := newAtomicEnv(t)
	cleanup := summarize.NewExportCleanup(e.db, e.out, zerolog.Nop())
	e.h.WithExportCleanup(cleanup)
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("initial harvest errors: %d", n)
	}
	var oldPaths []string
	for path := range e.exports("parent") {
		oldPaths = append(oldPaths, path)
	}
	if len(oldPaths) != 2 {
		t.Fatalf("expected 2 old exports, got %d", len(oldPaths))
	}
	folder := filepath.Dir(oldPaths[0])
	if err := os.Chmod(folder, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0700) })
	e.register("child")
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("reconciliation errors: %d", n)
	}
	if e.stored("parent", "ses_allchild") != nil || e.stored("child", "ses_allchild") == nil {
		t.Fatal("ownership reconciliation did not commit")
	}
	if err := cleanup.Drain(e.ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := e.db.QueryRowContext(e.ctx, `SELECT count(*) FROM pending_export_removals WHERE filename_marker <> '' AND attempts=1`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("unresolved entries=%d err=%v", count, err)
	}
	if err := os.Chmod(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.ExecContext(e.ctx, `UPDATE pending_export_removals SET next_attempt_at=now()`); err != nil {
		t.Fatal(err)
	}
	if err := cleanup.Drain(e.ctx); err != nil {
		t.Fatal(err)
	}
	for _, path := range oldPaths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("old export remains: %s (%v)", path, err)
		}
	}
}

func TestExportCleanupQueueRollsBackWithReconciliation(t *testing.T) {
	e := newAtomicEnv(t)
	e.h.WithExportCleanup(summarize.NewExportCleanup(e.db, e.out, zerolog.Nop()))
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("initial harvest errors: %d", n)
	}
	before := e.stored("parent", "ses_allchild")
	e.register("child")
	for _, statement := range []string{
		`CREATE FUNCTION fail_cleanup_queue() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected queue failure'; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER fail_cleanup_queue BEFORE INSERT ON pending_export_removals FOR EACH ROW EXECUTE FUNCTION fail_cleanup_queue()`,
	} {
		if _, err := e.db.ExecContext(e.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.harvestErrors(); n == 0 {
		t.Fatal("expected the injected reconciliation failure")
	}
	after := e.stored("parent", "ses_allchild")
	if after == nil || after.ID != before.ID || after.Content != before.Content || e.stored("child", "ses_allchild") != nil {
		t.Fatal("queue insertion failure did not roll back document reconciliation")
	}
	var count int
	if err := e.db.QueryRowContext(e.ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pending count=%d err=%v", count, err)
	}
	if len(e.exports("parent")) != 2 {
		t.Fatal("failed reconciliation changed the old exports")
	}
}

func TestRenamedWorkspaceObsoleteExportIsQueuedAndRemoved(t *testing.T) {
	e := newAtomicEnv(t)
	cleanup := summarize.NewExportCleanup(e.db, e.out, zerolog.Nop())
	e.h.WithExportCleanup(cleanup)
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("initial harvest errors: %d", n)
	}
	var oldPaths []string
	for path := range e.exports("parent") {
		oldPaths = append(oldPaths, path)
	}
	if len(oldPaths) != 2 {
		t.Fatalf("old exports=%d", len(oldPaths))
	}
	if _, err := e.q.UpsertWorkspace(e.ctx, sqlc.UpsertWorkspaceParams{Hash: e.hashes["parent"], Name: "renamed-parent", Path: e.paths["parent"]}); err != nil {
		t.Fatal(err)
	}
	e.register("child")
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("reconciliation errors: %d", n)
	}
	var count int
	if err := e.db.QueryRowContext(e.ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("queued=%d err=%v", count, err)
	}
	if err := cleanup.Drain(e.ctx); err != nil {
		t.Fatal(err)
	}
	for _, path := range oldPaths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("old export remains: %s (%v)", path, err)
		}
	}
}

// TestObsoleteExportThatCannotBeRemovedWarnsAndHarvestSucceeds: removal is best
// effort. With the parent's export folder read-only the harvest still succeeds,
// the database is correct, and a warning names the leftover file, its owner and
// the reason.
func TestObsoleteExportThatCannotBeRemovedWarnsAndHarvestSucceeds(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove files from a read-only folder")
	}
	e := newAtomicEnv(t)
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("cycle 1 errors = %d", n)
	}
	var leftovers []string
	for path := range e.exports("parent") {
		leftovers = append(leftovers, path)
	}
	dir := filepath.Dir(leftovers[0])
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	e.register("child")
	if n := e.harvestErrors(); n != 0 {
		t.Fatalf("harvest errors = %d, want 0: a failed export removal must not fail the harvest", n)
	}
	if e.stored("parent", "ses_allchild") != nil || e.stored("child", "ses_allchild") == nil {
		t.Fatal("the database must be correct although an export could not be removed")
	}
	logs := e.logs.String()
	for _, want := range []string{`"level":"warn"`, "obsolete summary export left on disk", e.hashes["parent"], dir, "permission denied"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("warning lacks %q: %s", want, logs)
		}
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
