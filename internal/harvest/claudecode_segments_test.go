package harvest

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// rec builds a conversational record; line is the 1-based transcript line.
func rec(line int, typ, cwd string) claudeCodeMessage {
	return claudeCodeMessage{Type: typ, Cwd: cwd, line: line}
}

// recs builds n alternating user/assistant records in cwd starting at line.
func recs(start, n int, cwd string) []claudeCodeMessage {
	out := make([]claudeCodeMessage, 0, n)
	for i := 0; i < n; i++ {
		typ := "user"
		if i%2 == 1 {
			typ = "assistant"
		}
		out = append(out, rec(start+i, typ, cwd))
	}
	return out
}

func concat(parts ...[]claudeCodeMessage) []claudeCodeMessage {
	var out []claudeCodeMessage
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func lines(msgs []claudeCodeMessage) []int {
	out := make([]int, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.line)
	}
	return out
}

func planFor(plans []claudeOwnerPlan, ws string) *claudeOwnerPlan {
	for i := range plans {
		if plans[i].workspace == ws {
			return &plans[i]
		}
	}
	return nil
}

func TestCwdAttributorOwnerOf(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "alpha")
	aSub := filepath.Join(a, "pkg", "deep")
	aNested := filepath.Join(a, "inner")
	aNestedSub := filepath.Join(aNested, "src")
	b := filepath.Join(root, "beta")
	outside := filepath.Join(root, "gamma")
	mkdirs(t, aSub, aNestedSub, b, outside)

	attr := newCwdAttributor([]claudeWorkspaceRef{
		{hash: "A", path: a},
		{hash: "A-inner", path: aNested},
		{hash: "B", path: b},
	})

	cases := []struct {
		name, cwd, want string
	}{
		{"root", a, "A"},
		{"trailing slash", a + "/", "A"},
		{"dot spelling", a + "/.", "A"},
		{"subdirectory", aSub, "A"},
		{"nested workspace root wins", aNested, "A-inner"},
		{"inside nested workspace wins", aNestedSub, "A-inner"},
		{"other workspace", b, "B"},
		{"outside every workspace", outside, ""},
		{"deleted subdirectory still resolves", filepath.Join(a, "gone", "dir"), "A"},
		{"sibling sharing a name prefix", a + "-extra", ""},
		{"relative cwd never attributes", "alpha", ""},
		{"empty-ish root", "/", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := attr.ownerOf(tc.cwd); got != tc.want {
				t.Fatalf("ownerOf(%q) = %q, want %q", tc.cwd, got, tc.want)
			}
		})
	}
}

func TestCwdAttributorDuplicateRootsAreAmbiguous(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "alpha")
	link := filepath.Join(root, "alpha-link")
	mkdirs(t, filepath.Join(a, "pkg"))
	if err := os.Symlink(a, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	attr := newCwdAttributor([]claudeWorkspaceRef{{hash: "one", path: a}, {hash: "two", path: link}})
	if got := attr.ownerOf(filepath.Join(a, "pkg")); got != "" {
		t.Fatalf("two workspaces at one physical root: owner = %q, want none", got)
	}
}

func TestCwdAttributorSymlinkedRoot(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	link := filepath.Join(root, "link")
	mkdirs(t, filepath.Join(real, "pkg"))
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// Workspace registered through the symlink, transcript recorded through
	// the real path and vice versa.
	viaLink := newCwdAttributor([]claudeWorkspaceRef{{hash: "W", path: link}})
	if got := viaLink.ownerOf(filepath.Join(real, "pkg")); got != "W" {
		t.Fatalf("real cwd under symlinked root: owner = %q, want W", got)
	}
	viaReal := newCwdAttributor([]claudeWorkspaceRef{{hash: "W", path: real}})
	if got := viaReal.ownerOf(filepath.Join(link, "pkg")); got != "W" {
		t.Fatalf("symlinked cwd under real root: owner = %q, want W", got)
	}
}

