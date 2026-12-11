package summarize

import (
	"crypto/sha256"
	"encoding/hex"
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

// ExportLeftover is an export file that could not be removed, and why.
type ExportLeftover struct {
	Path   string
	Reason string
}

// RemoveSummaryExports deletes the exported copies of one stored document. A
// file is removed only when it sits in this workspace's own export folder,
// carries this source and title in its name, and its SHA-256 equals
// contentSHA256 (the stored content). Folders written by earlier versions (the
// name slug alone) are never read, written or deleted: they may be shared by
// same-named workspaces, so no file in them is provably this workspace's. A
// file the user edited, or another workspace's export, is left alone, and a
// file that is already gone is not an error.
//
// With remove false nothing is deleted and every matching file is reported as
// left over. Everything that cannot be removed (unreadable folder or file,
// permission denied, removal error) is returned with the full path and the
// reason instead of failing the caller.
func RemoveSummaryExports(outputDir, workspaceName, workspaceHash, source, title, contentSHA256 string, remove bool) (removed int, leftovers []ExportLeftover) {
	folder := filepath.Join(outputDir, WorkspaceFolderName(workspaceName, workspaceHash))
	needle := "--" + Slugify(source) + "-" + Slugify(title)
	entries, err := os.ReadDir(folder)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, []ExportLeftover{{Path: folder, Reason: "read export folder: " + err.Error()}}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || !strings.Contains(e.Name(), needle) {
			continue
		}
		path := filepath.Join(folder, e.Name())
		existing, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				leftovers = append(leftovers, ExportLeftover{Path: path, Reason: "read export: " + err.Error()})
			}
			continue
		}
		if sum := sha256.Sum256(existing); hex.EncodeToString(sum[:]) != contentSHA256 {
			continue
		}
		if !remove {
			leftovers = append(leftovers, ExportLeftover{Path: path, Reason: "disk export is disabled"})
			continue
		}
		if err := os.Remove(path); err != nil {
			if !os.IsNotExist(err) {
				leftovers = append(leftovers, ExportLeftover{Path: path, Reason: "remove export: " + err.Error()})
			}
			continue
		}
		removed++
	}
	return removed, leftovers
}
