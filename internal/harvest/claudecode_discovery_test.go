package harvest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

func TestExistingClaudeBaseDirsDedupesSymlinkAliases(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation often requires extra privilege on windows")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real", "projects")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(filepath.Join(root, "real"), alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	aliasProjects := filepath.Join(alias, "projects")

	got := existingClaudeBaseDirs([]string{realDir, aliasProjects, realDir})
	if len(got) != 1 || got[0] != realDir {
		t.Fatalf("existingClaudeBaseDirs() = %v, want only [%s]", got, realDir)
	}
}

func TestSameFilesystemPath_NormalizesLexicalAndSymlinkPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation often requires extra privilege on windows")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "workspace")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "workspace-link")
	if err := os.Symlink(realDir, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	if !sameFilesystemPath(realDir, filepath.Join(realDir, ".")) {
		t.Fatal("sameFilesystemPath should match lexical equivalents")
	}
	if !sameFilesystemPath(realDir, alias) {
		t.Fatal("sameFilesystemPath should match symlink aliases")
	}
	if sameFilesystemPath(realDir, filepath.Join(root, "other")) {
		t.Fatal("sameFilesystemPath should reject different paths")
	}
}

func TestDiscoverClaudeLeafBindingsGroupsEncodedCollisions(t *testing.T) {
	root := t.TempDir()
	baseDir := filepath.Join(root, "projects")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsA := filepath.Join(root, "work space")
	wsB := filepath.Join(root, "work-space")
	encodedA := EncodeClaudeProjectsDir(wsA)
	encodedB := EncodeClaudeProjectsDir(wsB)
	if encodedA != encodedB {
		t.Fatalf("test paths do not collide: %q vs %q", encodedA, encodedB)
	}
	leafDir := filepath.Join(baseDir, encodedA)
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}

	bindings := discoverClaudeLeafBindings([]string{baseDir}, []sqlc.Workspace{
		{Hash: "hash-a", Path: wsA},
		{Hash: "hash-b", Path: wsB},
	})
	if len(bindings) != 1 {
		t.Fatalf("discoverClaudeLeafBindings() returned %d bindings, want 1", len(bindings))
	}
	if len(bindings[0].workspaces) != 2 {
		t.Fatalf("collision binding has %d workspaces, want 2", len(bindings[0].workspaces))
	}
	if bindings[0].workspaces["hash-a"].Path != wsA || bindings[0].workspaces["hash-b"].Path != wsB {
		t.Fatalf("collision binding workspaces = %#v", bindings[0].workspaces)
	}
}

// requireCaseInsensitiveFilesystem creates upperName under parent and probes
// whether the host filesystem resolves the lowerName case-variant spelling to
// it. On case-sensitive filesystems the case-variant collision cannot exist,
// so tests skip.
func requireCaseInsensitiveFilesystem(t *testing.T, parent, upperName, lowerName string) {
	t.Helper()
	upper := filepath.Join(parent, upperName)
	if err := os.MkdirAll(upper, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(parent, lowerName)); err != nil {
		t.Skipf("filesystem is case-sensitive (%v): case-variant collision cannot occur here", err)
	}
}

func TestDiscoverClaudeLeafBindingsGroupsCaseVariantSpellings(t *testing.T) {
	root := t.TempDir()
	baseDir := filepath.Join(root, "projects")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsA := filepath.Join(root, "Work space")
	wsB := filepath.Join(root, "work space")
	encodedA := EncodeClaudeProjectsDir(wsA)
	encodedB := EncodeClaudeProjectsDir(wsB)
	if encodedA == encodedB {
		t.Fatalf("test paths must encode to case-variant distinct spellings, both gave %q", encodedA)
	}
	if !strings.EqualFold(encodedA, encodedB) {
		t.Fatalf("test encodings must differ only by case: %q vs %q", encodedA, encodedB)
	}
	// Creating the leaf under one casing is enough: on a case-insensitive
	// filesystem the other casing stats the same physical directory.
	requireCaseInsensitiveFilesystem(t, baseDir, encodedA, encodedB)

	bindings := discoverClaudeLeafBindings([]string{baseDir}, []sqlc.Workspace{
		{Hash: "hash-a", Path: wsA},
		{Hash: "hash-b", Path: wsB},
	})
	if len(bindings) != 1 {
		t.Fatalf("discoverClaudeLeafBindings() returned %d bindings, want 1 (case variants share one physical leaf)", len(bindings))
	}
	if len(bindings[0].workspaces) != 2 {
		t.Fatalf("case-variant binding has %d workspaces, want 2", len(bindings[0].workspaces))
	}
	if bindings[0].workspaces["hash-a"].Path != wsA || bindings[0].workspaces["hash-b"].Path != wsB {
		t.Fatalf("case-variant binding workspaces = %#v", bindings[0].workspaces)
	}
}

