//go:build integration

package harvest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// writeRaw writes bytes verbatim as a session transcript in the alpha leaf.
func (f *segFixture) writeRaw(name string, data []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.transcriptPath(name), data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *segFixture) transcriptPath(name string) string {
	return filepath.Join(f.leafDir, name+".jsonl")
}

func (f *segFixture) appendRaw(t *testing.T, name string, data []byte) {
	t.Helper()
	file, err := os.OpenFile(f.transcriptPath(name), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// encodeTurns marshals record maps as newline-terminated JSON lines.
func encodeTurns(t *testing.T, parts ...[]map[string]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, part := range parts {
		for _, rec := range part {
			line, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			buf.Write(line)
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes()
}

func hasSegmentationMeta(t *testing.T, f *segFixture, ws, session string) bool {
	t.Helper()
	d := f.doc(ws, session)
	if d == nil {
		t.Fatalf("%s: no document in %s", session, ws)
	}
	var meta map[string]any
	if err := json.Unmarshal(d.Metadata.RawMessage, &meta); err != nil {
		t.Fatal(err)
	}
	_, has := meta["segmentation"]
	return has
}

// A malformed line at a workspace move is a boundary in both directions, and
// the cwd-less records after it stay unattributed.
func TestClaudeMalformedBoundaryAtWorkspaceMove(t *testing.T) {
	f := newSegFixture(t)
	alpha, beta := f.paths["alpha"], f.paths["beta"]

	var buf bytes.Buffer
	buf.Write(encodeTurns(t, segTurns(alpha, "mvA", 4)))
	buf.WriteString("{\"type\":\"user\", this is not valid json\n")
	buf.Write(encodeTurns(t, segTurns("", "nocwd", 2)))
	buf.Write(encodeTurns(t, segTurns(beta, "mvB", 4)))
	f.writeRaw("ses_malformed_move", buf.Bytes())

	// One document per owner: alpha and beta.
	if harvested, errCount := f.harvest(); harvested != 2 || errCount != 0 {
		t.Fatalf("harvest = %d harvested, %d errors; want 2/0", harvested, errCount)
	}

	// Alpha sees its own records before the malformed line, nothing after it.
	// The K=2 boundary drop removes alpha's last 2 conversational records
	// before the malformed line (the turn-3 user/assistant pair), matching the
	// unit test's kept-lines assertion.
	f.assertContent("alpha", "ses_malformed_move", []string{"mvA-q0", "mvA-a2"}, []string{"mvA-q3", "mvA-a3", "nocwd", "mvB"})
	// Beta sees its own records, nothing from before the malformed line; the
	// boundary drop removes beta's first 2 conversational records after the
	// cwd-less run (the turn-0 pair).
	f.assertContent("beta", "ses_malformed_move", []string{"mvB-q1", "mvB-a3"}, []string{"mvB-q0", "mvB-a0", "nocwd", "mvA"})
}

// A malformed unterminated trailing line is not a boundary: the transcript is
// stored whole. Once the line is completed, the re-parse finds no placeholder.
func TestClaudeMalformedTrailingTailStaysWhole(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]

	tail := `{"type":"user","cwd":"` + alpha + `","timestamp":"2026-01-01T10:05:00Z","message":{"role":"user","content":"tail-q0"}}`
	half := len(tail) / 2

	var buf bytes.Buffer
	buf.Write(encodeTurns(t, segTurns(alpha, "whole", 3)))
	buf.WriteString(tail[:half]) // no terminating newline: still being written
	f.writeRaw("ses_malformed_tail", buf.Bytes())

	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("harvest = %d harvested, %d errors; want 1/0", harvested, errCount)
	}
	f.assertContent("alpha", "ses_malformed_tail", []string{"whole-q0", "whole-a2"}, []string{"tail-q0"})
	if hasSegmentationMeta(t, f, "alpha", "ses_malformed_tail") {
		t.Fatal("single-owner transcript with an unterminated tail must be stored whole")
	}

	// Complete the line; the size stamp changes, so the next cycle re-parses
	// the file and finds no placeholder. A whole transcript is presence-based
	// by design (the first stored copy wins), so nothing is rewritten: the
	// observable proof of the re-parse is that no segmentation appears.
	f.appendRaw(t, "ses_malformed_tail", []byte(tail[half:]+"\n"))
	if harvested, errCount := f.harvest(); harvested != 0 || errCount != 0 {
		t.Fatalf("second harvest = %d harvested, %d errors; want 0/0 (whole transcripts are write-once)", harvested, errCount)
	}
	f.assertContent("alpha", "ses_malformed_tail", []string{"whole-q0"}, nil)
	if hasSegmentationMeta(t, f, "alpha", "ses_malformed_tail") {
		t.Fatal("completed single-owner transcript must have no segmentation provenance")
	}
}

// A cwd-less transcript stored whole stays unchanged when a malformed line is
// appended: without any real cwd the harvester fails closed and writes nothing.
func TestClaudeMalformedAppendToCwdLessLeavesDocUnchanged(t *testing.T) {
	f := newSegFixture(t)

	f.writeRaw("ses_malformed_nocwd", encodeTurns(t, segTurns("", "nocwd", 2)))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("harvest = %d harvested, %d errors; want 1/0", harvested, errCount)
	}
	f.assertContent("alpha", "ses_malformed_nocwd", []string{"nocwd-q0", "nocwd-a1"}, nil)
	before := f.doc("alpha", "ses_malformed_nocwd").Content

	f.appendRaw(t, "ses_malformed_nocwd", []byte("{\"type\":\"user\", broken json line\n"))
	if harvested, errCount := f.harvest(); harvested != 0 || errCount != 0 {
		t.Fatalf("second harvest = %d harvested, %d errors; want 0/0 (fail closed)", harvested, errCount)
	}
	after := f.doc("alpha", "ses_malformed_nocwd")
	if after == nil {
		t.Fatal("the stored whole document must be left in place")
	}
	if after.Content != before {
		t.Fatal("the stored document must be unchanged after the malformed append")
	}
	if hasSegmentationMeta(t, f, "alpha", "ses_malformed_nocwd") {
		t.Fatal("the unchanged document must carry no segmentation provenance")
	}
}

// A transcript rewritten in place to only malformed lines leaves ownership
// undecided: the previously stored signed whole document must survive.
func TestClaudeMalformedOnlyRewriteKeepsSignedWholeDoc(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]

	f.writeRaw("ses_rewrite_malformed", encodeTurns(t, segTurns(alpha, "healthy", 3)))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("harvest = %d harvested, %d errors; want 1/0", harvested, errCount)
	}
	before := f.doc("alpha", "ses_rewrite_malformed")
	if before == nil {
		t.Fatal("missing the healthy document")
	}

	// Rewrite the file in place: every non-blank line is malformed now.
	if err := os.WriteFile(f.transcriptPath("ses_rewrite_malformed"), []byte("{broken json\nalso not json at all\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("second harvest errors: %d", errCount)
	}
	after := f.doc("alpha", "ses_rewrite_malformed")
	if after == nil {
		t.Fatal("the signed whole document must survive an all-malformed rewrite")
	}
	if after.ID != before.ID || after.Content != before.Content {
		t.Fatal("the stored document must be unchanged (same id, same content)")
	}
}