func TestCwdAttributorCaseVariantOnCaseInsensitiveVolume(t *testing.T) {
	root := t.TempDir()
	lower := filepath.Join(root, "proj")
	mkdirs(t, filepath.Join(lower, "pkg"))
	upper := filepath.Join(root, "PROJ")
	if _, err := os.Stat(upper); err != nil {
		t.Skip("filesystem is case-sensitive")
	}
	attr := newCwdAttributor([]claudeWorkspaceRef{{hash: "W", path: lower}})
	if got := attr.ownerOf(filepath.Join(upper, "pkg")); got != "W" {
		t.Fatalf("case-variant cwd: owner = %q, want W", got)
	}
}

// normalizationSpellings returns the NFC and NFD spellings of one name under a
// fresh root and whether the filesystem treats them as one directory.
func normalizationSpellings(t *testing.T) (nfc, nfd string, sameDir bool) {
	t.Helper()
	root := t.TempDir()
	nfc = filepath.Join(root, "caf\u00e9")
	nfd = filepath.Join(root, "cafe\u0301")
	mkdirs(t, filepath.Join(nfc, "pkg"))
	infoNFC, err := os.Stat(nfc)
	if err != nil {
		t.Fatal(err)
	}
	infoNFD, err := os.Stat(nfd)
	return nfc, nfd, err == nil && os.SameFile(infoNFC, infoNFD)
}

// On a filesystem that folds the two spellings (macOS APFS) the NFD spelling
// of an NFC workspace is the same directory and attributes to it.
func TestCwdAttributorUnicodeSpellingsOfOneDirectory(t *testing.T) {
	nfc, nfd, sameDir := normalizationSpellings(t)
	if !sameDir {
		t.Skip("filesystem keeps NFC and NFD spellings apart; see TestCwdAttributorNFCAndNFDDirectoriesAreDistinct")
	}
	attr := newCwdAttributor([]claudeWorkspaceRef{{hash: "W", path: nfc}})
	if got := attr.ownerOf(filepath.Join(nfd, "pkg")); got != "W" {
		t.Fatalf("NFD cwd under NFC root: owner = %q, want W", got)
	}
}

// On a normalization-sensitive filesystem (Linux ext4) a transcript from one
// directory must never attribute to a workspace whose name differs only in
// Unicode normalization, whether that directory exists or not.
func TestCwdAttributorNFCAndNFDDirectoriesAreDistinct(t *testing.T) {
	nfc, nfd, sameDir := normalizationSpellings(t)
	if sameDir {
		t.Skip("filesystem folds NFC and NFD spellings into one directory (macOS APFS); runs on Linux CI")
	}
	attr := newCwdAttributor([]claudeWorkspaceRef{{hash: "W", path: nfc}})
	if got := attr.ownerOf(filepath.Join(nfd, "pkg")); got != "" {
		t.Fatalf("missing NFD cwd attributed to NFC workspace: owner = %q, want none", got)
	}
	// The attributor caches answers by cwd, so the existing-directory direction
	// needs a fresh one built after the directory exists.
	mkdirs(t, filepath.Join(nfd, "pkg"))
	attr = newCwdAttributor([]claudeWorkspaceRef{{hash: "W", path: nfc}})
	if got := attr.ownerOf(filepath.Join(nfd, "pkg")); got != "" {
		t.Fatalf("existing, distinct NFD directory attributed to NFC workspace: owner = %q, want none", got)
	}
	if got := attr.ownerOf(filepath.Join(nfc, "pkg")); got != "W" {
		t.Fatalf("NFC cwd under NFC root: owner = %q, want W", got)
	}
	reverse := newCwdAttributor([]claudeWorkspaceRef{{hash: "D", path: nfd}})
	if got := reverse.ownerOf(filepath.Join(nfc, "pkg")); got != "" {
		t.Fatalf("NFC directory attributed to NFD workspace: owner = %q, want none", got)
	}
}

