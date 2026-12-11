package harvest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeSubagentDiscoveryBound(t *testing.T) {
	leaf := t.TempDir()
	dir := filepath.Join(leaf, "parent", "subagents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < claudeSubagentScanLimit+1; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("agent-%04d.jsonl", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files, truncated, err := discoverClaudeSubagents(leaf, "parent")
	if err != nil || !truncated || len(files) != claudeSubagentScanLimit {
		t.Fatalf("files=%d truncated=%v err=%v", len(files), truncated, err)
	}
}

func BenchmarkClaudeSubagentParse(b *testing.B) {
	line := `{"type":"user","cwd":"/work/alpha","message":{"role":"user","content":"` + strings.Repeat("example ", 128) + `"}}` + "\n"
	data := strings.Repeat(line, 10000)
	path := filepath.Join(b.TempDir(), "agent-sample.jsonl")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := parseJSONLFile(path); err != nil {
			b.Fatal(err)
		}
	}
}

func TestClaudeSubagentInheritedCwd(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h := &ClaudeCodeHarvester{workspace: "a", workspacePath: a, attributor: newCwdAttributor([]claudeWorkspaceRef{{"a", a}, {"b", b}})}
	parent := []claudeCodeMessage{}
	for _, hour := range []int{10, 11} {
		cwd := a
		if hour == 11 {
			cwd = b
		}
		for minute := 0; minute < 4; minute++ {
			parent = append(parent, claudeCodeMessage{Type: "user", Cwd: cwd, Timestamp: fmt.Sprintf("2026-01-01T%02d:%02d:00Z", hour, minute)})
		}
	}
	child := []claudeCodeMessage{{Timestamp: "2026-01-01T10:00:30Z"}, {Timestamp: "2026-01-01T11:03:30Z"}, {}, {Cwd: b}, {Timestamp: "2026-01-01T10:03:30Z"}}
	got := h.inheritClaudeParentCwds(child, parent)
	for i, want := range []string{"unattributed", "unattributed", "unattributed", b, "unattributed"} {
		if got[i].Cwd != want {
			t.Errorf("record %d: got %q want %q", i, got[i].Cwd, want)
		}
	}
	got = h.inheritClaudeParentCwds([]claudeCodeMessage{{}}, parent[:1])
	if got[0].Cwd != a {
		t.Fatalf("single owner: got %q", got[0].Cwd)
	}
	got = h.inheritClaudeParentCwds([]claudeCodeMessage{{}}, []claudeCodeMessage{{Type: "user"}})
	if got[0].Cwd != "unattributed" {
		t.Fatalf("cwd-less parent: got %q", got[0].Cwd)
	}
}

func TestClaudeSubagentParentTimestampEdgeCases(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h := &ClaudeCodeHarvester{workspace: "a", workspacePath: a, attributor: newCwdAttributor([]claudeWorkspaceRef{{"a", a}, {"b", b}})}
	parent := []claudeCodeMessage{}
	for i, cwd := range []string{a, a, a, a, b, b, b, b} {
		minute := i
		if i == 3 {
			minute = 2
		}
		parent = append(parent, claudeCodeMessage{Type: "user", Cwd: cwd, Timestamp: fmt.Sprintf("2026-01-01T10:%02d:00Z", minute)})
	}
	child := []claudeCodeMessage{{Timestamp: "2026-01-01T10:02:00Z"}, {Timestamp: "2026-01-01T10:07:00Z"}}
	got := h.inheritClaudeParentCwds(child, parent)
	if got[0].Cwd != "unattributed" || got[1].Cwd != "unattributed" {
		t.Fatalf("shared boundary timestamp: %q, %q", got[0].Cwd, got[1].Cwd)
	}
	parent = parent[:2]
	parent[0].Timestamp, parent[1].Timestamp = parent[1].Timestamp, parent[0].Timestamp
	got = h.inheritClaudeParentCwds([]claudeCodeMessage{{}}, parent)
	if got[0].Cwd != a {
		t.Fatalf("single owner with out-of-order timestamps: %q", got[0].Cwd)
	}
}

func TestClaudeSubagentDiscoveryIgnoresOtherJSONL(t *testing.T) {
	leaf := t.TempDir()
	dir := filepath.Join(leaf, "parent", "subagents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent-one.jsonl", "other.jsonl"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths, _, err := discoverClaudeSubagents(leaf, "parent")
	if err != nil || len(paths) != 1 || filepath.Base(paths[0]) != "agent-one.jsonl" {
		t.Fatalf("paths=%v err=%v", paths, err)
	}
}

func TestClaudeParentStrictParseRejectsIncompleteAndMalformed(t *testing.T) {
	for _, body := range []string{`{"type":"user"}` + "\n{broken\n", `{"type":"user"}` + "\n{\"type\":", `{"type":"user"}`} {
		path := filepath.Join(t.TempDir(), "parent.jsonl")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := parseClaudeParentStrict(path); err == nil {
			t.Fatalf("accepted incomplete or malformed JSONL %q", body)
		}
	}
}
