//go:build integration

package harvest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

type segFixture struct {
	db      *sql.DB
	t       *testing.T
	ctx     context.Context
	q       *sqlc.Queries
	h       *ClaudeCodeDiscoveryHarvester
	leafDir string
	baseDir string
	hashes  map[string]string
	paths   map[string]string
	outside string
}

// newSegFixture registers alpha, beta, and alpha/inner (nested inside alpha)
// under a temp root, with a projects leaf for alpha and beta.
func newSegFixture(t *testing.T) *segFixture {
	t.Helper()
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	f := &segFixture{db: db, t: t, ctx: context.Background(), q: sqlc.New(db), hashes: map[string]string{}, paths: map[string]string{}}

	root := t.TempDir()
	f.paths["alpha"] = filepath.Join(root, "alpha")
	f.paths["inner"] = filepath.Join(root, "alpha", "inner")
	f.paths["beta"] = filepath.Join(root, "beta")
	f.outside = filepath.Join(root, "gamma")
	for _, p := range []string{f.paths["inner"], f.paths["beta"], f.outside, filepath.Join(f.paths["alpha"], "pkg"), filepath.Join(f.paths["inner"], "src")} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	baseDir := filepath.Join(root, "projects")
	f.leafDir = filepath.Join(baseDir, EncodeClaudeProjectsDir(f.paths["alpha"]))
	betaLeaf := filepath.Join(baseDir, EncodeClaudeProjectsDir(f.paths["beta"]))
	for _, p := range []string{f.leafDir, betaLeaf} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, path := range f.paths {
		hash, err := storage.WorkspaceHash(path)
		if err != nil {
			t.Fatal(err)
		}
		f.hashes[name] = hash
		if _, err := f.q.UpsertWorkspace(f.ctx, sqlc.UpsertWorkspaceParams{Hash: hash, Path: path, Name: "seg-" + name}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	f.baseDir = baseDir
	f.h = NewClaudeCodeDiscoveryHarvester(db, zerolog.Nop(), func() []string { return []string{baseDir} })
	return f
}

// turns builds n user/assistant pairs in cwd whose text is tag-0, tag-1, ...
func segTurns(cwd, tag string, n int) []map[string]any {
	var out []map[string]any
	for i := 0; i < n; i++ {
		rec := func(typ string, content any) map[string]any {
			r := map[string]any{"type": typ, "timestamp": "2026-01-01T10:00:00Z", "message": map[string]any{"role": typ, "content": content}}
			if cwd != "" {
				r["cwd"] = cwd
			}
			return r
		}
		out = append(out, rec("user", fmt.Sprintf("%s-q%d", tag, i)),
			rec("assistant", []map[string]any{{"type": "text", "text": fmt.Sprintf("%s-a%d", tag, i)}}))
	}
	return out
}

func (f *segFixture) write(name string, parts ...[]map[string]any) {
	f.t.Helper()
	var buf bytes.Buffer
	for _, part := range parts {
		for _, rec := range part {
			line, err := json.Marshal(rec)
			if err != nil {
				f.t.Fatal(err)
			}
			buf.Write(line)
			buf.WriteByte('\n')
		}
	}
	if err := os.WriteFile(filepath.Join(f.leafDir, name+".jsonl"), buf.Bytes(), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *segFixture) harvest() (int, int) {
	f.t.Helper()
	harvested, _, errCount := f.h.HarvestAll(f.ctx, nil)
	return harvested, errCount
}

// doc returns the stored document of a session in a workspace, or nil.
func (f *segFixture) doc(ws, session string) *sqlc.DocumentView {
	f.t.Helper()
	row, err := f.q.GetDocumentBySourcePath(f.ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath: "summary://claude/" + session, WorkspaceHash: f.hashes[ws]})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return &row
}

func (f *segFixture) assertContent(ws, session string, present, absent []string) {
	f.t.Helper()
	d := f.doc(ws, session)
	if d == nil {
		f.t.Fatalf("%s: no document in %s", session, ws)
	}
	for _, s := range present {
		if !strings.Contains(d.Content, s) {
			f.t.Errorf("%s in %s: missing %q", session, ws, s)
		}
	}
	for _, s := range absent {
		if strings.Contains(d.Content, s) {
			f.t.Errorf("%s in %s: must not contain %q", session, ws, s)
		}
	}
}

func (f *segFixture) assertNoDoc(ws, session string) {
	f.t.Helper()
	if f.doc(ws, session) != nil {
		f.t.Fatalf("%s must not be persisted in %s", session, ws)
	}
}

// TestClaudeDiscoverySegmentation drives the discovery harvester over every
// attribution scenario against a real schema and asserts, per workspace, which
// records landed where.
func TestClaudeDiscoverySegmentation(t *testing.T) {
	f := newSegFixture(t)
	alpha, inner, beta := f.paths["alpha"], f.paths["inner"], f.paths["beta"]
	alphaSub, innerSub := filepath.Join(alpha, "pkg"), filepath.Join(inner, "src")

	f.write("ses_single", segTurns(alpha, "single", 3))
	f.write("ses_subdirs", segTurns(alpha, "rootpart", 3), segTurns(alphaSub, "subpart", 3))
	f.write("ses_move", segTurns(alpha, "mvA", 3), segTurns(alphaSub, "mvAsub", 2), segTurns(beta, "mvB", 3))
	f.write("ses_nested", segTurns(alpha, "nestA", 3), segTurns(innerSub, "nestInner", 3))
	f.write("ses_outside", segTurns(f.outside, "out", 4))
	f.write("ses_mixed", segTurns(alpha, "mixA", 3), segTurns(f.outside, "mixOut", 3))
	f.write("ses_lead", segTurns("", "lead", 1), segTurns(alpha, "leadA", 2))
	f.write("ses_middle", segTurns(alpha, "midA", 2), segTurns("", "midNoCwd", 1), segTurns(alpha, "midB", 2))
	f.write("ses_boundary", segTurns(alpha, "bndA", 3), segTurns("", "bndNoCwd", 1), segTurns(beta, "bndB", 3))
	f.write("ses_nocwd", segTurns("", "nocwd", 2))

	harvested, errCount := f.harvest()
	if harvested != 12 || errCount != 0 {
		t.Fatalf("harvest = %d harvested, %d errors; want 12/0", harvested, errCount)
	}

	f.assertContent("alpha", "ses_single", []string{"single-q0", "single-a2"}, []string{"segment break"})
	f.assertContent("alpha", "ses_subdirs", []string{"rootpart-q0", "subpart-a2"}, []string{"segment break"})
	f.assertNoDoc("beta", "ses_subdirs")

	// alpha -> alpha/pkg -> beta: boundary records are the last two of alpha's
	// view (mvAsub turn 1) and the first two of beta's (mvB turn 0).
	f.assertContent("alpha", "ses_move", []string{"mvA-q0", "mvA-a2", "mvAsub-q0", "mvAsub-a0"}, []string{"mvAsub-q1", "mvB"})
	f.assertContent("beta", "ses_move", []string{"mvB-q1", "mvB-a2"}, []string{"mvB-q0", "mvB-a0", "mvA"})

	// alpha/inner is its own registered workspace nested inside alpha.
	f.assertContent("alpha", "ses_nested", []string{"nestA-q0"}, []string{"nestInner"})
	f.assertContent("inner", "ses_nested", []string{"nestInner-q1"}, []string{"nestA", "nestInner-q0"})

	for _, ws := range []string{"alpha", "inner", "beta"} {
		f.assertNoDoc(ws, "ses_outside")
	}
	f.assertContent("alpha", "ses_mixed", []string{"mixA-q0"}, []string{"mixOut"})

	f.assertContent("alpha", "ses_lead", []string{"lead-q0", "leadA-q1"}, nil)
	f.assertContent("alpha", "ses_middle", []string{"midA-q0", "midNoCwd-q0", "midB-a1"}, nil)

	// The cwd-less turn right before the move sits inside alpha's boundary
	// window and is dropped; neither side sees it.
	f.assertContent("alpha", "ses_boundary", []string{"bndA-q0", "bndA-a2"}, []string{"bndNoCwd", "bndB"})
	f.assertContent("beta", "ses_boundary", []string{"bndB-q1"}, []string{"bndNoCwd", "bndB-q0", "bndA"})

	f.assertContent("alpha", "ses_nocwd", []string{"nocwd-q0", "nocwd-a1"}, nil)

	// Provenance: whole transcripts carry none, segmented ones say what was
	// omitted and never name another workspace's location.
	var meta map[string]any
	if err := json.Unmarshal(f.doc("alpha", "ses_single").Metadata.RawMessage, &meta); err != nil {
		t.Fatal(err)
	}
	if _, has := meta["segmentation"]; has {
		t.Fatalf("whole transcript must not carry segmentation metadata: %v", meta)
	}
	raw := f.doc("alpha", "ses_move").Metadata.RawMessage
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	seg, ok := meta["segmentation"].(map[string]any)
	if !ok {
		t.Fatalf("segmented transcript missing segmentation metadata: %s", raw)
	}
	if omitted := seg["omitted"].(map[string]any); omitted["other_workspace"].(float64) != 6 {
		t.Fatalf("omitted = %v, want 6 records owned by the other workspace", omitted)
	}
	for _, s := range []string{beta, "beta", f.hashes["beta"]} {
		if strings.Contains(string(raw), s) {
			t.Fatalf("alpha's provenance leaks %q: %s", s, raw)
		}
	}

	// A second cycle has nothing new to do and duplicates nothing.
	if harvested, errCount := f.harvest(); harvested != 0 || errCount != 0 {
		t.Fatalf("second cycle = %d harvested, %d errors; want 0/0", harvested, errCount)
	}
}

// TestClaudeDiscoverySegmentationSymlinkedRoot registers a workspace through a
// symlink while the transcript records the real path of a subdirectory.
func TestClaudeDiscoverySegmentationSymlinkedRoot(t *testing.T) {
	f := newSegFixture(t)
	root := t.TempDir()
	real := filepath.Join(root, "real")
	link := filepath.Join(root, "link")
	if err := os.MkdirAll(filepath.Join(real, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	hash, err := storage.WorkspaceHash(link)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.UpsertWorkspace(f.ctx, sqlc.UpsertWorkspaceParams{Hash: hash, Path: link, Name: "seg-link"}); err != nil {
		t.Fatal(err)
	}
	f.hashes["link"] = hash
	leaf := filepath.Join(f.baseDir, EncodeClaudeProjectsDir(link))
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	f.leafDir = leaf
	f.write("ses_link", segTurns(filepath.Join(real, "pkg"), "viaReal", 2))

	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("harvest = %d/%d, want 1/0", harvested, errCount)
	}
	f.assertContent("link", "ses_link", []string{"viaReal-q0", "viaReal-a1"}, nil)
}

// TestClaudeDiscoverySegmentationGrowthAndLateRegistration covers a transcript
// that grows after its first harvest and a workspace registered after records
// for it were already dropped.
func TestClaudeDiscoverySegmentationGrowthAndLateRegistration(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]
	delta := filepath.Join(filepath.Dir(alpha), "delta")
	if err := os.MkdirAll(delta, 0o755); err != nil {
		t.Fatal(err)
	}

	// Cycle 1: alpha only. The tail in delta belongs to no registered workspace.
	f.write("ses_grow", segTurns(alpha, "grA", 3), segTurns(delta, "grD", 3))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("cycle 1 = %d/%d, want 1/0", harvested, errCount)
	}
	f.assertContent("alpha", "ses_grow", []string{"grA-q0"}, []string{"grD"})
	before := f.doc("alpha", "ses_grow").ContentHash

	// Cycle 2: delta is registered afterwards and gets its records without a restart.
	hash, err := storage.WorkspaceHash(delta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.UpsertWorkspace(f.ctx, sqlc.UpsertWorkspaceParams{Hash: hash, Path: delta, Name: "seg-delta"}); err != nil {
		t.Fatal(err)
	}
	f.hashes["delta"] = hash
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("cycle 2 = %d/%d, want 1/0 (only delta's new document)", harvested, errCount)
	}
	f.assertContent("delta", "ses_grow", []string{"grD-q1"}, []string{"grA", "grD-q0"})
	if got := f.doc("alpha", "ses_grow").ContentHash; got != before {
		t.Fatalf("alpha's existing document was rewritten: %s -> %s", before, got)
	}

	// Cycle 3: the transcript grows into beta; beta gets a document, others are untouched.
	f.write("ses_grow", segTurns(alpha, "grA", 3), segTurns(delta, "grD", 3), segTurns(beta, "grB", 3))
	if harvested, errCount := f.harvest(); harvested != 2 || errCount != 0 {
		t.Fatalf("cycle 3 = %d/%d, want 2/0 (beta's new document and delta's revised one)", harvested, errCount)
	}
	f.assertContent("beta", "ses_grow", []string{"grB-q1"}, []string{"grA", "grD", "grB-q0"})
	f.assertContent("delta", "ses_grow", []string{"grD-q1"}, []string{"grD-q2", "grD-a2", "grB"})
	if got := f.doc("alpha", "ses_grow").ContentHash; got != before {
		t.Fatalf("alpha's existing document was rewritten on growth")
	}
}

// TestClaudeDiscoverySegmentationRestoresAfterWorkspaceReset deletes a
// workspace's session documents (what a forced re-init does) and expects the
// next cycle on the same discovery instance to write them back.
func TestClaudeDiscoverySegmentationRestoresAfterWorkspaceReset(t *testing.T) {
	f := newSegFixture(t)
	f.write("ses_reset", segTurns(f.paths["alpha"], "rs", 3))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("cycle 1 = %d/%d, want 1/0", harvested, errCount)
	}
	if _, err := f.q.DeleteDocumentByIDAndWorkspace(f.ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{
		ID: f.doc("alpha", "ses_reset").ID, WorkspaceHash: f.hashes["alpha"]}); err != nil {
		t.Fatal(err)
	}
	f.assertNoDoc("alpha", "ses_reset")
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("cycle 2 = %d/%d, want 1/0 (document restored)", harvested, errCount)
	}
	f.assertContent("alpha", "ses_reset", []string{"rs-q0"}, nil)
}