func twoWorkspaces(t *testing.T) (attr *cwdAttributor, a, aSub, b, outside string) {
	t.Helper()
	root := t.TempDir()
	a = filepath.Join(root, "alpha")
	aSub = filepath.Join(a, "pkg")
	b = filepath.Join(root, "beta")
	outside = filepath.Join(root, "gamma")
	mkdirs(t, aSub, b, outside)
	return newCwdAttributor([]claudeWorkspaceRef{{hash: "A", path: a}, {hash: "B", path: b}}), a, aSub, b, outside
}

func TestPlanClaudeOwnersSingleCwdIsKeptWhole(t *testing.T) {
	attr, a, _, _, _ := twoWorkspaces(t)
	msgs := concat([]claudeCodeMessage{rec(1, "mode", "")}, recs(2, 6, a))
	plans := planClaudeOwners("s", msgs, attr)
	if len(plans) != 1 || plans[0].workspace != "A" {
		t.Fatalf("plans = %+v, want one plan for A", plans)
	}
	if plans[0].provenance != nil {
		t.Fatalf("whole transcript must carry no provenance, got %+v", plans[0].provenance)
	}
	if !reflect.DeepEqual(lines(plans[0].msgs), lines(msgs)) {
		t.Fatalf("kept lines = %v, want all %v", lines(plans[0].msgs), lines(msgs))
	}
}

func TestPlanClaudeOwnersRootAndSubdirectoryAreOneSegment(t *testing.T) {
	attr, a, aSub, _, _ := twoWorkspaces(t)
	msgs := concat(recs(1, 4, a), recs(5, 4, aSub), recs(9, 4, a))
	plans := planClaudeOwners("s", msgs, attr)
	if len(plans) != 1 || plans[0].provenance != nil {
		t.Fatalf("plans = %+v, want a single whole plan for A", plans)
	}
	if got := len(plans[0].msgs); got != 12 {
		t.Fatalf("kept %d records, want all 12 (same-workspace cwd moves are not boundaries)", got)
	}
}

func TestPlanClaudeOwnersMoveBetweenWorkspaces(t *testing.T) {
	attr, a, aSub, b, _ := twoWorkspaces(t)
	// lines 1-6 in A, 7-8 in A's subdirectory, 9-14 in B
	msgs := concat(recs(1, 6, a), recs(7, 2, aSub), recs(9, 6, b))
	plans := planClaudeOwners("sess", msgs, attr)
	if len(plans) != 2 {
		t.Fatalf("plans = %d, want 2", len(plans))
	}
	pa, pb := planFor(plans, "A"), planFor(plans, "B")
	if !reflect.DeepEqual(lines(pa.msgs), []int{1, 2, 3, 4, 5, 6}) {
		t.Fatalf("A kept lines = %v, want 1..6", lines(pa.msgs))
	}
	if !reflect.DeepEqual(lines(pb.msgs), []int{11, 12, 13, 14}) {
		t.Fatalf("B kept lines = %v, want 11..14", lines(pb.msgs))
	}
	// Nothing from B's range in A and nothing from A's range in B.
	for _, l := range lines(pa.msgs) {
		if l >= 9 {
			t.Fatalf("A received line %d from B's range", l)
		}
	}
	for _, l := range lines(pb.msgs) {
		if l <= 8 {
			t.Fatalf("B received line %d from A's range", l)
		}
	}
	wantA := &claudeProvenance{
		Transcript:      "sess.jsonl",
		BoundaryRecords: claudeBoundaryRecords,
		Segments:        []claudeSegmentProvenance{{LineStart: 1, LineEnd: 8, Kept: 6, BoundaryDropped: 2}},
		Omitted:         claudeOmitted{OtherWorkspace: 6},
	}
	if !reflect.DeepEqual(pa.provenance, wantA) {
		t.Fatalf("A provenance = %+v, want %+v", pa.provenance, wantA)
	}
	if pb.provenance.Omitted.OtherWorkspace != 8 || pb.provenance.Segments[0].BoundaryDropped != 2 {
		t.Fatalf("B provenance = %+v", pb.provenance)
	}
}

