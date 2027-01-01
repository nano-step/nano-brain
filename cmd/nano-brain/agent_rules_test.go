package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nano-brain/nano-brain/internal/mcp"
)

func TestWithRules(t *testing.T) {
	block := rulesStart + "\n" + mcp.AgentsSnippet + "\n" + rulesEnd
	for name, tt := range map[string]struct {
		in, want string
		wantErr  bool
	}{
		"empty file":      {"", block + "\n", false},
		"append":          {"# Mine\n\n\n", "# Mine\n\n\n\n" + block + "\n", false},
		"no last newline": {"# Mine", "# Mine\n\n" + block + "\n", false},
		"start twice":     {"see " + rulesStart + "\nMINE\n" + rulesStart + "\nold\n" + rulesEnd, "", true},
		"end twice":       {rulesStart + "\nold\n" + rulesEnd + "\nMINE\n" + rulesEnd, "", true},
		"replace":         {"a\r\n" + rulesStart + "\nold\n" + rulesEnd + "\n\nb", "a\r\n" + block + "\n\nb", false},
		"up to date":      {"a\n\n" + block + "\nb\n", "a\n\n" + block + "\nb\n", false},
		"only the start":  {"a " + rulesStart, "", true},
		"only the end":    {"a " + rulesEnd, "", true},
		"wrong order":     {rulesEnd + rulesStart, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := withRules(tt.in)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("withRules(%q) = %q, %v", tt.in, got, err)
			}
		})
	}
}

func TestPromptAgentRules(t *testing.T) {
	for name, tt := range map[string]struct {
		claude, input            string
		wantAgents, wantInClaude bool
	}{
		"yes to both":              {"", "\ny\n", true, true},
		"no to both":               {"# Mine\n", "n\nNo\n", false, false},
		"unclear answer":           {"# Mine\n", "q\nno\n", false, false},
		"closed input":             {"# Mine\n", "", false, false},
		"CLAUDE.md imports AGENTS": {"# Mine\n@AGENTS.md\n", "y\ny\n", true, false},
		"import without the rules": {"@AGENTS.md\n", "n\ny\n", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			claudePath := filepath.Join(dir, "CLAUDE.md")
			if tt.claude != "" {
				if err := os.WriteFile(claudePath, []byte(tt.claude), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			promptAgentRules(bufio.NewScanner(strings.NewReader(tt.input)), dir)

			agents, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
			if got := err == nil && strings.Contains(string(agents), mcp.AgentsSnippet); got != tt.wantAgents {
				t.Errorf("rules in AGENTS.md = %v, want %v", got, tt.wantAgents)
			}
			if !tt.wantAgents && !os.IsNotExist(err) {
				t.Errorf("AGENTS.md was created: %v", err)
			}
			claude, err := os.ReadFile(claudePath)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(claude), mcp.AgentsSnippet); got != tt.wantInClaude {
				t.Errorf("rules in CLAUDE.md = %v, want %v", got, tt.wantInClaude)
			}
			if !tt.wantInClaude && string(claude) != tt.claude {
				t.Errorf("CLAUDE.md changed to %q", claude)
			}
		})
	}
}

func TestPromptAgentRules_LinkOutOfTheProjectIsRefused(t *testing.T) {
	dir, outside := t.TempDir(), filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"AGENTS.md": outside, "CLAUDE.md": outside + "-missing"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skip(err)
		}
	}
	promptAgentRules(bufio.NewScanner(strings.NewReader("y\ny\n")), dir)
	if data, _ := os.ReadFile(outside); string(data) != "keep\n" {
		t.Errorf("file outside the project changed to %q", data)
	}
	if _, err := os.Stat(outside + "-missing"); !os.IsNotExist(err) {
		t.Errorf("file created outside the project: %v", err)
	}
}

func TestPromptAgentRules_LinkedFilesGetOneBlock(t *testing.T) {
	dir := t.TempDir()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("# Mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("AGENTS.md", filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Skip(err)
	}
	promptAgentRules(bufio.NewScanner(strings.NewReader("y\ny\n")), dir)
	data, err := os.ReadFile(agentsPath)
	if err != nil || strings.Count(string(data), rulesStart) != 1 {
		t.Errorf("want one block, got %q, %v", data, err)
	}
}