func (f *segFixture) unregister(name string) {
	f.t.Helper()
	if _, err := f.db.ExecContext(f.ctx, "DELETE FROM workspaces WHERE hash = $1", f.hashes[name]); err != nil {
		f.t.Fatal(err)
	}
}

func (f *segFixture) register(name string) {
	f.t.Helper()
	if _, err := f.q.UpsertWorkspace(f.ctx, sqlc.UpsertWorkspaceParams{Hash: f.hashes[name], Path: f.paths[name], Name: "seg-" + name}); err != nil {
		f.t.Fatal(err)
	}
}

// TestClaudeDiscoveryNestedChildTakesOwnershipFromParent: a nested workspace
// registered after its parent already stored the transcript must receive its
// records, and the parent must stop holding them.
func TestClaudeDiscoveryNestedChildTakesOwnershipFromParent(t *testing.T) {
	f := newSegFixture(t)
	alpha, innerSub := f.paths["alpha"], filepath.Join(f.paths["inner"], "src")
	f.unregister("inner")

	f.write("ses_split", segTurns(alpha, "parentPart", 3), segTurns(innerSub, "childPart", 3))
	f.write("ses_allchild", segTurns(innerSub, "onlyChild", 3))
	if harvested, errCount := f.harvest(); harvested != 2 || errCount != 0 {
		t.Fatalf("cycle 1 = %d/%d, want 2/0 (the parent owns everything while the child is unregistered)", harvested, errCount)
	}
	f.assertContent("alpha", "ses_split", []string{"parentPart-q0", "childPart-q1"}, nil)
	f.assertContent("alpha", "ses_allchild", []string{"onlyChild-q0"}, nil)

	f.register("inner")
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 2 errors = %d", errCount)
	}
	f.assertContent("inner", "ses_split", []string{"childPart-q1", "childPart-a2"}, []string{"parentPart"})
	f.assertContent("alpha", "ses_split", []string{"parentPart-q0"}, []string{"childPart"})
	f.assertContent("inner", "ses_allchild", []string{"onlyChild-q0"}, nil)
	f.assertNoDoc("alpha", "ses_allchild")
}

