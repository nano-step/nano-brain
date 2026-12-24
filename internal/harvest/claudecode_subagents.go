package harvest

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const claudeSubagentScanLimit = 1000

// discoverClaudeSubagents inspects only the fixed-depth Claude layout.
func discoverClaudeSubagents(leaf, parent string) ([]string, bool, error) {
	parentDir := filepath.Join(leaf, parent)
	for _, dir := range []string{parentDir, filepath.Join(parentDir, "subagents")} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if !info.IsDir() {
			return nil, false, nil
		}
	}
	dir := filepath.Join(parentDir, "subagents")
	f, err := os.Open(dir)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	entries, err := f.ReadDir(claudeSubagentScanLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	truncated := len(entries) > claudeSubagentScanLimit
	if truncated {
		entries = entries[:claudeSubagentScanLimit]
	}
	var paths []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), "agent-") && strings.HasSuffix(e.Name(), ".jsonl") {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(paths)
	return paths, truncated, nil
}

// needsClaudeParent reports whether a subagent's own records leave open who
// owns its text. Bookkeeping records never carry a cwd and are never rendered,
// so they stay in the segment around them, as in a main transcript.
func needsClaudeParent(child []claudeCodeMessage) bool {
	hasCwd := false
	for i := range child {
		if child[i].malformed {
			continue
		}
		if child[i].Cwd != "" {
			hasCwd = true
		} else if isConversational(&child[i]) {
			return true
		}
	}
	return !hasCwd
}

// inheritClaudeParentCwds inherits only an unambiguous single parent owner.
func (h *ClaudeCodeHarvester) inheritClaudeParentCwds(child, parent []claudeCodeMessage) []claudeCodeMessage {
	attr := h.cwdOwners()
	first := ""
	for _, m := range parent {
		if m.Cwd != "" {
			first = m.Cwd
			break
		}
	}
	current, unique, uniqueCwd := first, "", ""
	for _, m := range parent {
		if m.Cwd != "" {
			current = m.Cwd
		}
		owner := attr.ownerOf(current)
		if owner == "" {
			unique = "?"
		} else if unique == "" {
			unique, uniqueCwd = owner, current
		} else if unique != owner {
			unique = "?"
		}
	}
	if len(parent) == 0 {
		unique = "?"
	}
	blocked := false
	for i := range child {
		if child[i].malformed {
			// A child placeholder is a boundary: cwd-less records after it
			// must not inherit the parent's cwd.
			blocked = true
			continue
		}
		if child[i].Cwd != "" {
			if child[i].Cwd != claudeUnattributedCwd {
				blocked = false
			}
			continue
		}
		cwd := claudeUnattributedCwd
		if !blocked && unique != "" && unique != "?" {
			cwd = uniqueCwd
		}
		if cwd == "" {
			cwd = claudeUnattributedCwd
		}
		child[i].Cwd = cwd
	}
	return child
}
