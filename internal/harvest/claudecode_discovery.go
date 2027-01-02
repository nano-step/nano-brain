package harvest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
)

// ClaudeCodeDiscoveryHarvester re-discovers Claude projects leaf directories
// on every harvest cycle. Unlike the original startup-only construction, first
// sessions, newly registered workspaces, and new profile-manager instances can
// be picked up without restarting the daemon. The resolver is fixed at daemon
// startup, so YAML config edits still require restart.
type ClaudeCodeDiscoveryHarvester struct {
	db             *sql.DB
	logger         zerolog.Logger
	resolveBaseDir func() []string
	summarizer     SessionSummarizer
	exportCleanup  exportCleanup
	processed      *processedFiles
	chunksPerCycle int
}

// defaultChunksPerCycle paces the catch-up after an upgrade or a long pause.
// Once a cycle has inserted this many chunks, sessions that are already stored
// wait for the next one, so the backlog does not hold the harvest loop or bury
// fresh chunks in the embedding queue. For Claude, sessions not stored yet never
// wait; the session-file harvesters leave every remaining file.
const defaultChunksPerCycle = 2000

func (h *ClaudeCodeDiscoveryHarvester) WithExportCleanup(cleanup exportCleanup) *ClaudeCodeDiscoveryHarvester {
	h.exportCleanup = cleanup
	return h
}

// NewClaudeCodeDiscoveryHarvester constructs a dynamic multi-root Claude
// harvester. resolveBaseDirs is typically ClaudeCodeHarvesterConfig.
// SessionDirsResolved bound to the startup-loaded config.
func NewClaudeCodeDiscoveryHarvester(db *sql.DB, logger zerolog.Logger, resolveBaseDirs func() []string) *ClaudeCodeDiscoveryHarvester {
	return &ClaudeCodeDiscoveryHarvester{
		db:             db,
		logger:         logger.With().Str("component", "claudecode-discovery-harvester").Logger(),
		resolveBaseDir: resolveBaseDirs,
		processed:      newProcessedFiles(),
		chunksPerCycle: defaultChunksPerCycle,
	}
}

func (h *ClaudeCodeDiscoveryHarvester) setSummarizer(s SessionSummarizer) { h.summarizer = s }

// HarvestAll implements Harvester.
func (h *ClaudeCodeDiscoveryHarvester) HarvestAll(ctx context.Context, enqueuer ChunkEnqueuer) (harvested, skipped, errCount int) {
	if h.db == nil || h.resolveBaseDir == nil {
		return 0, 0, 0
	}

	baseDirs := existingClaudeBaseDirs(h.resolveBaseDir())
	if len(baseDirs) == 0 {
		return 0, 0, 0
	}

	q := sqlc.New(h.db)
	workspaces, err := q.ListWorkspaces(ctx)
	if err != nil {
		h.logger.Error().Err(err).Msg("claude discovery: failed to list workspaces")
		return 0, 0, 1
	}
	if len(workspaces) == 0 {
		return 0, 0, 0
	}
	sort.Slice(workspaces, func(i, j int) bool { return workspaces[i].Path < workspaces[j].Path })
	registered := make([]workspaceRef, 0, len(workspaces))
	for _, ws := range workspaces {
		registered = append(registered, workspaceRef{hash: ws.Hash, path: ws.Path})
	}
	attributor := newCwdAttributor(registered)
	h.processed.reset(registeredFingerprint(registered))

	bindings := discoverClaudeLeafBindings(baseDirs, workspaces)
	superseded := supersededClaudeCopies(bindings)
	chunkBudget := h.chunksPerCycle
	for _, binding := range bindings {
		if ctx.Err() != nil {
			return harvested, skipped, errCount
		}
		boundWorkspaces := make([]sqlc.Workspace, 0, len(binding.workspaces))
		for _, ws := range binding.workspaces {
			boundWorkspaces = append(boundWorkspaces, ws)
		}
		sort.Slice(boundWorkspaces, func(i, j int) bool { return boundWorkspaces[i].Path < boundWorkspaces[j].Path })
		ambiguousCwdLess := len(boundWorkspaces) > 1

		// One harvester per leaf: a transcript is read once and each record
		// goes to the registered workspace its cwd attributes to, which may be
		// a different workspace than the one that owns the leaf.
		primary := boundWorkspaces[0]
		leaf := NewClaudeCodeHarvesterWithWorkspacePath(h.db, h.logger, binding.leafDir, primary.Hash, primary.Path, ambiguousCwdLess).
			withAttribution(attributor, h.processed)
		leaf.setSummarizer(h.summarizer)
		leaf.exportCleanup = h.exportCleanup
		leaf.superseded = superseded
		leaf.chunkBudget = &chunkBudget
		harvestedN, skippedN, errN := leaf.HarvestAll(ctx, enqueuer)
		harvested += harvestedN
		skipped += skippedN
		errCount += errN
	}
	return harvested, skipped, errCount
}