func TestPlanClaudeOwnersOutsideEveryWorkspaceIsDropped(t *testing.T) {
	attr, a, _, _, outside := twoWorkspaces(t)
	t.Run("all outside persists nothing", func(t *testing.T) {
		if plans := planClaudeOwners("s", recs(1, 6, outside), attr); len(plans) != 0 {
			t.Fatalf("plans = %+v, want none", plans)
		}
	})
	t.Run("outside segment is dropped and counted", func(t *testing.T) {
		plans := planClaudeOwners("s", concat(recs(1, 6, a), recs(7, 6, outside)), attr)
		if len(plans) != 1 || plans[0].workspace != "A" {
			t.Fatalf("plans = %+v, want only A", plans)
		}
		if got := lines(plans[0].msgs); !reflect.DeepEqual(got, []int{1, 2, 3, 4}) {
			t.Fatalf("A kept lines = %v, want 1..4", got)
		}
		if plans[0].provenance.Omitted.Unattributed != 6 {
			t.Fatalf("omitted = %+v, want 6 unattributed", plans[0].provenance.Omitted)
		}
	})
}

func TestPlanClaudeOwnersRecordsWithoutCwd(t *testing.T) {
	attr, a, _, b, _ := twoWorkspaces(t)
	t.Run("leading records join the first segment", func(t *testing.T) {
		msgs := concat([]claudeCodeMessage{rec(1, "mode", ""), rec(2, "file-history-snapshot", "")}, recs(3, 4, a))
		plans := planClaudeOwners("s", msgs, attr)
		if len(plans) != 1 || len(plans[0].msgs) != 6 || plans[0].provenance != nil {
			t.Fatalf("plans = %+v, want one whole plan of 6 records", plans)
		}
	})
	t.Run("leading records before an unattributed cwd are dropped", func(t *testing.T) {
		_, _, _, _, outside := twoWorkspaces(t)
		msgs := concat([]claudeCodeMessage{rec(1, "user", "")}, recs(2, 4, outside))
		if plans := planClaudeOwners("s", msgs, attr); len(plans) != 0 {
			t.Fatalf("plans = %+v, want none", plans)
		}
	})
	t.Run("middle records join the previous segment", func(t *testing.T) {
		msgs := concat(recs(1, 4, a), []claudeCodeMessage{rec(5, "user", "")}, recs(6, 4, a))
		plans := planClaudeOwners("s", msgs, attr)
		if len(plans) != 1 || len(plans[0].msgs) != 9 {
			t.Fatalf("plans = %+v, want one plan with all 9 records", plans)
		}
	})
	t.Run("record without cwd at a boundary follows the previous segment and is dropped with it", func(t *testing.T) {
		msgs := concat(recs(1, 6, a), []claudeCodeMessage{rec(7, "mode", "")}, recs(8, 6, b))
		plans := planClaudeOwners("s", msgs, attr)
		pa, pb := planFor(plans, "A"), planFor(plans, "B")
		if got := lines(pa.msgs); !reflect.DeepEqual(got, []int{1, 2, 3, 4}) {
			t.Fatalf("A kept lines = %v, want 1..4 (cwd-less line 7 sits in the dropped window)", got)
		}
		if got := lines(pb.msgs); !reflect.DeepEqual(got, []int{10, 11, 12, 13}) {
			t.Fatalf("B kept lines = %v, want 10..13", got)
		}
	})
}

