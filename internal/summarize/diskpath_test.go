package summarize

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExpandTilde(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"tilde alone", "~", home},
		{"tilde slash", "~/", home + "/"},
		{"tilde subdir", "~/.nano-brain/summaries", filepath.Join(home, ".nano-brain/summaries")},
		{"no tilde absolute", "/tmp/foo", "/tmp/foo"},
		{"no tilde relative", "foo/bar", "foo/bar"},
		{"tilde not at start", "/tmp/~/foo", "/tmp/~/foo"},
		{"empty", "", ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ExpandTilde(c.input)
			if err != nil {
				t.Fatalf("ExpandTilde(%q) error: %v", c.input, err)
			}
			if c.name == "tilde slash" {
				if !strings.HasPrefix(got, home) {
					t.Errorf("ExpandTilde(%q) = %q, expected to start with %q", c.input, got, home)
				}
				return
			}
			if got != c.want {
				t.Errorf("ExpandTilde(%q) = %q, want %q", c.input, got, c.want)
			}
		})
	}
}

func TestWorkspaceFolderName(t *testing.T) {
	cases := []struct {
		name, hash, want string
	}{
		{"nano-brain", "7f443561795a6fea64b6e8d35a9b06ed4d216b8a27af5e10e7137b261ade061f", "nano-brain-7f443561795a"},
		{"My Workspace!", "abcdef1234567890", "my-workspace-abcdef123456"},
		{"", "7f443561795a6fea64b6e8d35a9b06ed4d216b8a", "ws-7f443561795a"},
		{"", "abc", "ws-abc"},
		{"   ", "abcdef1234567890", "ws-abcdef123456"},
		{"workspace/with/slashes", "0123456789", "workspace-with-slashes-0123456789"},
	}

	for _, c := range cases {
		subName := c.name + "|" + c.hash
		if len(c.hash) > 6 {
			subName = c.name + "|" + c.hash[:6]
		}
		t.Run(subName, func(t *testing.T) {
			got := WorkspaceFolderName(c.name, c.hash)
			if got != c.want {
				t.Errorf("WorkspaceFolderName(%q, %q) = %q, want %q", c.name, c.hash, got, c.want)
			}
		})
	}
}

func TestBuildDiskPath(t *testing.T) {
	outputDir := "/tmp/summaries"
	date := time.Date(2026, 5, 30, 14, 23, 0, 0, time.UTC)

	cases := []struct {
		name, wsName, wsHash, source, title, want string
	}{
		{
			"happy path",
			"nano-brain",
			"7f443561795a6fea64b6e8d35a9b06ed4d216b8a27af5e10e7137b261ade061f",
			"opencode",
			"Watcher binary file filter root cause",
			"/tmp/summaries/nano-brain-7f443561795a/2026-05-30--opencode-watcher-binary-file-filter-root-cause--7f443561795a.md",
		},
		{
			"empty workspace name fallback",
			"",
			"7f443561795a6fea64b6e8d35a9b06ed4d216b8a",
			"claude",
			"Foo",
			"/tmp/summaries/ws-7f443561795a/2026-05-30--claude-foo--7f443561795a.md",
		},
		{
			"empty title fallback",
			"nano-brain",
			"7f443561795a",
			"opencode",
			"",
			"/tmp/summaries/nano-brain-7f443561795a/2026-05-30--opencode-untitled-session--7f443561795a.md",
		},
		{
			"long title truncated",
			"nano-brain",
			"7f443561795a",
			"opencode",
			strings.Repeat("verylongword", 30),
			"/tmp/summaries/nano-brain-7f443561795a/2026-05-30--opencode-" + strings.Repeat("verylongword", 6) + "verylong--7f443561795a.md",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := BuildDiskPath(outputDir, c.wsName, c.wsHash, c.source, c.title, date)
			if got != c.want {
				t.Errorf("BuildDiskPath() = %q\n                want %q", got, c.want)
			}
		})
	}
}

func TestBuildDiskPath_UsesUTCDate(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	dateLocal := time.Date(2026, 5, 30, 23, 30, 0, 0, loc)

	got := BuildDiskPath("/tmp", "ws", "hash", "opencode", "foo", dateLocal)
	if !strings.Contains(got, "2026-05-30") {
		t.Errorf("path %q should contain UTC date 2026-05-30 (Hanoi 23:30 + 7 = UTC 16:30 same day)", got)
	}

	dateLocalCrossesUTC := time.Date(2026, 5, 31, 2, 30, 0, 0, loc)
	got2 := BuildDiskPath("/tmp", "ws", "hash", "opencode", "foo", dateLocalCrossesUTC)
	if !strings.Contains(got2, "2026-05-30") {
		t.Errorf("path %q should contain UTC date 2026-05-30 (Hanoi May 31 02:30 = UTC May 30 19:30)", got2)
	}
}

func TestBuildDiskPath_SameNamedWorkspacesDoNotShareFolderOrFile(t *testing.T) {
	date := time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC)
	hashes := []string{"aaaaaaaaaaaa1111", "bbbbbbbbbbbb2222", "cccccccccccc3333"}
	seenDirs := map[string]bool{}
	seenFiles := map[string]bool{}
	for _, h := range hashes {
		p := BuildDiskPath("/out", "same-name", h, "claude", "Claude Code Session s1", date)
		if seenDirs[filepath.Dir(p)] || seenFiles[filepath.Base(p)] {
			t.Fatalf("workspace %s shares a folder or file name with an earlier same-named workspace: %s", h, p)
		}
		seenDirs[filepath.Dir(p)] = true
		seenFiles[filepath.Base(p)] = true
		if !strings.Contains(filepath.Base(p), h[:12]) {
			t.Fatalf("file name %q does not carry the owner %s", filepath.Base(p), h[:8])
		}
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestRemoveSummaryExports_OnlyIdenticalFilesInTheOwnFolder(t *testing.T) {
	out := t.TempDir()
	date := time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC)
	const hashA, hashB = "aaaaaaaaaaaa1111", "bbbbbbbbbbbb2222"
	content := []byte("# summary A")

	mine := BuildDiskPath(out, "same-name", hashA, "claude", "Claude Code Session s1", date)
	theirs := BuildDiskPath(out, "same-name", hashB, "claude", "Claude Code Session s1", date)
	legacy := filepath.Join(out, "same-name", "2026-05-30--claude-claude-code-session-s1.md")
	edited := filepath.Join(filepath.Dir(mine), "2026-05-31--claude-claude-code-session-s1--aaaaaaaaaaaa.md")
	for path, body := range map[string][]byte{mine: content, theirs: content, legacy: content, edited: []byte("# summary A, edited by the user")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	n, left := RemoveSummaryExports(out, "same-name", hashA, "claude", "Claude Code Session s1", sha256Hex(content), true)
	if n != 1 || len(left) != 0 {
		t.Fatalf("removed %d, leftovers %v; want exactly the own identical export and no leftovers", n, left)
	}
	for path, wantExists := range map[string]bool{mine: false, legacy: true, theirs: true, edited: true} {
		if _, err := os.Stat(path); (err == nil) != wantExists {
			t.Fatalf("%s exists=%v, want %v (legacy folders, other owners and edited files stay)", path, err == nil, wantExists)
		}
	}
	if n, left := RemoveSummaryExports(out, "same-name", hashA, "claude", "Claude Code Session s1", sha256Hex(content), true); n != 0 || len(left) != 0 {
		t.Fatalf("second run: removed %d, leftovers %v; a file that is already gone is not an error", n, left)
	}
}