// supersededClaudeCopies returns the transcripts that must not be harvested
// because another leaf holds a longer file for the same session or subagent.
// Both would be stored under one source path, so harvesting both makes them
// overwrite each other. Of equally long copies the first one is harvested.
func supersededClaudeCopies(bindings []*claudeLeafBinding) map[string]bool {
	leaves := make(map[string][]string)
	for _, binding := range bindings {
		// An unreadable leaf is reported when it is harvested.
		entries, _ := os.ReadDir(binding.leafDir)
		for _, e := range entries {
			if session, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok && !e.IsDir() {
				leaves[session] = append(leaves[session], binding.leafDir)
			}
		}
	}
	superseded := make(map[string]bool)
	for session, dirs := range leaves {
		if len(dirs) < 2 {
			continue
		}
		copies := make(map[string][]string) // by file name
		for _, dir := range dirs {
			main := filepath.Join(dir, session+".jsonl")
			children, _, _ := discoverClaudeSubagents(dir, session)
			for _, file := range append(children, main) {
				copies[filepath.Base(file)] = append(copies[filepath.Base(file)], file)
			}
		}
		for _, files := range copies {
			longest, longestSize := "", int64(-1)
			for _, file := range files {
				size := claudeCopySize(file)
				if longest != "" && size <= longestSize {
					superseded[file] = true
					continue
				}
				if longest != "" {
					superseded[longest] = true
				}
				longest, longestSize = file, size
			}
		}
	}
	return superseded
}

// claudeCopySize returns -1 for a copy that cannot be opened, so it never wins
// over one that can.
func claudeCopySize(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return -1
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return -1
	}
	return info.Size()
}

type claudeLeafBinding struct {
	leafDir    string
	leafInfo   os.FileInfo
	workspaces map[string]sqlc.Workspace
}

// discoverClaudeLeafBindings groups all registered workspaces that encode to
// the same physical leaf. The group size is needed before harvesting: modern
// transcripts can be attributed by cwd, but cwd-less transcripts are ambiguous
// when the group contains multiple distinct workspaces.
//
// Grouping is by filesystem identity, not spelling alone: on case-insensitive
// filesystems (default macOS APFS) two encoded leaf spellings that differ only
// in case stat the same physical directory but produce distinct canonical
// string keys (EvalSymlinks does not canonicalize case), so a string-key miss
// falls back to an os.SameFile scan before a new binding is created.
func discoverClaudeLeafBindings(baseDirs []string, workspaces []sqlc.Workspace) []*claudeLeafBinding {
	bindings := make(map[string]*claudeLeafBinding)
	var all []*claudeLeafBinding
	for _, baseDir := range baseDirs {
		for _, ws := range workspaces {
			for _, workspaceCandidate := range claudeWorkspacePathCandidates(ws.Path) {
				leafDir := filepath.Join(baseDir, EncodeClaudeProjectsDir(workspaceCandidate))
				info, statErr := os.Stat(leafDir)
				if statErr != nil || !info.IsDir() {
					continue
				}
				key := canonicalFilesystemPath(leafDir)
				binding, ok := bindings[key]
				if !ok {
					// Collision groups are small and leaf counts per base dir
					// are modest, so a linear identity scan only on string-key
					// miss is acceptable. At most one binding can ever match a
					// physical directory because this scan runs before every
					// binding creation, so the first match is the only match.
					for _, existing := range all {
						if os.SameFile(info, existing.leafInfo) {
							binding = existing
							ok = true
							break
						}
					}
				}
				if !ok {
					binding = &claudeLeafBinding{
						leafDir:    filepath.Clean(leafDir),
						leafInfo:   info,
						workspaces: make(map[string]sqlc.Workspace),
					}
					bindings[key] = binding
					all = append(all, binding)
				}
				binding.workspaces[ws.Hash] = ws
			}
		}
	}

	keys := make([]string, 0, len(bindings))
	for key := range bindings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]*claudeLeafBinding, 0, len(keys))
	for _, key := range keys {
		out = append(out, bindings[key])
	}
	return out
}

func claudeWorkspacePathCandidates(workspacePath string) []string {
	candidates := []string{workspacePath}
	canonical := canonicalFilesystemPath(workspacePath)
	if canonical != filepath.Clean(workspacePath) {
		candidates = append(candidates, canonical)
	}
	return candidates
}

func existingClaudeBaseDirs(candidates []string) []string {
	seen := make(map[string]struct{})
	var infos []os.FileInfo
	var out []string
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil || !info.IsDir() {
			continue
		}
		key := canonicalFilesystemPath(candidate)
		if _, dup := seen[key]; dup {
			continue
		}
		// Case-insensitive filesystems (default macOS APFS) stat the same
		// physical base dir through spellings that differ only in case; those
		// produce distinct canonical string keys, so dedupe by filesystem
		// identity too. Candidate lists are short, so a linear scan is fine.
		dup := false
		for _, prev := range infos {
			if os.SameFile(info, prev) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		seen[key] = struct{}{}
		infos = append(infos, info)
		out = append(out, filepath.Clean(candidate))
	}
	return out
}
