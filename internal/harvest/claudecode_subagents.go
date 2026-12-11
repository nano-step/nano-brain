package harvest

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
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
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".jsonl") {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(paths)
	return paths, truncated, nil
}

// inheritClaudeParentCwds gives each cwd-less child record only a parent cwd
// that is provably associated with its time, or an unattributable sentinel.
func (h *ClaudeCodeHarvester) inheritClaudeParentCwds(child, parent []claudeCodeMessage) []claudeCodeMessage {
	attr := h.attributor
	if attr == nil {
		attr = newCwdAttributor([]claudeWorkspaceRef{{hash: h.workspace, path: h.workspacePath}})
	}
	first := ""
	for _, m := range parent {
		if m.Cwd != "" {
			first = m.Cwd
			break
		}
	}
	if first == "" && !h.failClosedWithoutCwd {
		first = h.workspacePath
	}
	parentForSegments := append([]claudeCodeMessage(nil), parent...)
	if first == "" {
		first = "unattributed"
	}
	for i := range parentForSegments {
		if parentForSegments[i].Cwd == "" {
			parentForSegments[i].Cwd = first
		} else {
			first = parentForSegments[i].Cwd
		}
	}
	var dropped []bool
	if len(parentForSegments) > 0 {
		dropped = boundaryDropped(parentForSegments, segmentClaudeTranscript(parentForSegments, attr))
		first = parentForSegments[0].Cwd
	}
	current, unique, uniqueCwd := first, "", ""
	type point struct {
		at    time.Time
		cwd   string
		owner string
	}
	var points []point
	validTimes := true
	for index, m := range parent {
		previous := current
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
		if m.Timestamp == "" {
			if m.Cwd != "" && previous != "" && attr.ownerOf(previous) != owner {
				validTimes = false
			}
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, m.Timestamp)
		if err != nil || (len(points) > 0 && (t.Before(points[len(points)-1].at) || (t.Equal(points[len(points)-1].at) && points[len(points)-1].owner != owner))) {
			validTimes = false
			continue
		}
		pointCwd := current
		if dropped[index] || (len(points) > 0 && t.Equal(points[len(points)-1].at) && points[len(points)-1].cwd == "unattributed") {
			pointCwd = "unattributed"
		}
		points = append(points, point{t, pointCwd, owner})
	}
	if len(parent) == 0 {
		unique = "?"
	}
	for i := range child {
		if child[i].Cwd != "" {
			continue
		}
		cwd := "unattributed"
		if unique != "" && unique != "?" {
			cwd = uniqueCwd
		} else if validTimes {
			if t, err := time.Parse(time.RFC3339Nano, child[i].Timestamp); err == nil {
				j := sort.Search(len(points), func(j int) bool { return points[j].at.After(t) })
				if j > 0 {
					cwd = points[j-1].cwd
				}
			}
		}
		if cwd == "" {
			cwd = "unattributed"
		}
		child[i].Cwd = cwd
	}
	return child
}