func TestExistingClaudeBaseDirsDedupesCaseVariantSpellings(t *testing.T) {
	root := t.TempDir()
	requireCaseInsensitiveFilesystem(t, root, "Projects", "projects")
	upper := filepath.Join(root, "Projects")
	lower := filepath.Join(root, "projects")

	got := existingClaudeBaseDirs([]string{upper, lower})
	if len(got) != 1 || got[0] != upper {
		t.Fatalf("existingClaudeBaseDirs() = %v, want only [%s] (case variants share one physical dir)", got, upper)
	}
}

func TestDiscoverClaudeLeafBindingsKeepsDistinctLeavesSeparate(t *testing.T) {
	root := t.TempDir()
	baseDir := filepath.Join(root, "projects")
	wsA := filepath.Join(root, "alpha")
	wsB := filepath.Join(root, "beta")
	for _, ws := range []string{wsA, wsB} {
		if err := os.MkdirAll(filepath.Join(baseDir, EncodeClaudeProjectsDir(ws)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	bindings := discoverClaudeLeafBindings([]string{baseDir}, []sqlc.Workspace{
		{Hash: "hash-a", Path: wsA},
		{Hash: "hash-b", Path: wsB},
	})
	if len(bindings) != 2 {
		t.Fatalf("discoverClaudeLeafBindings() returned %d bindings, want 2", len(bindings))
	}
	for _, binding := range bindings {
		if len(binding.workspaces) != 1 {
			t.Fatalf("distinct leaf binding has %d workspaces, want 1", len(binding.workspaces))
		}
	}
}

func TestEncodeClaudeProjectsDirMatchesClaudeCharacterRules(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/fake/workspace/plain", "-fake-workspace-plain"},
		{"/fake/work space/my_project.v2", "-fake-work-space-my-project-v2"},
		{`C:\fake\work tree`, "C--fake-work-tree"},
	}
	for _, tt := range tests {
		if got := EncodeClaudeProjectsDir(tt.path); got != tt.want {
			t.Errorf("EncodeClaudeProjectsDir(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
	// Claude Code's JavaScript encoder operates on UTF-16 code units, so a
	// non-BMP emoji contributes two dashes plus the preceding separator dash.
	if got, want := EncodeClaudeProjectsDir("/x/😀"), "-x---"; got != want {
		t.Errorf("EncodeClaudeProjectsDir emoji path = %q, want %q", got, want)
	}

	atLimit := "/" + strings.Repeat("a", 199)
	if got := EncodeClaudeProjectsDir(atLimit); len(got) != 200 || strings.Contains(got, "djaaup") {
		t.Errorf("EncodeClaudeProjectsDir 200-unit path length = %d with unexpected hash suffix %q", len(got), got)
	}
	overLimit := "/" + strings.Repeat("a", 210)
	got := EncodeClaudeProjectsDir(overLimit)
	if len(got) != 207 || !strings.HasSuffix(got, "-djaaup") {
		t.Errorf("EncodeClaudeProjectsDir over-limit path = length %d suffix %q, want length 207 and Java-hash suffix -djaaup", len(got), got[len(got)-7:])
	}
}

func TestEncodeClaudeProjectsDirNFCNFDEquivalence(t *testing.T) {
	// U+00E9 (é as a single NFC codepoint) vs U+0065 U+0301 (e + combining
	// acute accent, the NFD spelling). The two are canonically equivalent but
	// differ as byte strings; Claude Code NFC-normalizes before slugifying, so
	// both must encode to the same leaf. Escape sequences are used throughout
	// so the fixture does not depend on editor encoding.
	nfc := "/x/caf\u00e9"
	nfd := "/x/cafe\u0301"
	if nfc == nfd {
		t.Fatal("fixture bug: NFC and NFD spellings must differ as byte strings")
	}

	gotNFC := EncodeClaudeProjectsDir(nfc)
	gotNFD := EncodeClaudeProjectsDir(nfd)
	if gotNFC != gotNFD {
		t.Errorf("EncodeClaudeProjectsDir NFC/NFD mismatch: NFC %q -> %q, NFD %q -> %q", nfc, gotNFC, nfd, gotNFD)
	}
	// NFC é is one non-alphanumeric code unit and collapses to a single dash.
	// Without normalization the NFD spelling would instead encode as
	// "-x-cafe--": the ASCII 'e' survives and the combining accent adds a dash.
	if want := "-x-caf-"; gotNFC != want {
		t.Errorf("EncodeClaudeProjectsDir(%q) = %q, want %q", nfc, gotNFC, want)
	}
}

func TestEncodeClaudeProjectsDirLongPathNFCNFDEquivalence(t *testing.T) {
	// Over-200-UTF-16-unit path containing é before the truncation point. In
	// NFD the pre-truncation string is one code unit longer AND carries an
	// extra alphanumeric 'e', so without normalization both the truncated
	// prefix and the Java-hash suffix would differ between the spellings.
	nfc := "/" + strings.Repeat("a", 100) + "/caf\u00e9/" + strings.Repeat("b", 120)
	nfd := "/" + strings.Repeat("a", 100) + "/cafe\u0301/" + strings.Repeat("b", 120)
	if nfc == nfd {
		t.Fatal("fixture bug: NFC and NFD spellings must differ as byte strings")
	}
	if units := utf16.Encode([]rune(nfc)); len(units) <= 200 {
		t.Fatalf("fixture bug: NFC path is %d UTF-16 units, want > 200 to exercise the hash suffix", len(units))
	}
	if units := utf16.Encode([]rune(nfd)); len(units) <= len(utf16.Encode([]rune(nfc))) {
		t.Fatal("fixture bug: NFD path should be longer in UTF-16 units than the NFC path")
	}

	gotNFC := EncodeClaudeProjectsDir(nfc)
	gotNFD := EncodeClaudeProjectsDir(nfd)
	if gotNFC != gotNFD {
		t.Errorf("long-path NFC/NFD mismatch:\nNFC: %q\nNFD: %q", gotNFC, gotNFD)
	}
	// Over-limit encodings are exactly 200 truncated chars + '-' + base36 hash.
	if len(gotNFC) <= 201 {
		t.Errorf("over-limit encoding length = %d, want > 201 (truncation + hash suffix)", len(gotNFC))
	}
	if gotNFC[200] != '-' {
		t.Errorf("over-limit encoding char 200 = %q, want '-' hash separator", gotNFC[200])
	}
}

func TestSameFilesystemPathUnicodeNormalization(t *testing.T) {
	// Without filesystem identity to consult (neither path exists) two
	// spellings that differ only in Unicode normalization are not provably one
	// directory, so they must not match: on a normalization-sensitive
	// filesystem they can be two distinct directories (#762). Identical
	// spellings still match.
	nfc := "/x/caf\u00e9"
	nfd := "/x/cafe\u0301"
	if sameFilesystemPath(nfc, nfd) {
		t.Errorf("sameFilesystemPath(%q, %q) = true, want false (identity unavailable, fail closed)", nfc, nfd)
	}
	if !sameFilesystemPath(nfc, nfc) {
		t.Errorf("sameFilesystemPath(%q, %q) = false, want true for identical spellings", nfc, nfc)
	}
}

func TestSameFilesystemPathCaseVariantSpellingsOnDisk(t *testing.T) {
	root := t.TempDir()
	requireCaseInsensitiveFilesystem(t, root, "Work space", "work space")
	upper := filepath.Join(root, "Work space")
	lower := filepath.Join(root, "work space")

	if !sameFilesystemPath(upper, lower) {
		t.Errorf("sameFilesystemPath(%q, %q) = false, want true: case variants of one physical directory", upper, lower)
	}
	// A path that does not exist at all must still compare false against a
	// spelling mismatch — os.SameFile requires existence, so the string forms
	// are all there is and they differ.
	missing := filepath.Join(root, "missing")
	if sameFilesystemPath(upper, missing) {
		t.Errorf("sameFilesystemPath(%q, %q) = true, want false for non-existent path", upper, missing)
	}
	// Two genuinely distinct existing directories must stay false even though
	// both can be statted: identity, not mere existence, decides.
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if sameFilesystemPath(upper, other) {
		t.Errorf("sameFilesystemPath(%q, %q) = true, want false for distinct physical directories", upper, other)
	}
}

func TestSameFilesystemPathUnicodeNormalizationOnDisk(t *testing.T) {
	// Filesystem-backed variant: the directory is created with its NFC
	// spelling, then compared against the NFD spelling. Identity decides. On
	// APFS both spellings resolve to the same inode, so they match; on Linux
	// the NFD spelling is a different, missing path, so they must not match.
	root := t.TempDir()
	nfcDir := filepath.Join(root, "caf\u00e9")
	if err := os.MkdirAll(nfcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nfdDir := filepath.Join(root, "cafe\u0301")
	want := false
	if info, err := os.Stat(nfdDir); err == nil {
		nfcInfo, statErr := os.Stat(nfcDir)
		if statErr != nil {
			t.Fatal(statErr)
		}
		want = os.SameFile(info, nfcInfo)
	}
	if got := sameFilesystemPath(nfcDir, nfdDir); got != want {
		t.Errorf("sameFilesystemPath(%q, %q) = %v, want %v (decided by filesystem identity)", nfcDir, nfdDir, got, want)
	}
}

func TestSameFilesystemPathRejectsRelativeAgainstDaemonCwd(t *testing.T) {
	daemonCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if sameFilesystemPath(".", daemonCwd) {
		t.Fatal("relative cwd must not resolve against daemon process cwd")
	}
	if sameFilesystemPath(daemonCwd, ".") {
		t.Fatal("relative workspace path must not resolve against daemon process cwd")
	}
	if sameFilesystemPath(".", ".") {
		t.Fatal("two relative paths must not match each other")
	}
}