func TestPlanClaudeOwnersNonAdjacentSegmentsKeepOrderAndGapMarker(t *testing.T) {
	attr, a, _, b, _ := twoWorkspaces(t)
	msgs := concat(recs(1, 6, a), recs(7, 6, b), recs(13, 6, a))
	plans := planClaudeOwners("s", msgs, attr)
	pa := planFor(plans, "A")
	if got := lines(pa.msgs); !reflect.DeepEqual(got, []int{1, 2, 3, 4, 15, 16, 17, 18}) {
		t.Fatalf("A kept lines = %v", got)
	}
	gaps := 0
	for _, m := range pa.msgs {
		if m.gapBefore {
			gaps++
			if m.line != 15 {
				t.Fatalf("gap marker on line %d, want 15", m.line)
			}
		}
	}
	if gaps != 1 || len(pa.provenance.Segments) != 2 {
		t.Fatalf("gaps = %d, segments = %d, want 1 and 2", gaps, len(pa.provenance.Segments))
	}
	md := renderClaudeCodeMarkdown("s", pa.msgs)
	if strings.Count(md, "segment break") != 1 {
		t.Fatalf("rendered markdown must carry exactly one segment break marker:\n%s", md)
	}
}

func TestPlanClaudeOwnersTinySegmentBetweenBoundariesIsDropped(t *testing.T) {
	attr, a, _, b, _ := twoWorkspaces(t)
	// A segment of B shorter than the boundary window on both sides leaves B
	// with no conversational record, so B gets nothing.
	msgs := concat(recs(1, 6, a), recs(7, 2, b), recs(9, 6, a))
	plans := planClaudeOwners("s", msgs, attr)
	if planFor(plans, "B") != nil {
		t.Fatalf("B must receive nothing from a segment swallowed by its boundaries: %+v", plans)
	}
	if planFor(plans, "A") == nil {
		t.Fatalf("A plan missing: %+v", plans)
	}
}

func TestClaudeProcessedFiles(t *testing.T) {
	var nilCache *claudeProcessedFiles
	nilCache.record("f", "1/1", nil)
	nilCache.reset("fp")
	if _, ok := nilCache.unchanged("f", "1/1"); ok {
		t.Fatal("nil cache must remember nothing")
	}

	p := newClaudeProcessedFiles()
	p.reset("set-1")
	if _, ok := p.unchanged("f", "1/1"); ok {
		t.Fatal("unknown file reported unchanged")
	}
	p.record("f", "1/1", []string{"A"})
	if owners, ok := p.unchanged("f", "1/1"); !ok || !reflect.DeepEqual(owners, []string{"A"}) {
		t.Fatalf("unchanged = %v %v, want [A] true", owners, ok)
	}
	if _, ok := p.unchanged("f", "2/1"); ok {
		t.Fatal("a grown file must not be unchanged")
	}
	if _, ok := p.unchanged("f", ""); ok {
		t.Fatal("an unreadable stamp must never count as unchanged")
	}
	p.reset("set-1")
	if _, ok := p.unchanged("f", "1/1"); !ok {
		t.Fatal("the same registered set must keep the remembered files")
	}
	p.reset("set-2")
	if _, ok := p.unchanged("f", "1/1"); ok {
		t.Fatal("a changed registered set must forget the remembered files")
	}
}

func TestCwdAttributorDeletedDirBehindSymlinkFollowsTheLink(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "alpha")
	bSub := filepath.Join(root, "beta", "sub")
	mkdirs(t, a, bSub)
	if err := os.Symlink(bSub, filepath.Join(a, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	attr := newCwdAttributor([]claudeWorkspaceRef{{hash: "A", path: a}, {hash: "B", path: filepath.Join(root, "beta")}})
	if got := attr.ownerOf(filepath.Join(a, "link", "gone", "dir")); got != "B" {
		t.Fatalf("deleted dir behind a link into beta: owner = %q, want B", got)
	}
}

func TestRegisteredFingerprint(t *testing.T) {
	ab := []claudeWorkspaceRef{{hash: "a", path: "/p/a"}, {hash: "b", path: "/p/b"}}
	ba := []claudeWorkspaceRef{{hash: "b", path: "/p/b"}, {hash: "a", path: "/p/a"}}
	if registeredFingerprint(ab) != registeredFingerprint(ba) {
		t.Fatal("fingerprint must not depend on order")
	}
	if registeredFingerprint(ab) == registeredFingerprint(ab[:1]) {
		t.Fatal("fingerprint must change when a workspace is added")
	}
}
