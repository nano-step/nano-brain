//go:build integration

package harvest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

// longTurns builds n user/assistant pairs whose texts are about 600 bytes each,
// so a session of a few dozen turns spans many chunks.
func longTurns(cwd, tag string, from, n int) []map[string]any {
	turns := segTurns(cwd, tag, from+n)[2*from:]
	for i, r := range turns {
		text := fmt.Sprintf("%s-%d ", tag, 2*from+i)
		r["message"] = map[string]any{"role": r["type"], "content": strings.Repeat(text, 600/len(text))}
	}
	return turns
}

// bookkeeping is a record Claude Code writes without a cwd and that is never
// rendered.
func bookkeeping(n int) []map[string]any {
	var out []map[string]any
	for i := 0; i < n; i++ {
		out = append(out, map[string]any{"type": "api-request", "requestId": fmt.Sprintf("req-%d", i)})
	}
	return out
}

// auditWrites counts every row written to the store from now on.
func (f *segFixture) auditWrites() {
	f.t.Helper()
	stmts := []string{
		`CREATE TABLE write_audit (tbl text, op text)`,
		`CREATE FUNCTION audit_write() RETURNS trigger AS $$ BEGIN
			INSERT INTO write_audit VALUES (TG_TABLE_NAME, TG_OP); RETURN NULL; END $$ LANGUAGE plpgsql`,
	}
	for _, tbl := range []string{"documents", "chunks", "content_blobs"} {
		stmts = append(stmts, fmt.Sprintf(`CREATE TRIGGER audit_write AFTER INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION audit_write()`, tbl))
	}
	for _, s := range stmts {
		if _, err := f.db.ExecContext(f.ctx, s); err != nil {
			f.t.Fatal(err)
		}
	}
}

// writes returns the audited row counts by "table op" and resets them.
func (f *segFixture) writes() map[string]int {
	f.t.Helper()
	rows, err := f.db.QueryContext(f.ctx, `WITH gone AS (DELETE FROM write_audit RETURNING tbl, op) SELECT tbl || ' ' || op, count(*) FROM gone GROUP BY 1`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			f.t.Fatal(err)
		}
		out[key] = n
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// chunkIDs maps the content hash of every chunk of a document to its id.
func (f *segFixture) chunkIDs(ws, session string) map[string]uuid.UUID {
	f.t.Helper()
	d := f.doc(ws, session)
	if d == nil {
		f.t.Fatalf("%s: no document in %s", session, ws)
	}
	rows, err := f.q.ListChunksByDocumentID(f.ctx, sqlc.ListChunksByDocumentIDParams{DocumentID: d.ID, WorkspaceHash: d.WorkspaceHash})
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]uuid.UUID{}
	for _, r := range rows {
		out[r.ContentHash] = r.ID
	}
	return out
}

func (f *segFixture) harvestOK() int {
	f.t.Helper()
	harvested, errCount := f.harvest()
	if errCount != 0 {
		f.t.Fatalf("harvest errors = %d", errCount)
	}
	return harvested
}

type recordingEnqueuer struct{ ids []uuid.UUID }

func (e *recordingEnqueuer) Enqueue(id uuid.UUID) bool {
	e.ids = append(e.ids, id)
	return true
}

