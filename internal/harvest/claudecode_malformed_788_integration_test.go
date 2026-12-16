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