// TestClaudeDiscoveryGrowthAcrossBoundaryAndBack: a transcript that starts in
// one workspace, grows across a boundary and then returns. The records around
// each boundary must be gone from both workspaces once the boundary is known,
// and the returning records must not be lost.
func TestClaudeDiscoveryGrowthAcrossBoundaryAndBack(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]

	f.write("ses_live", segTurns(alpha, "gA", 3))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("cycle 1 = %d/%d, want 1/0", harvested, errCount)
	}
	f.assertContent("alpha", "ses_live", []string{"gA-q0"}, nil)

	// The transcript crosses into beta: alpha's last two records may carry the
	// move and must be revised out of the stored document.
	f.write("ses_live", segTurns(alpha, "gA", 3), segTurns(beta, "gB", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 2 errors = %d", errCount)
	}
	f.assertContent("alpha", "ses_live", []string{"gA-q0", "gA-a1"}, []string{"gA-q2", "gA-a2", "gB"})
	f.assertContent("beta", "ses_live", []string{"gB-q1", "gB-a1"}, []string{"gB-q0", "gB-a0", "gA"})

	// It returns to alpha: the returning records arrive in alpha, and beta's
	// tail, now followed by a boundary, is revised out of beta.
	f.write("ses_live", segTurns(alpha, "gA", 3), segTurns(beta, "gB", 3), segTurns(alpha, "gR", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 3 errors = %d", errCount)
	}
	f.assertContent("alpha", "ses_live", []string{"gA-q0", "gA-a1", "gR-q1", "gR-a2", "segment break"}, []string{"gA-q2", "gA-a2", "gR-q0", "gR-a0", "gB"})
	f.assertContent("beta", "ses_live", []string{"gB-q1", "gB-a1"}, []string{"gB-q0", "gB-q2", "gB-a2", "gA", "gR"})
}

// removingSummarizer stores a summary document like countingSummarizer and
// counts how often the harvester drains the queue of export removals.
type removingSummarizer struct {
	countingSummarizer
	drains int
}

// SummarizeAndPersist keeps the tags the harvester passes, like the real
// persister, so the stored summary carries its ownership signature.
func (r *removingSummarizer) SummarizeAndPersist(ctx context.Context, content string, meta SummaryMeta) error {
	r.calls.Add(1)
	_, err := r.db.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: meta.WorkspaceHash,
		ContentHash:   "summary-hash-" + meta.SessionID,
		Title:         "Summary: " + meta.Title,
		Content:       "# summary\nstored",
		SourcePath:    "summary://claude/" + meta.SessionID,
		Collection:    "sessions",
		Tags:          append([]string{"summary", "claude"}, meta.Tags...),
	})
	return err
}