// TestClaudeGrowthWholeSession: an append to a session that is stored whole
// becomes searchable and touches only the chunks whose text changed.
func TestClaudeGrowthWholeSession(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	f.write("ses_live", longTurns(alpha, "old", 0, 200))
	f.harvestOK()
	before, docBefore := f.chunkIDs("alpha", "ses_live"), f.doc("alpha", "ses_live")
	f.auditWrites()

	f.write("ses_live", longTurns(alpha, "old", 0, 200), longTurns(alpha, "fresh", 0, 1)[:1])
	enq := &recordingEnqueuer{}
	if _, _, errCount := f.h.HarvestAll(f.ctx, enq); errCount != 0 {
		t.Fatalf("harvest errors = %d", errCount)
	}
	got := f.writes()
	t.Logf("append 1 message to a session of %d chunks: rows written %v, chunks enqueued %d", len(before), got, len(enq.ids))

	f.assertContent("alpha", "ses_live", []string{"old-0", "old-399", "fresh-0"}, nil)
	docAfter := f.doc("alpha", "ses_live")
	if docAfter.ID != docBefore.ID {
		t.Fatal("the document must keep its id")
	}
	after := f.chunkIDs("alpha", "ses_live")
	kept := 0
	for hash, id := range after {
		if before[hash] == id {
			kept++
		}
	}
	if kept < len(before)-3 {
		t.Fatalf("kept %d of %d chunk rows, want all but the first and the last few", kept, len(before))
	}
	if inserted := len(after) - kept; len(enq.ids) != inserted || got["chunks INSERT"] != inserted {
		t.Fatalf("enqueued %d, inserted %d, want exactly the %d new chunks", len(enq.ids), got["chunks INSERT"], inserted)
	}
	var orphans int
	if err := f.db.QueryRowContext(f.ctx, `SELECT count(*) FROM content_blobs WHERE content = $1`, docBefore.Content).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Fatal("the replaced document text must not stay behind in content_blobs")
	}

	// Nothing changed, then only records that render to nothing were added.
	f.harvestOK()
	f.write("ses_live", longTurns(alpha, "old", 0, 200), longTurns(alpha, "fresh", 0, 1)[:1], bookkeeping(3))
	f.harvestOK()
	if got := f.writes(); len(got) != 0 {
		t.Fatalf("no new text, but rows were written: %v", got)
	}
}

// TestClaudeGrowthOpenSegment: the last, still open segment of a transcript
// that crossed workspaces follows its growth without touching the other owner.
func TestClaudeGrowthOpenSegment(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]
	f.write("ses_seg", longTurns(alpha, "one", 0, 20), longTurns(beta, "two", 0, 20))
	f.harvestOK()
	alphaBefore, betaBefore := f.doc("alpha", "ses_seg"), f.chunkIDs("beta", "ses_seg")

	f.write("ses_seg", longTurns(alpha, "one", 0, 20), longTurns(beta, "two", 0, 25))
	f.harvestOK()
	f.assertContent("beta", "ses_seg", []string{"two-49"}, []string{"one-"})
	if a := f.doc("alpha", "ses_seg"); !a.UpdatedAt.Equal(alphaBefore.UpdatedAt) {
		t.Fatal("the closed segment's document must not be written")
	}
	kept := 0
	for hash, id := range f.chunkIDs("beta", "ses_seg") {
		if betaBefore[hash] == id {
			kept++
		}
	}
	if kept < len(betaBefore)-3 {
		t.Fatalf("kept %d of %d chunk rows", kept, len(betaBefore))
	}
}

// TestClaudeGrowthRepeatedChunks: a text that repeats inside one document is
// stored once, and a later repeat does not move or rewrite it.
func TestClaudeGrowthRepeatedChunks(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	same := func(n int) []map[string]any {
		var out []map[string]any
		for i := 0; i < n; i++ {
			r := segTurns(alpha, "x", 1)[0]
			r["message"] = map[string]any{"role": "user", "content": strings.Repeat(strings.Repeat("z", 99)+"\n", 100)}
			out = append(out, r)
		}
		return out
	}
	f.write("ses_rep", same(4))
	f.harvestOK()
	before := f.chunkIDs("alpha", "ses_rep")
	f.write("ses_rep", same(9))
	f.harvestOK()
	after := f.chunkIDs("alpha", "ses_rep")
	if len(after) == 0 || !strings.Contains(f.doc("alpha", "ses_rep").Content, "message_count: 9") {
		t.Fatal("the repeated records were not followed")
	}
	kept := 0
	for hash, id := range after {
		if before[hash] == id {
			kept++
		}
	}
	if kept < len(before)-3 {
		t.Fatalf("kept %d of %d chunk rows", kept, len(before))
	}
}

