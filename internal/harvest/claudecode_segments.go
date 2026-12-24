package harvest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"golang.org/x/text/unicode/norm"
)

// claudeBoundaryRecords is how many conversational (user/assistant) records
// are dropped on each side of a transition between two different owners. One
// tool round trip is an assistant record plus the user record carrying its
// result, and the working directory flips on the record that follows the
// `cd`, so two records per side cover the turn that straddles the move.
const claudeBoundaryRecords = 2

// claudeWorkspaceRef is a registered workspace root a cwd can attribute to.
type claudeWorkspaceRef struct {
	hash string
	path string
}

// cwdAttributor maps a transcript cwd to the registered workspace whose root
// tree contains it. The deepest registered root wins; a cwd inside no
// registered workspace, or equally inside two distinct workspaces registered
// at the same root, attributes to none (empty owner). It is built once per
// harvest cycle and caches its answers.
type cwdAttributor struct {
	// roots indexes workspaces by their case-folded canonical root, so an
	// ancestor is looked up directly instead of compared against every
	// registered workspace.
	roots map[string][]claudeWorkspaceRef
	cache map[string]string
}

func newCwdAttributor(workspaces []claudeWorkspaceRef) *cwdAttributor {
	a := &cwdAttributor{roots: make(map[string][]claudeWorkspaceRef), cache: make(map[string]string)}
	for _, ws := range workspaces {
		resolved := resolveFilesystemPath(ws.path)
		if !filepath.IsAbs(resolved) {
			continue
		}
		key := lookupKey(resolved)
		a.roots[key] = append(a.roots[key], ws)
	}
	return a
}

// ownerOf returns the owning workspace hash for cwd, or "" for none. Relative
// cwds never attribute: they cannot be resolved against the daemon's own cwd.
func (a *cwdAttributor) ownerOf(cwd string) string {
	// Keyed by the cwd as recorded: a transcript repeats a few cwds thousands
	// of times and canonicalizing touches the disk.
	if owner, ok := a.cache[cwd]; ok {
		return owner
	}
	owner := ""
	if clean := filepath.Clean(cwd); filepath.IsAbs(clean) {
		owner = a.resolve(resolveWithMissingTail(clean))
	}
	a.cache[cwd] = owner
	return owner
}

// resolveWithMissingTail resolves symlinks in the deepest existing prefix of
// an absolute path and appends the missing components lexically. A cwd that
// was deleted since the transcript was written therefore still walks up the
// real directory tree: a symlink in its prefix leads into the link's target,
// never back through the link's lexical parents. The spelling the filesystem
// returned is kept as is, with no Unicode normalization: identity checks need
// it, since on a normalization-sensitive filesystem the NFC and NFD spellings
// of a name can be two different directories.
func resolveWithMissingTail(p string) string {
	tail := ""
	for dir := p; ; {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, tail)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		tail = filepath.Join(filepath.Base(dir), tail)
		dir = parent
	}
}

// lookupKey is the form a path is indexed and looked up under: Unicode NFC and
// lower case. It only finds candidates; sameFilesystemPath, fed the original
// spelling, decides whether a candidate is the same directory.
func lookupKey(p string) string { return strings.ToLower(norm.NFC.String(p)) }