// A transcript rewritten to cwd-less valid records plus a malformed line is
// undecided too: the bad line may have held the only cwd.
func TestClaudeMalformedCwdLessRewriteKeepsSignedWholeDoc(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]

	f.writeRaw("ses_rewrite_cwdless", encodeTurns(t, segTurns(alpha, "healthy", 3)))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("harvest = %d harvested, %d errors; want 1/0", harvested, errCount)
	}
	before := f.doc("alpha", "ses_rewrite_cwdless")
	if before == nil {
		t.Fatal("missing the healthy document")
	}

	var buf bytes.Buffer
	buf.Write(encodeTurns(t, segTurns("", "cwdless", 2)))
	buf.WriteString("{malformed line\n")
	if err := os.WriteFile(f.transcriptPath("ses_rewrite_cwdless"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("second harvest errors: %d", errCount)
	}
	after := f.doc("alpha", "ses_rewrite_cwdless")
	if after == nil {
		t.Fatal("the signed whole document must survive a cwd-less rewrite with a placeholder")
	}
	if after.ID != before.ID || after.Content != before.Content {
		t.Fatal("the stored document must be unchanged (same id, same content)")
	}
}

// A subagent child's cwd-less records after a malformed line must not inherit
// the parent's cwd.
func TestClaudeSubagentMalformedChildStopsInheriting(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]

	f.write("parent", segTurns(alpha, "parent", 4))
	if err := os.MkdirAll(filepath.Join(f.leafDir, "parent", "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.Write(encodeTurns(t, segTurns(alpha, "pre", 2)))
	buf.WriteString("{malformed child line\n")
	buf.Write(encodeTurns(t, segTurns("", "post", 3)))
	f.writeRaw("parent/subagents/agent-blocked", buf.Bytes())

	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("harvest errors: %d", errCount)
	}
	// More than K=2 cwd-less records follow the malformed line, so at least
	// one of them would survive the boundary window if they inherited the
	// parent's cwd.
	f.assertContent("alpha", "parent/subagent/agent-blocked", []string{"pre-q0"}, []string{"post-q0", "post-q1", "post-q2", "post-a0", "post-a1", "post-a2"})
	f.assertNoDoc("beta", "parent/subagent/agent-blocked")
}