func (f *segFixture) appendToParent(raw string) {
	f.t.Helper()
	file, err := os.OpenFile(filepath.Join(f.leafDir, "parent.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(raw); err != nil {
		f.t.Fatal(err)
	}
}

func (f *segFixture) writeSubagent(name string, parts ...[]map[string]any) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Join(f.leafDir, "parent", "subagents"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.write("parent/subagents/"+name, parts...)
}

// TestClaudeSubagentUnaffectedByLiveParent: a subagent file that does not
// change is never written again while its parent grows, is caught in the middle
// of a write, and settles. The subagent has the shape of real ones: every
// conversational record carries a cwd, bookkeeping records do not.
func TestClaudeSubagentUnaffectedByLiveParent(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]
	f.write("parent", segTurns(alpha, "parent", 4))
	f.writeSubagent("agent-a", bookkeeping(1), longTurns(alpha, "sub", 0, 10), bookkeeping(2), longTurns(alpha, "sub", 10, 10), bookkeeping(1))
	f.harvestOK()
	const session = "parent/subagent/agent-a"
	f.assertContent("alpha", session, []string{"sub-0", "sub-19", "sub-20", "sub-39"}, nil)
	before := f.doc("alpha", session)
	f.auditWrites()

	step := func(name string, change func()) {
		change()
		f.harvestOK()
		after := f.doc("alpha", session)
		if after == nil || after.ContentHash != before.ContentHash || !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Fatalf("%s: the unchanged subagent's document was written; rows %v", name, f.writes())
		}
	}
	step("half-written parent record", func() { f.appendToParent(`{"type":"user","cw`) })
	step("parent settles in another workspace", func() {
		f.write("parent", segTurns(alpha, "parent", 4), segTurns(beta, "moved", 4))
	})
}

// TestClaudeSubagentKeptWhileParentUnreadable: a subagent that does need its
// parent keeps its stored document while the parent cannot be read, and is
// attributed again once it can.
func TestClaudeSubagentKeptWhileParentUnreadable(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	f.write("parent", segTurns(alpha, "parent", 4))
	f.writeSubagent("agent-b", segTurns(alpha, "own", 4), segTurns("", "inherited", 4))
	f.harvestOK()
	const session = "parent/subagent/agent-b"
	f.assertContent("alpha", session, []string{"own-q0", "inherited-q3"}, nil)
	before := f.doc("alpha", session)

	f.appendToParent("{malformed\n")
	f.writeSubagent("agent-b", segTurns(alpha, "own", 4), segTurns("", "inherited", 5))
	f.harvestOK()
	if after := f.doc("alpha", session); after == nil || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("the stored document must be kept while the parent is unreadable")
	}

	f.write("parent", segTurns(alpha, "parent", 5))
	f.harvestOK()
	f.assertContent("alpha", session, []string{"own-q0", "inherited-q4"}, nil)
}

// TestClaudeSubagentWithoutAnyCwdOrText: a subagent holding only bookkeeping
// records still asks its parent who owns it.
func TestClaudeSubagentWithoutAnyCwdOrText(t *testing.T) {
	f := newSegFixture(t)
	f.write("parent", segTurns(f.paths["alpha"], "a", 4), segTurns(f.paths["beta"], "b", 4))
	f.writeSubagent("agent-empty", bookkeeping(3))
	f.harvestOK()
	f.assertNoDoc("alpha", "parent/subagent/agent-empty")
	f.assertNoDoc("beta", "parent/subagent/agent-empty")
}

