package harvest

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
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
		canonical := canonicalFilesystemPath(ws.path)
		if !filepath.IsAbs(canonical) {
			continue
		}
		key := strings.ToLower(canonical)
		a.roots[key] = append(a.roots[key], ws)
	}
	return a
}

// ownerOf returns the owning workspace hash for cwd, or "" for none. Relative
// cwds never attribute: they cannot be resolved against the daemon's own cwd.
func (a *cwdAttributor) ownerOf(cwd string) string {
	canonical := canonicalFilesystemPath(cwd)
	if !filepath.IsAbs(canonical) {
		return ""
	}
	if owner, ok := a.cache[canonical]; ok {
		return owner
	}
	owner := a.resolve(canonical)
	a.cache[canonical] = owner
	return owner
}

// resolve walks from the cwd up to the filesystem root. The first ancestor
// that is a registered root is the deepest containing root. A case-folded
// index hit is confirmed with sameFilesystemPath, so a case-variant spelling
// matches on a case-insensitive volume while two distinct directories that
// differ only in case on a case-sensitive one do not.
func (a *cwdAttributor) resolve(canonical string) string {
	for dir := canonical; ; {
		owner, ambiguous := "", false
		// An ancestor of a deleted cwd is only resolvable once the missing
		// leaf is gone, so each ancestor is canonicalized on its own.
		for _, ws := range a.roots[strings.ToLower(canonicalFilesystemPath(dir))] {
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
// processed, keyed by path with size and mtime, so the next cycle does not
// re-parse them. It lives as long as the discovery harvester; a restart
// re-parses once. A nil receiver remembers nothing.
type claudeProcessedFiles struct {
	mu    sync.Mutex
	stamp map[string]string
}

func newClaudeProcessedFiles() *claudeProcessedFiles {
	return &claudeProcessedFiles{stamp: make(map[string]string)}
}

func claudeFileStamp(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano()), true
}

func (p *claudeProcessedFiles) unchanged(path string) bool {
	if p == nil {
		return false
	}
	now, ok := claudeFileStamp(path)
	p.mu.Lock()
	defer p.mu.Unlock()
	return ok && p.stamp[path] == now
}

func (p *claudeProcessedFiles) record(path string) {
	if p == nil {
		return
	}
	if now, ok := claudeFileStamp(path); ok {
		p.mu.Lock()
		p.stamp[path] = now
		p.mu.Unlock()
	}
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

// claudeOwnerPlan is what one workspace gets from one transcript. provenance
// is nil when the transcript was kept whole.
type claudeOwnerPlan struct {
	workspace  string
	msgs       []claudeCodeMessage
	provenance *claudeProvenance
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
	}

	out := make([]claudeOwnerPlan, 0, len(plans))
	for _, plan := range plans {
		own := 0
		for _, sp := range plan.provenance.Segments {
			own += sp.Kept + sp.BoundaryDropped
		}
		plan.provenance.Omitted = claudeOmitted{OtherWorkspace: attributed - own, Unattributed: unattributed}
		if len(plan.provenance.Segments) == 1 && plan.provenance.Segments[0].BoundaryDropped == 0 &&
			plan.provenance.Omitted == (claudeOmitted{}) {
			plan.provenance = nil
		} else if !hasConversational(plan.msgs) {
			continue
		}
		out = append(out, *plan)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].workspace < out[j].workspace })
	return out
}

func hasConversational(msgs []claudeCodeMessage) bool {
	for i := range msgs {
		if isConversational(&msgs[i]) {
			return true
		}
	}
	return false
}
