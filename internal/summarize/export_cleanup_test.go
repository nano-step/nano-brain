package summarize

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

type unknownTypeEntry struct{ info os.FileInfo }

func (e unknownTypeEntry) Name() string               { return e.info.Name() }
func (e unknownTypeEntry) IsDir() bool                { return false }
func (e unknownTypeEntry) Type() os.FileMode          { return 0 }
func (e unknownTypeEntry) Info() (os.FileInfo, error) { return e.info, nil }

func TestUnknownEntryTypeChecksDirectoryInfo(t *testing.T) {
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !mayBeExportFolder(unknownTypeEntry{info: info}) {
		t.Fatal("directory with unknown entry type was skipped")
	}
}

func TestFolderCleanupSkipsCurrentAndContinuesAfterReadFailure(t *testing.T) {
	dir := t.TempDir()
	const marker = "--claude-session--owner"
	current := filepath.Join(dir, "2026-01-01"+marker+".md")
	unreadable := filepath.Join(dir, "2026-01-02"+marker+".md")
	obsolete := filepath.Join(dir, "2026-01-03"+marker+"_12345678.md")
	for _, item := range []struct {
		path, content string
		mode          os.FileMode
	}{
		{current, "current", 0600}, {obsolete, "old", 0600},
	} {
		if err := os.WriteFile(item.path, []byte(item.content), item.mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Base(unreadable), unreadable); err != nil {
		t.Fatal(err)
	}
	oldHash := sha256.Sum256([]byte("old"))
	currentHash := sha256.Sum256([]byte("current"))
	err := removeQueuedExport(dir, marker, []string{hex.EncodeToString(oldHash[:])}, map[string][]string{hex.EncodeToString(currentHash[:]): {"summary://claude/live"}}, nil)
	if err == nil {
		t.Fatal("unreadable export must keep the queue entry")
	}
	if _, err := os.Stat(current); err != nil {
		t.Fatalf("current export was removed: %v", err)
	}
	if _, err := os.Stat(obsolete); !os.IsNotExist(err) {
		t.Fatalf("later obsolete export was not removed: %v", err)
	}
}

func TestMatchesWorkspaceFolderRequiresExactHashSuffix(t *testing.T) {
	const workspace = "0123456789abcdef"
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"old-name-0123456789ab", true},
		{"new-name-0123456789ab", true},
		{"old-name", false},
		{"old-name-0123456789ab-extra", false},
		{"old-name-0123456789ac", false},
		{"-0123456789ab", false},
	} {
		if got := matchesWorkspaceFolder(tc.name, workspace); got != tc.want {
			t.Errorf("matchesWorkspaceFolder(%q)=%v, want %v", tc.name, got, tc.want)
		}
	}
}