// TestClaudeOversizedLineIsABoundary: a line over the parser's limit does not
// fail the transcript, does not leak records across it, and the file is not
// read again until it changes.
func TestClaudeOversizedLineIsABoundary(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]
	huge := []map[string]any{{"type": "api-request-blob", "blob": strings.Repeat("h", 21*1024*1024)}}
	f.write("ses_huge", segTurns(alpha, "head", 4), huge, segTurns("", "unknown", 4), segTurns(beta, "tail", 4))
	f.harvestOK()
	f.assertContent("alpha", "ses_huge", []string{"head-q0", "head-a2"}, []string{"unknown", "tail", "head-q3"})
	f.assertContent("beta", "ses_huge", []string{"tail-a3"}, []string{"unknown", "head"})
	path := filepath.Join(f.leafDir, "ses_huge.jsonl")
	if _, ok := f.h.processed.unchanged(path, claudeFileStamp(path)); !ok {
		t.Fatal("the transcript must be remembered until it changes")
	}
}

// secondProfile adds a second Claude profile and returns its leaf directory.
func (f *segFixture) secondProfile() string {
	f.t.Helper()
	second := filepath.Join(filepath.Dir(f.baseDir), "projects-second")
	leaf := filepath.Join(second, filepath.Base(f.leafDir))
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.h = NewClaudeCodeDiscoveryHarvester(f.db, f.h.logger, func() []string { return []string{f.baseDir, second} })
	return leaf
}

// TestClaudeLongestCopyWins: two profiles hold copies of one session. The
// longer one is stored whatever the scan order, also across a restart, and
// unchanged copies cause no writes.
func TestClaudeLongestCopyWins(t *testing.T) {
	for _, tc := range []struct {
		name        string
		first, last int // turns in the copy scanned first and last
	}{{"shorter scanned last", 12, 5}, {"longer scanned last", 5, 12}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSegFixture(t)
			alpha, beta := f.paths["alpha"], f.paths["beta"]
			firstLeaf, secondLeaf := f.leafDir, f.secondProfile()
			// The longer copy has moved on to beta, so the two disagree on
			// ownership as well as on length.
			copyOf := func(n int) [][]map[string]any {
				parts := [][]map[string]any{longTurns(alpha, "copy", 0, 5)}
				if n > 5 {
					parts = append(parts, longTurns(beta, "later", 0, n-5))
				}
				return parts
			}
			f.leafDir = firstLeaf
			f.write("ses_two", copyOf(tc.first)...)
			f.writeSubagent("agent-x", longTurns(alpha, "sub", 0, tc.first))
			f.write("parent", segTurns(alpha, "p", 2))
			f.leafDir = secondLeaf
			f.write("ses_two", copyOf(tc.last)...)
			f.writeSubagent("agent-x", longTurns(alpha, "sub", 0, tc.last))
			f.write("parent", segTurns(alpha, "p", 2))

			f.harvestOK()
			check := func() {
				t.Helper()
				f.assertContent("beta", "ses_two", []string{"later-13"}, []string{"copy"})
				f.assertContent("alpha", "ses_two", []string{"copy-0"}, []string{"later"})
				f.assertContent("alpha", "parent/subagent/agent-x", []string{"sub-23"}, nil)
			}
			check()
			f.auditWrites()
			f.harvestOK()
			f.h.processed = newClaudeProcessedFiles() // a restart
			f.harvestOK()
			if got := f.writes(); len(got) != 0 {
				t.Fatalf("unchanged copies caused writes: %v", got)
			}
			check()
		})
	}
}

// TestClaudeShorterFileNeverReplacesLongerDocument: the longer copy is gone
// (a removed profile) and only a shorter one is left.
func TestClaudeShorterFileNeverReplacesLongerDocument(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	f.write("ses_short", longTurns(alpha, "s", 0, 10))
	f.harvestOK()
	f.write("ses_short", longTurns(alpha, "s", 0, 4))
	f.harvestOK()
	f.assertContent("alpha", "ses_short", []string{"s-19"}, nil)
}