// resolve walks from the cwd up to the filesystem root. The first ancestor
// that is a registered root is the deepest containing root. A case-folded
// index hit is confirmed with sameFilesystemPath, so a case-variant spelling
// matches on a case-insensitive volume while two distinct directories that
// differ only in case on a case-sensitive one do not.
func (a *cwdAttributor) resolve(resolved string) string {
	for dir := resolved; ; {
		owner, ambiguous := "", false
		for _, ws := range a.roots[lookupKey(dir)] {
			if !sameFilesystemPath(dir, ws.path) {
				continue
			}
			if owner != "" && owner != ws.hash {
				ambiguous = true
			}
			owner = ws.hash
		}
		if ambiguous {
			return ""
		}
		if owner != "" {
			return owner
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// claudeProcessedFiles remembers transcripts a path-bound harvest has fully
// processed, keyed by path with a size and mtime stamp, so the next cycle does
// not re-parse them. It lives as long as the discovery harvester; a restart
// re-parses once. The remembered set is valid only for one set of registered
// workspaces (reset clears it when that set changes), because a new workspace
// can own records an earlier cycle had to drop. A nil receiver remembers
// nothing.
type claudeProcessedFiles struct {
	mu          sync.Mutex
	fingerprint string
	entries     map[string]claudeProcessedEntry
}

// claudeProcessedEntry is the file stamp plus the workspaces the transcript
// was persisted to, so a skip can first confirm those documents still exist
// (a workspace reset deletes them without touching the transcript).
type claudeProcessedEntry struct {
	stamp  string
	owners []string
}

func newClaudeProcessedFiles() *claudeProcessedFiles {
	return &claudeProcessedFiles{entries: make(map[string]claudeProcessedEntry)}
}

// claudeFileStamp is taken before a transcript is parsed, so records appended
// while it is being processed change the stamp and are picked up next cycle.
func claudeFileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
}

// reset forgets every remembered transcript unless fingerprint is the one the
// remembered set was built under.
func (p *claudeProcessedFiles) reset(fingerprint string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fingerprint != fingerprint {
		p.fingerprint = fingerprint
		p.entries = make(map[string]claudeProcessedEntry)
	}
}

// unchanged reports the owners a transcript was persisted to when its stamp
// still matches the remembered one.
func (p *claudeProcessedFiles) unchanged(path, stamp string) ([]string, bool) {
	if p == nil || stamp == "" {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.entries[path]
	return e.owners, ok && e.stamp == stamp
}

func (p *claudeProcessedFiles) record(path, stamp string, owners []string) {
	if p == nil || stamp == "" {
		return
	}
	p.mu.Lock()
	p.entries[path] = claudeProcessedEntry{stamp: stamp, owners: owners}
	p.mu.Unlock()
}

// registeredFingerprint identifies a set of registered workspaces.
func registeredFingerprint(workspaces []claudeWorkspaceRef) string {
	lines := make([]string, 0, len(workspaces))
	for _, ws := range workspaces {
		lines = append(lines, ws.hash+"\x00"+ws.path)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// claudeSegment is a maximal run of consecutive records with the same owner.
// first and last are inclusive indices into the transcript's records.
type claudeSegment struct {
	owner string
	first int
	last  int
}

func isConversational(m *claudeCodeMessage) bool {
	return m.Type == "user" || m.Type == "assistant"
}

// segmentClaudeTranscript groups consecutive records by owner. Records without
// a cwd attach to the previous record's segment; leading records without a cwd
// attach to the first segment. The caller guarantees at least one record
// carries a cwd. Two cwds that attribute to the same workspace (root and a
// subdirectory) fall into one segment, so moving between them is not a
// boundary.
func segmentClaudeTranscript(msgs []claudeCodeMessage, attr *cwdAttributor) []claudeSegment {
	firstCwd := 0
	for firstCwd < len(msgs) && msgs[firstCwd].Cwd == "" {
		firstCwd++
	}
	cur := attr.ownerOf(msgs[firstCwd].Cwd)
	var segs []claudeSegment
	for i := range msgs {
		if msgs[i].Cwd != "" {
			cur = attr.ownerOf(msgs[i].Cwd)
		}
		if n := len(segs); n > 0 && segs[n-1].owner == cur {
			segs[n-1].last = i
			continue
		}
		segs = append(segs, claudeSegment{owner: cur, first: i, last: i})
	}
	return segs
}

// boundaryDropped marks the records around every transition between two
// segments: the last claudeBoundaryRecords conversational records of the
// earlier segment and the first of the later one, plus any non-conversational
// records in between.
func boundaryDropped(msgs []claudeCodeMessage, segs []claudeSegment) []bool {
	dropped := make([]bool, len(msgs))
	for k := 0; k+1 < len(segs); k++ {
		left, right := segs[k], segs[k+1]
		for i, n := left.last, 0; i >= left.first && n < claudeBoundaryRecords; i-- {
			dropped[i] = true
			if isConversational(&msgs[i]) {
				n++
			}
		}
		for i, n := right.first, 0; i <= right.last && n < claudeBoundaryRecords; i++ {
			dropped[i] = true
			if isConversational(&msgs[i]) {
				n++
			}
		}
	}
	return dropped
}

// claudeSegmentProvenance records where one persisted segment came from. Line
// numbers are 1-based lines of the transcript file.
type claudeSegmentProvenance struct {
	LineStart       int `json:"line_start"`
	LineEnd         int `json:"line_end"`
	Kept            int `json:"kept"`
	BoundaryDropped int `json:"boundary_dropped"`
}

// claudeOmitted counts records of the transcript that are not in this owner's
// view, by reason. It never names or locates the other workspaces.
type claudeOmitted struct {
	OtherWorkspace int `json:"other_workspace"`
	Unattributed   int `json:"unattributed"`
}

// claudeProvenance is the audit trail stored in a document's metadata whenever
// the transcript was not persisted whole.
type claudeProvenance struct {
	Transcript      string                    `json:"transcript"`
	BoundaryRecords int                       `json:"boundary_records"`
	Segments        []claudeSegmentProvenance `json:"segments"`
	Omitted         claudeOmitted             `json:"omitted"`
}

// claudeWholeSignature marks a plan that keeps the transcript whole. Such a
// document is replaced only when the transcript stops being whole. Its growth is
// followed by rendered length (see prepareOwnerPlan), so its content is
// deliberately not part of the signature.
const claudeWholeSignature = "whole"

// claudeOwnerPlan is what one workspace gets from one transcript. provenance
// is nil when the transcript was kept whole.
type claudeOwnerPlan struct {
	workspace  string
	msgs       []claudeCodeMessage
	parentID   string
	agentID    string
	provenance *claudeProvenance
	// signature identifies the shape of this owner's share (its segment line
	// ranges, with the transcript's still-open last segment left open), not its
	// length: a stored document is replaced when the shape changes, while mere
	// growth only extends a raw one and leaves a summary alone. Empty for whole, unsegmented plans of
	// the legacy modes.
	signature string
	ranges    [][2]int
	digests   []string
}

// planClaudeOwners splits a transcript into one plan per attributed owner,
// ordered by workspace hash. Segments that attribute to no registered
// workspace are dropped; a segment never reaches an owner it does not
// attribute to. Owners left with no conversational record are omitted.
func planClaudeOwners(sessionID string, msgs []claudeCodeMessage, attr *cwdAttributor) []claudeOwnerPlan {
	segs := segmentClaudeTranscript(msgs, attr)
	dropped := boundaryDropped(msgs, segs)

	plans := make(map[string]*claudeOwnerPlan)
	attributed, unattributed := 0, 0
	for _, seg := range segs {
		size := seg.last - seg.first + 1
		if seg.owner == "" {
			unattributed += size
			continue
		}
		attributed += size
		plan := plans[seg.owner]
		if plan == nil {
			plan = &claudeOwnerPlan{workspace: seg.owner, provenance: &claudeProvenance{
				Transcript:      sessionID + ".jsonl",
				BoundaryRecords: claudeBoundaryRecords,
			}}
			plans[seg.owner] = plan
		}
		sp := claudeSegmentProvenance{LineStart: msgs[seg.first].line, LineEnd: msgs[seg.last].line}
		for i := seg.first; i <= seg.last; i++ {
			if dropped[i] {
				sp.BoundaryDropped++
				continue
			}
			m := msgs[i]
			m.gapBefore = sp.Kept == 0 && len(plan.msgs) > 0
			plan.msgs = append(plan.msgs, m)
			sp.Kept++
		}
		plan.provenance.Segments = append(plan.provenance.Segments, sp)
		end := sp.LineEnd
		if seg.last == len(msgs)-1 {
			end = -1
		}
		plan.ranges = append(plan.ranges, [2]int{sp.LineStart, end})
		plan.digests = append(plan.digests, claudeSegmentDigest(msgs, seg.first, seg.last, dropped, end == -1))
	}

	out := make([]claudeOwnerPlan, 0, len(plans))
	for _, plan := range plans {
		plan.signature = claudePlanSignature(plan.ranges, plan.digests)
		own := 0
		for _, sp := range plan.provenance.Segments {
			own += sp.Kept + sp.BoundaryDropped
		}
		plan.provenance.Omitted = claudeOmitted{OtherWorkspace: attributed - own, Unattributed: unattributed}
		if len(plan.provenance.Segments) == 1 && plan.provenance.Segments[0].BoundaryDropped == 0 &&
			plan.provenance.Omitted == (claudeOmitted{}) {
			plan.provenance = nil
			plan.signature = claudeWholeSignature
		} else if !hasConversational(plan.msgs) {
			continue
		}
		out = append(out, *plan)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].workspace < out[j].workspace })
	return out
}

// claudeSegmentDigest hashes the content of the kept records of msgs[first..last].
// With firstOnly (the still-open last segment of a transcript) only the first
// kept record counts, so an ordinary append does not change the signature
// while a rewrite of the transcript in place does.
func claudeSegmentDigest(msgs []claudeCodeMessage, first, last int, dropped []bool, firstOnly bool) string {
	h := sha256.New()
	for i := first; i <= last; i++ {
		if dropped[i] {
			continue
		}
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00", msgs[i].Type, msgs[i].Timestamp, msgs[i].Cwd, msgs[i].Message.Role, msgs[i].Message.Content)
		if firstOnly {
			break
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func claudePlanSignature(ranges [][2]int, digests []string) string {
	h := sha256.New()
	fmt.Fprintf(h, "k=%d", claudeBoundaryRecords)
	for i, r := range ranges {
		fmt.Fprintf(h, ";%d-%d:%s", r[0], r[1], digests[i])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func hasConversational(msgs []claudeCodeMessage) bool {
	for i := range msgs {
		if isConversational(&msgs[i]) {
			return true
		}
	}
	return false
}