func (r *removingSummarizer) DrainExportRemovals(context.Context) { r.drains++ }

// TestClaudeDiscoveryReplacedSummaryDocsLoseTheirDiskExports: when a nested
// workspace takes records from its parent, the parent's stored summary is
// replaced or removed and its export is queued for removal.
func TestClaudeDiscoveryReplacedSummaryDocsLoseTheirDiskExports(t *testing.T) {
	f := newSegFixture(t)
	innerSub := filepath.Join(f.paths["inner"], "src")
	f.unregister("inner")
	sum := &removingSummarizer{countingSummarizer: countingSummarizer{db: f.q}}
	f.h.setSummarizer(sum)

	f.write("ses_exp", segTurns(innerSub, "exp", 3))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("cycle 1 = %d/%d, want 1/0", harvested, errCount)
	}
	f.register("inner")
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 2 errors = %d", errCount)
	}
	f.assertNoDoc("alpha", "ses_exp")
	var queued int
	if err := f.db.QueryRow(`SELECT count(*) FROM pending_export_removals WHERE workspace_hash = $1 AND source = 'claude' AND title = 'Claude Code Session ses_exp'`, f.hashes["alpha"]).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 1 || sum.drains == 0 {
		t.Fatalf("queued removals = %d, drains = %d; want the parent's export queued once and a drain attempted", queued, sum.drains)
	}
	if f.doc("inner", "ses_exp") == nil {
		t.Fatal("child must receive the transcript")
	}
}