// TestClaudeLosingTheLongerCopyKeepsItsDocuments: the longer copy crossed into
// beta, then disappears or cannot be listed. The shorter copy, a prefix that
// knows nothing about beta, must not delete or shorten what the longer one
// stored, raw or summarized, in the same process or after a restart.
func TestClaudeLosingTheLongerCopyKeepsItsDocuments(t *testing.T) {
	for _, loss := range []string{"removed", "unlistable"} {
		for _, restart := range []bool{false, true} {
			for _, summarized := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/restart=%v/summarized=%v", loss, restart, summarized), func(t *testing.T) {
					f := newSegFixture(t)
					alpha, beta := f.paths["alpha"], f.paths["beta"]
					shortLeaf, longLeaf := f.leafDir, f.secondProfile()
					if summarized {
						f.h.setSummarizer(&countingSummarizer{db: f.q})
					}
					f.write("ses_two", longTurns(alpha, "copy", 0, 5))
					f.write("parent", segTurns(alpha, "p", 2))
					f.writeSubagent("agent-x", longTurns(alpha, "sub", 0, 5))
					f.leafDir = longLeaf
					f.write("ses_two", longTurns(alpha, "copy", 0, 8), longTurns(beta, "later", 0, 7))
					f.write("parent", segTurns(alpha, "p", 3))
					f.writeSubagent("agent-x", longTurns(alpha, "sub", 0, 8), longTurns(beta, "sublater", 0, 7))
					f.harvestOK()
					before := map[string]string{}
					for _, session := range []string{"ses_two", "parent/subagent/agent-x"} {
						for _, ws := range []string{"alpha", "beta"} {
							before[ws+" "+session] = f.doc(ws, session).Content
						}
					}
					f.auditWrites()

					if loss == "removed" {
						if err := os.RemoveAll(longLeaf); err != nil {
							t.Fatal(err)
						}
					} else {
						if err := os.Chmod(longLeaf, 0); err != nil {
							t.Fatal(err)
						}
						t.Cleanup(func() { _ = os.Chmod(longLeaf, 0o755) })
					}
					if restart {
						f.h.processed = newClaudeProcessedFiles()
					}
					f.harvest()
					f.harvest()
					if loss == "unlistable" {
						if err := os.Chmod(longLeaf, 0o755); err != nil {
							t.Fatal(err)
						}
						f.harvestOK()
					}
					if got := f.writes(); len(got) != 0 {
						t.Fatalf("losing the longer copy caused writes: %v", got)
					}
					for key, content := range before {
						ws, session, _ := strings.Cut(key, " ")
						if d := f.doc(ws, session); d == nil || d.Content != content {
							t.Fatalf("%s: the document of the longer copy was lost or changed", key)
						}
					}

					if summarized {
						return
					}
					// Once the remaining copy is the longer one, it is followed.
					f.leafDir = shortLeaf
					f.write("ses_two", longTurns(alpha, "copy", 0, 8), longTurns(beta, "later", 0, 7), longTurns(alpha, "back", 0, 5))
					f.harvestOK()
					if d := f.doc("alpha", "ses_two"); d == nil || d.Content == before["alpha ses_two"] {
						t.Fatal("a copy that outgrew the recorded one must be followed")
					}
				})
			}
		}
	}
}

