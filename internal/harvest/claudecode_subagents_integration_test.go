//go:build integration

package harvest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeSubagentReconciliation(t *testing.T) {
	f := newSegFixture(t)
	f.write("parent", segTurns(f.paths["alpha"], "parent", 4))
	if _, errors := f.harvest(); errors != 0 {
		t.Fatalf("parent errors: %d", errors)
	}
	parent := f.doc("alpha", "parent")
	dir := filepath.Join(f.leafDir, "parent", "subagents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("parent/subagents/agent-stays", segTurns("", "stays", 4))
	f.write("parent/subagents/agent-cross", segTurns(f.paths["alpha"], "alpha-only", 4), segTurns(f.paths["beta"], "beta-only", 4))
	if _, errors := f.harvest(); errors != 0 {
		t.Fatalf("subagent errors: %d", errors)
	}
	stays := f.doc("alpha", "parent/subagent/agent-stays")
	if stays == nil {
		t.Fatal("missing child document")
	}
	var meta map[string]any
	if err := json.Unmarshal(stays.Metadata.RawMessage, &meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stays.Content, "stays-q0") || meta["parent_session_id"] != "parent" || meta["agent_id"] != "agent-stays" {
		t.Fatalf("missing provenance: %+v", stays)
	}
	if !strings.Contains(strings.Join(stays.Tags, ","), "parent-session:parent") || !strings.Contains(strings.Join(stays.Tags, ","), "agent:agent-stays") {
		t.Fatalf("missing tags: %v", stays.Tags)
	}
	f.assertContent("alpha", "parent/subagent/agent-cross", []string{"alpha-only-q0"}, []string{"beta-only", "alpha-only-q3"})
	f.assertContent("beta", "parent/subagent/agent-cross", []string{"beta-only-q3"}, []string{"alpha-only", "beta-only-q0"})
	if current := f.doc("alpha", "parent"); current.ID != parent.ID || current.ContentHash != parent.ContentHash {
		t.Fatal("parent changed")
	}
	if _, errors := f.harvest(); errors != 0 {
		t.Fatalf("repeat errors: %d", errors)
	}
	if current := f.doc("alpha", "parent/subagent/agent-stays"); current.ID != stays.ID {
		t.Fatal("subagent identity changed")
	}
}

func TestClaudeSubagentAmbiguousParentDropsAndReconciles(t *testing.T) {
	f := newSegFixture(t)
	f.write("parent", segTurns(f.paths["alpha"], "parent", 4))
	if err := os.MkdirAll(filepath.Join(f.leafDir, "parent", "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("parent/subagents/agent-unknown", segTurns("", "private", 4))
	if _, errors := f.harvest(); errors != 0 {
		t.Fatalf("first harvest errors: %d", errors)
	}
	if f.doc("alpha", "parent/subagent/agent-unknown") == nil {
		t.Fatal("unambiguous parent did not attribute child")
	}
	f.write("parent", segTurns(f.paths["alpha"], "parent-a", 4), segTurns(f.paths["beta"], "parent-b", 4))
	if _, errors := f.harvest(); errors != 0 {
		t.Fatalf("second harvest errors: %d", errors)
	}
	f.assertNoDoc("alpha", "parent/subagent/agent-unknown")
	f.assertNoDoc("beta", "parent/subagent/agent-unknown")
}

func TestClaudeSubagentParentParseFailure(t *testing.T) {
	f := newSegFixture(t)
	parent := filepath.Join(f.leafDir, "parent.jsonl")
	if err := os.WriteFile(parent, []byte(strings.Repeat("x", 11*1024*1024)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.leafDir, "parent", "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("parent/subagents/agent-explicit", segTurns(f.paths["alpha"], "explicit", 4))
	f.write("parent/subagents/agent-unknown", segTurns("", "unknown", 4))
	_, errors := f.harvest()
	if errors != 1 {
		t.Fatalf("expected the parent parse error, got %d", errors)
	}
	f.assertContent("alpha", "parent/subagent/agent-explicit", []string{"explicit-q0"}, nil)
	f.assertNoDoc("alpha", "parent/subagent/agent-unknown")
}
