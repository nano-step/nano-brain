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
	for i, want := range []string{a, b, "unattributed", b, "unattributed"} {
		if got[i].Cwd != want {
			t.Errorf("record %d: got %q want %q", i, got[i].Cwd, want)
		}
	}
	got = h.inheritClaudeParentCwds([]claudeCodeMessage{{}}, parent[:1])
	if got[0].Cwd != a {
		t.Fatalf("single owner: got %q", got[0].Cwd)
	}
}