// TestClaudeInPlaceRewriteStillReconciles: a file that got shorter where it is
// was rewritten, so owners it lost lose their document. That also holds after
// the file moved to another profile.
func TestClaudeInPlaceRewriteStillReconciles(t *testing.T) {
	for _, moved := range []bool{false, true} {
		t.Run(fmt.Sprintf("moved=%v", moved), func(t *testing.T) {
			f := newSegFixture(t)
			alpha, beta := f.paths["alpha"], f.paths["beta"]
			secondLeaf := f.secondProfile()
			f.write("ses_rw", longTurns(alpha, "a", 0, 5), longTurns(beta, "b", 0, 5))
			f.harvestOK()
			if moved {
				if err := os.Rename(filepath.Join(f.leafDir, "ses_rw.jsonl"), filepath.Join(secondLeaf, "ses_rw.jsonl")); err != nil {
					t.Fatal(err)
				}
				f.leafDir = secondLeaf
				f.harvestOK()
			}
			f.assertContent("beta", "ses_rw", []string{"b-9"}, nil)
			f.write("ses_rw", longTurns(alpha, "a", 0, 5))
			f.harvestOK()
			f.assertNoDoc("beta", "ses_rw")
			f.assertContent("alpha", "ses_rw", []string{"a-9"}, nil)
		})
	}
}

// TestClaudeShorterCopyStillYieldsToNewOwner: isolation wins over keeping text.
// Only a shorter copy is left when a nested workspace is registered. The parent
// workspace gives up the nested records, even those only the lost copy held,
// and an owner that is not affected keeps its document.
func TestClaudeShorterCopyStillYieldsToNewOwner(t *testing.T) {
	for _, tc := range []struct {
		name             string
		inShort, hasBeta bool
	}{
		{"nested records in both copies", true, true},
		{"nested records only in the lost copy", false, true},
		{"lost copy stored whole", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSegFixture(t)
			alpha, inner, beta := f.paths["alpha"], f.paths["inner"], f.paths["beta"]
			f.unregister("inner")
			longLeaf := f.secondProfile()
			short := [][]map[string]any{longTurns(alpha, "outer", 0, 5)}
			if tc.inShort {
				short = append(short, longTurns(inner, "nested", 0, 5))
			}
			f.write("ses_nest", short...)
			f.leafDir = longLeaf
			long := [][]map[string]any{longTurns(alpha, "outer", 0, 5), longTurns(inner, "nested", 0, 5)}
			if tc.hasBeta {
				long = append(long, longTurns(beta, "later", 0, 5))
			}
			f.write("ses_nest", long...)
			f.harvestOK()
			f.assertContent("alpha", "ses_nest", []string{"outer-0", "nested-0"}, nil)

			if err := os.RemoveAll(longLeaf); err != nil {
				t.Fatal(err)
			}
			f.register("inner")
			f.harvestOK()
			f.assertContent("alpha", "ses_nest", []string{"outer-0"}, []string{"nested"})
			if tc.hasBeta {
				f.assertContent("beta", "ses_nest", []string{"later-9"}, nil)
			}
			if tc.inShort {
				f.assertContent("inner", "ses_nest", []string{"nested-9"}, []string{"outer"})
			}
		})
	}
}

// TestClaudeUnreadableParentStillYieldsToNewOwner: a subagent needs its parent,
// which cannot be read when a nested workspace is registered. The parent
// workspace gives up what it may no longer own, whether the subagent recorded
// the nested directory itself or only its parent did. An unaffected owner keeps
// its document.
func TestClaudeUnreadableParentStillYieldsToNewOwner(t *testing.T) {
	const session = "parent/subagent/agent-u"
	for _, lateParent := range []bool{false, true} {
		for _, own := range []bool{true, false} {
			t.Run(fmt.Sprintf("own nested records=%v/parent moves later=%v", own, lateParent), func(t *testing.T) {
				f := newSegFixture(t)
				alpha, inner, beta := f.paths["alpha"], f.paths["inner"], f.paths["beta"]
				f.unregister("inner")
				parent := [][]map[string]any{segTurns(alpha, "p", 4), segTurns(inner, "pn", 4)}
				if lateParent {
					f.write("parent", parent[0])
				} else {
					f.write("parent", parent...)
				}
				sub := [][]map[string]any{segTurns(beta, "other", 4), segTurns(alpha, "outer", 4), segTurns("", "bare", 4)}
				if own {
					sub = append([][]map[string]any{segTurns(inner, "nested", 4)}, sub...)
				}
				f.writeSubagent("agent-u", sub...)
				f.harvestOK()
				f.assertContent("alpha", session, []string{"outer-q3", "bare-q3"}, nil)
				betaBefore := f.doc("beta", session)
				if lateParent {
					f.write("parent", parent...)
					f.harvestOK()
				}

				f.appendToParent("{malformed\n")
				f.register("inner")
				f.harvestOK()
				f.assertContent("alpha", session, []string{"outer-q2"}, []string{"nested", "bare"})
				if own {
					f.assertContent("inner", session, []string{"nested-q0"}, []string{"outer", "bare"})
				}
				if after := f.doc("beta", session); after == nil || !after.UpdatedAt.Equal(betaBefore.UpdatedAt) {
					t.Fatal("the document of an unaffected owner must be kept")
				}
			})
		}
	}
}

