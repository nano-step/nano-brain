package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nano-brain/nano-brain/internal/mcp"
)

const (
	rulesStart = "<!-- nano-brain:start -->"
	rulesEnd   = "<!-- nano-brain:end -->"
)

// promptAgentRules offers to write the nano-brain rules into the files that
// agents read at the start of every session. Without them most clients connect
// but rarely call a tool.
func promptAgentRules(scanner *bufio.Scanner, projectRoot string) {
	fmt.Println()
	fmt.Println("── Agent rules ──")
	// A root refuses links that leave the project, which a cloned repo could contain.
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		fmt.Printf("  Skipped: %v\n", err)
		return
	}
	defer root.Close()
	promptAndWriteRules(scanner, root, "AGENTS.md", "Codex, Pi, omp, OpenCode")
	if importsAgentsRules(root) {
		fmt.Println("  CLAUDE.md imports AGENTS.md, so it has the rules already.")
		return
	}
	promptAndWriteRules(scanner, root, "CLAUDE.md", "Claude Code")
}

func promptAndWriteRules(scanner *bufio.Scanner, root *os.Root, name, clients string) {
	data, err := root.ReadFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Printf("  Error reading %s: %v\n", name, err)
		return
	}
	updated, err := withRules(string(data))
	if err != nil {
		fmt.Printf("  Skipped %s: %v\n", name, err)
		return
	}
	if updated == string(data) {
		fmt.Printf("  %s has the nano-brain rules already.\n", name)
		return
	}
	answer, ok := promptConsequential(scanner, fmt.Sprintf("Write the nano-brain rules to %s (%s)?", name, clients), "Y")
	if !ok || !isAffirmative(answer) {
		return
	}
	if err := root.WriteFile(name, []byte(updated), 0o644); err != nil {
		fmt.Printf("  Error writing %s: %v\n", name, err)
		return
	}
	fmt.Printf("  Rules written: %s\n", filepath.Join(root.Name(), name))
}

// withRules returns content with the current rules between the markers. It
// changes nothing outside them.
func withRules(content string) (string, error) {
	block := rulesStart + "\n" + mcp.AgentsSnippet + "\n" + rulesEnd
	start, end, err := rulesSpan(content)
	switch {
	case err != nil:
		return "", err
	case start < 0:
		if content != "" {
			content = strings.TrimSuffix(content, "\n") + "\n\n"
		}
		return content + block + "\n", nil
	}
	return content[:start] + block + content[end:], nil
}

// withoutRules returns content without the marked block and the blank line
// that separated it.
func withoutRules(content string) (string, error) {
	start, end, err := rulesSpan(content)
	if err != nil || start < 0 {
		return content, err
	}
	before, after := content[:start], strings.TrimPrefix(content[end:], "\n")
	if before == "" || strings.HasSuffix(before, "\n\n") {
		if after == "" {
			before = strings.TrimSuffix(before, "\n")
		} else {
			after = strings.TrimPrefix(after, "\n")
		}
	}
	return before + after, nil
}

// rulesSpan returns where the marked block starts and ends, or -1, -1 when
// content has no markers.
func rulesSpan(content string) (int, int, error) {
	start, end := strings.Index(content, rulesStart), strings.Index(content, rulesEnd)
	switch {
	case start < 0 && end < 0:
		return -1, -1, nil
	case end < start || start < 0 || strings.Count(content, rulesStart) != 1 || strings.Count(content, rulesEnd) != 1:
		return -1, -1, fmt.Errorf("it needs one %s and then one %s; fix or remove them and try again", rulesStart, rulesEnd)
	}
	return start, end + len(rulesEnd), nil
}

// importsAgentsRules reports whether CLAUDE.md pulls in an AGENTS.md that has
// the rules, so they would load twice.
func importsAgentsRules(root *os.Root) bool {
	claude, err := root.ReadFile("CLAUDE.md")
	if err != nil {
		return false
	}
	agents, err := root.ReadFile("AGENTS.md")
	if err != nil || !strings.Contains(string(agents), rulesStart) {
		return false
	}
	for _, line := range strings.Split(string(claude), "\n") {
		if line = strings.TrimSpace(line); line == "@AGENTS.md" || line == "@./AGENTS.md" {
			return true
		}
	}
	return false
}