// failDocWritesFor makes every insert or update of a document in the workspace
// fail, the way #774's persistence-failure test does, until the returned
// function is called.
func (f *segFixture) failDocWritesFor(name string) (restore func()) {
	f.t.Helper()
	stmts := []string{
		`CREATE FUNCTION inject_doc_failure() RETURNS trigger AS $$ BEGIN
			IF NEW.workspace_hash = '` + f.hashes[name] + `' THEN RAISE EXCEPTION 'injected document write failure'; END IF;
			RETURN NEW; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER inject_doc_failure BEFORE INSERT OR UPDATE ON documents FOR EACH ROW EXECUTE FUNCTION inject_doc_failure()`,
	}
	for _, s := range stmts {
		if _, err := f.db.ExecContext(f.ctx, s); err != nil {
			f.t.Fatal(err)
		}
	}
	return func() {
		for _, s := range []string{`DROP TRIGGER inject_doc_failure ON documents`, `DROP FUNCTION inject_doc_failure()`} {
			if _, err := f.db.ExecContext(f.ctx, s); err != nil {
				f.t.Fatal(err)
			}
		}
	}
}

func (f *segFixture) pendingRemovals() int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRowContext(f.ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// TestClaudeDiscoveryFailedWriteLeavesPreviousStateIntact: when one owner's new
// document cannot be written, no other owner's document is replaced or removed,
// and the next cycle converges.
func TestClaudeDiscoveryFailedWriteLeavesPreviousStateIntact(t *testing.T) {
	f := newSegFixture(t)
	alpha, innerSub := f.paths["alpha"], filepath.Join(f.paths["inner"], "src")
	f.unregister("inner")

	f.write("ses_split", segTurns(alpha, "parentPart", 3), segTurns(innerSub, "childPart", 3))
	f.write("ses_allchild", segTurns(innerSub, "onlyChild", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 1 errors = %d", errCount)
	}
	splitBefore, allChildBefore := f.doc("alpha", "ses_split"), f.doc("alpha", "ses_allchild")

	f.register("inner")
	restore := f.failDocWritesFor("inner")
	if _, errCount := f.harvest(); errCount == 0 {
		t.Fatal("cycle 2 must report the injected write failure")
	}
	for session, before := range map[string]*sqlc.DocumentView{"ses_split": splitBefore, "ses_allchild": allChildBefore} {
		after := f.doc("alpha", session)
		if after == nil || after.ID != before.ID || after.ContentHash != before.ContentHash || after.Content != before.Content {
			t.Fatalf("%s: the parent's previous document must be untouched while the child's write fails", session)
		}
		f.assertNoDoc("inner", session)
	}
	if n := f.pendingRemovals(); n != 0 {
		t.Fatalf("pending export removals = %d, want 0 after a rolled-back reconciliation", n)
	}

	restore()
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 3 errors = %d", errCount)
	}
	f.assertContent("inner", "ses_split", []string{"childPart-q1"}, []string{"parentPart"})
	f.assertContent("alpha", "ses_split", []string{"parentPart-q0"}, []string{"childPart"})
	f.assertNoDoc("alpha", "ses_allchild")
	f.assertContent("inner", "ses_allchild", []string{"onlyChild-q0"}, nil)
}

// TestClaudeDiscoveryRewriteWithSameShapeIsRevised: a transcript rewritten in
// place with the same line ranges (a compaction, a redaction) replaces the
// stored documents, while an ordinary append to the open last segment leaves
// them alone.
func TestClaudeDiscoveryRewriteWithSameShapeIsRevised(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]

	f.write("ses_rw", segTurns(alpha, "orig", 3), segTurns(beta, "bOne", 3), segTurns(alpha, "tail", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 1 errors = %d", errCount)
	}
	f.assertContent("alpha", "ses_rw", []string{"orig-q0", "tail-q1"}, nil)
	before := f.doc("alpha", "ses_rw")

	// An append to the open last segment keeps the shape of the earlier ones.
	f.write("ses_rw", segTurns(alpha, "orig", 3), segTurns(beta, "bOne", 3), segTurns(alpha, "tail", 4))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 2 errors = %d", errCount)
	}
	same := f.doc("alpha", "ses_rw")
	if same.ContentHash != before.ContentHash || !same.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("an append to the open segment must not rewrite the stored document")
	}

	// The same line ranges with different content in a closed segment.
	f.write("ses_rw", segTurns(alpha, "edit", 3), segTurns(beta, "bTwo", 3), segTurns(alpha, "tail", 4))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 3 errors = %d", errCount)
	}
	f.assertContent("alpha", "ses_rw", []string{"edit-q0"}, []string{"orig"})
	f.assertContent("beta", "ses_rw", []string{"bTwo-q1"}, []string{"bOne"})
	if f.doc("alpha", "ses_rw").ID != before.ID {
		t.Fatal("a revised document keeps its id")
	}
}