// A subagent child rewritten to a malformed first line plus cwd-less records
// must not lose its stored signed summary, even though nothing of the rewrite
// can be attributed.
func TestClaudeSubagentMalformedRewriteKeepsSignedChildDoc(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]

	f.write("parent", segTurns(alpha, "parent", 4))
	if err := os.MkdirAll(filepath.Join(f.leafDir, "parent", "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("parent/subagents/agent-kept", segTurns("", "childturn", 3))
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("harvest errors: %d", errCount)
	}
	before := f.doc("alpha", "parent/subagent/agent-kept")
	if before == nil {
		t.Fatal("missing the signed child summary")
	}

	var buf bytes.Buffer
	buf.WriteString("{malformed first line\n")
	buf.Write(encodeTurns(t, segTurns("", "rewr", 3)))
	if err := os.WriteFile(f.transcriptPath("parent/subagents/agent-kept"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("second harvest errors: %d", errCount)
	}
	after := f.doc("alpha", "parent/subagent/agent-kept")
	if after == nil {
		t.Fatal("a malformed line must never delete the stored child summary")
	}
	if after.ID != before.ID || after.Content != before.Content {
		t.Fatal("the stored child summary must be unchanged (same id, same content)")
	}
}

// A short session rewritten so a malformed line drops every conversational
// record into the K=2 boundary window produces no plan, but the stored signed
// whole document must survive.
func TestClaudeMalformedSwallowedSessionKeepsSignedWholeDoc(t *testing.T) {
	f := newSegFixture(t)
	alpha := f.paths["alpha"]

	f.writeRaw("ses_swallowed", encodeTurns(t, segTurns(alpha, "tiny", 1)))
	if harvested, errCount := f.harvest(); harvested != 1 || errCount != 0 {
		t.Fatalf("harvest = %d harvested, %d errors; want 1/0", harvested, errCount)
	}
	before := f.doc("alpha", "ses_swallowed")
	if before == nil {
		t.Fatal("missing the signed whole document")
	}

	userLine, err := json.Marshal(map[string]any{"type": "user", "cwd": alpha, "timestamp": "2026-01-01T10:00:00Z", "message": map[string]any{"role": "user", "content": "tiny-q0"}})
	if err != nil {
		t.Fatal(err)
	}
	assistantLine, err := json.Marshal(map[string]any{"type": "assistant", "cwd": alpha, "timestamp": "2026-01-01T10:00:01Z", "message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "tiny-a0"}}}})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.Write(userLine)
	buf.WriteByte('\n')
	buf.WriteString("{malformed middle line\n")
	buf.Write(assistantLine)
	buf.WriteByte('\n')
	if err := os.WriteFile(f.transcriptPath("ses_swallowed"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errCount := f.harvest(); errCount != 0 {
		t.Fatalf("second harvest errors: %d", errCount)
	}
	after := f.doc("alpha", "ses_swallowed")
	if after == nil {
		t.Fatal("a malformed line must never delete the stored whole document")
	}
	if after.ID != before.ID || after.Content != before.Content {
		t.Fatal("the stored document must be unchanged (same id, same content)")
	}
}