// TestClaudeUnreadableLongestCopyIsIgnored: a longer copy that cannot be opened
// does not keep the readable one from being stored.
func TestClaudeUnreadableLongestCopyIsIgnored(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	longLeaf := f.secondProfile()
	f.write("ses_locked", longTurns(alpha, "short", 0, 2))
	f.leafDir = longLeaf
	f.write("ses_locked", longTurns(alpha, "long", 0, 5))
	if err := os.Chmod(filepath.Join(longLeaf, "ses_locked.jsonl"), 0); err != nil {
		t.Fatal(err)
	}
	f.harvest()
	f.assertContent("alpha", "ses_locked", []string{"short-3"}, nil)
}

// TestClaudeSummaryIsNotRerunOnGrowth: a summarized session keeps its summary,
// and a raw document left by a failed summary follows its transcript without
// another LLM call.
func TestClaudeSummaryIsNotRerunOnGrowth(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	f.write("ses_raw", longTurns(alpha, "raw", 0, 4))
	f.harvestOK()
	sum := &countingSummarizer{db: f.q}
	f.h.setSummarizer(sum)
	f.write("ses_sum", longTurns(alpha, "sum", 0, 4))
	f.harvestOK()
	if got := sum.calls.Load(); got != 1 {
		t.Fatalf("summarizer calls = %d, want 1", got)
	}
	f.write("ses_raw", longTurns(alpha, "raw", 0, 8))
	f.write("ses_sum", longTurns(alpha, "sum", 0, 8))
	f.harvestOK()
	if got := sum.calls.Load(); got != 1 {
		t.Fatalf("summarizer calls after growth = %d, want 1", got)
	}
	f.assertContent("alpha", "ses_raw", []string{"raw-15"}, nil)
	f.assertContent("alpha", "ses_sum", []string{"# summary"}, []string{"sum-"})
}

// TestClaudeCatchUpIsPaced: once a cycle has inserted its share of chunks,
// stored sessions wait for the next cycle, while a new session does not.
func TestClaudeCatchUpIsPaced(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]
	for _, name := range []string{"ses_1", "ses_2", "ses_3"} {
		f.write(name, longTurns(alpha, name, 0, 2))
	}
	f.harvestOK()
	for _, name := range []string{"ses_1", "ses_2", "ses_3"} {
		f.write(name, longTurns(alpha, name, 0, 40))
	}
	f.write("ses_4_new", longTurns(alpha, "brandnew", 0, 2))
	f.h.chunksPerCycle = 1

	complete := func() (n int) {
		for _, name := range []string{"ses_1", "ses_2", "ses_3"} {
			if strings.Contains(f.doc("alpha", name).Content, name+"-79") {
				n++
			}
		}
		return n
	}
	for cycle := 1; cycle <= 3; cycle++ {
		f.harvestOK()
		if got := complete(); got != cycle {
			t.Fatalf("after cycle %d: %d sessions caught up, want %d", cycle, got, cycle)
		}
		f.assertContent("alpha", "ses_4_new", []string{"brandnew-3"}, nil)
	}
}