// TestClaudeDiscoveryLegacyUnsignedParentDocumentIsLeftAlone: a document stored
// before segmentation exists holds a session whose cwd is exactly the parent
// root (anything with another cwd was skipped), so a nested child that
// registers later cannot own any of it and the document stays as it is.
func TestClaudeDiscoveryLegacyUnsignedParentDocumentIsLeftAlone(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	cwdless := segTurns("", "plain", 2)
	for _, r := range cwdless {
		delete(r, "cwd")
	}
	f.write("ses_legacy", segTurns(alpha, "legacyRoot", 3))
	f.write("ses_nocwd", cwdless)
	for session, body := range map[string]string{"ses_legacy": "legacy body, stored before segmentation", "ses_nocwd": "legacy cwd-less body"} {
		if _, err := f.q.UpsertDocumentBySourcePath(f.ctx, sqlc.UpsertDocumentBySourcePathParams{
			WorkspaceHash: f.hashes["alpha"], ContentHash: "legacy-" + session, Title: "Claude Code Session " + session,
			Content: body, SourcePath: "summary://claude/" + session, Collection: "sessions",
			Tags: []string{"claude_code", "session", "fallback"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("harvest errors = %d", errCount)
	}
	for session, body := range map[string]string{"ses_legacy": "legacy body, stored before segmentation", "ses_nocwd": "legacy cwd-less body"} {
		d := f.doc("alpha", session)
		if d == nil || d.Content != body {
			t.Fatalf("%s: legacy parent document must be kept as it was", session)
		}
		f.assertNoDoc("inner", session)
	}
}

// TestClaudeDiscoveryRevisedDocumentKeepsItsID: documents revised after a
// later boundary keep their id, so saved references and supersedes links
// still resolve.
func TestClaudeDiscoveryRevisedDocumentKeepsItsID(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]
	f.write("ses_id", segTurns(alpha, "idA", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 1 errors = %d", errCount)
	}
	before := f.doc("alpha", "ses_id")
	f.write("ses_id", segTurns(alpha, "idA", 3), segTurns(beta, "idB", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 2 errors = %d", errCount)
	}
	after := f.doc("alpha", "ses_id")
	if after.ID != before.ID || after.ContentHash == before.ContentHash {
		t.Fatalf("id kept = %v, content revised = %v; want both true", after.ID == before.ID, after.ContentHash != before.ContentHash)
	}
	if n := f.pendingRemovals(); n != 1 {
		t.Fatalf("queued removals = %d, want the replaced raw document's export queued once", n)
	}
}

// TestClaudeDiscoveryInterruptedRevisionStillQueuesTheOldExport: a summary that
// replaced a parent's document commits on its own; if the child's write then
// fails, the old export must already be queued for removal.
func TestClaudeDiscoveryInterruptedRevisionStillQueuesTheOldExport(t *testing.T) {
	f := newSegFixture(t)
	alpha, innerSub := f.paths["alpha"], filepath.Join(f.paths["inner"], "src")
	f.unregister("inner")
	sum := &removingSummarizer{countingSummarizer: countingSummarizer{db: f.q}}
	f.h.setSummarizer(sum)

	f.write("ses_int", segTurns(alpha, "intParent", 3), segTurns(innerSub, "intChild", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("cycle 1 errors = %d", errCount)
	}
	f.register("inner")
	restore := f.failDocWritesFor("inner")
	defer restore()
	if _, errCount := f.harvest(); errCount == 0 {
		t.Fatal("cycle 2 must report the injected write failure")
	}
	var queued int
	if err := f.db.QueryRowContext(f.ctx, `SELECT count(*) FROM pending_export_removals WHERE workspace_hash = $1 AND title = 'Claude Code Session ses_int'`, f.hashes["alpha"]).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("queued removals for the parent = %d, want 1 although retirement never ran", queued)
	}
}
