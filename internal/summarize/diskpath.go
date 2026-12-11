package summarize

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const workspaceFallbackPrefix = "ws-"

// expandTilde resolves a leading "~/" in p to the user's home directory.
// Returns p unchanged when it does not start with "~/".
//
// Required because YAML config commonly uses "~/.nano-brain/summaries"
// and Go's os.Open does not expand tilde itself (issue #258).
func ExpandTilde(p string) (string, error) {
	if !strings.HasPrefix(p, "~/") && p != "~" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("expand tilde: %w", err)
	}
	if p == "~" {
		return home, nil
	}
	return filepath.Join(home, p[2:]), nil
}

// hashPrefix returns the first n characters of hash (all of it when shorter).
func hashPrefix(hash string, n int) string {
	if len(hash) < n {
		return hash
	}
	return hash[:n]
}

// WorkspaceFolderName returns the directory name used for the workspace in
// the disk layout: the slugified human-readable name plus the first 12 hash
// characters, so two workspaces with the same name never share a folder.
// Falls back to "ws-<hash[:12]>" when the name is empty.
//
// The slug guarantees filesystem safety (handles names with spaces, slashes,
// or other special characters).
func WorkspaceFolderName(name, hash string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return workspaceFallbackPrefix + hashPrefix(hash, 12)
	}
	return Slugify(name) + "-" + hashPrefix(hash, 12)
}

// legacyWorkspaceFolderName is the folder name earlier versions used: the name
// slug alone. Its files are never written to, moved or deleted by the current
// layout; they stay readable where they are.
func legacyWorkspaceFolderName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	return Slugify(name)
}

// buildDiskPath returns the full filesystem path where a summary should
// be persisted. The path layout is:
//
//	<outputDir>/<workspaceFolder>/<YYYY-MM-DD>--<source>-<slug-title>--<hash12>.md
//
// Both the folder and the file name carry the workspace hash prefix, so
// several workspaces with the same name, or one session owned by several
// workspaces, never write to the same path.
//
// Date-first layout so directory listings sort chronologically.
// outputDir MUST already be tilde-expanded (caller responsibility).
// All path components are sanitized to be filesystem-safe.
func BuildDiskPath(outputDir, workspaceName, workspaceHash, source, title string, date time.Time) string {
	ws := WorkspaceFolderName(workspaceName, workspaceHash)
	titleSlug := Slugify(title)
	dateStr := date.UTC().Format("2006-01-02")
	srcSlug := Slugify(source)
	filename := fmt.Sprintf("%s--%s-%s--%s.md", dateStr, srcSlug, titleSlug, hashPrefix(workspaceHash, 12))
	return filepath.Join(outputDir, ws, filename)
}

// RemoveSummaryExports deletes the exported copies of one stored summary. A
// file is removed only when it sits in this workspace's own export folder (or
// the legacy name-only folder of earlier versions), carries this source and
// title in its name, and its bytes equal the stored summary exactly. Anything
// else, including another workspace's export or a file the user edited, is
// left alone. It returns the number of files removed.
func RemoveSummaryExports(outputDir, workspaceName, workspaceHash, source, title string, content []byte) (int, error) {
	folders := []string{WorkspaceFolderName(workspaceName, workspaceHash)}
	if legacy := legacyWorkspaceFolderName(workspaceName); legacy != "" {
		folders = append(folders, legacy)
	}
	needle := "--" + Slugify(source) + "-" + Slugify(title)
	removed := 0
	for _, folder := range folders {
		entries, err := os.ReadDir(filepath.Join(outputDir, folder))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, fmt.Errorf("read export folder: %w", err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || !strings.Contains(e.Name(), needle) {
				continue
			}
			path := filepath.Join(outputDir, folder, e.Name())
			existing, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(existing, content) {
				continue
			}
			if err := os.Remove(path); err != nil {
				return removed, fmt.Errorf("remove export: %w", err)
			}
			removed++
		}
	}
	return removed, nil
}
