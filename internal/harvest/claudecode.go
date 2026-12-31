package harvest

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/nano-brain/nano-brain/internal/chunk"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
	"github.com/sqlc-dev/pqtype"
	"golang.org/x/text/unicode/norm"
)

// harvestResult indicates the outcome of a single claudecode session harvest.
type harvestResult int

const (
	harvestSkipped  harvestResult = iota // unchanged, skipped
	harvestSummary                       // summary-first success
	harvestFallback                      // raw fallback (summarizer nil, errored, or DB upsert failed)
)

// ClaudeCodeHarvester ingests Claude Code JSONL session files into the document store.
type ClaudeCodeHarvester struct {
	db                   *sql.DB
	logger               zerolog.Logger
	sessionDir           string
	workspace            string
	workspacePath        string
	failClosedWithoutCwd bool
	attributor           *cwdAttributor
	processed            *claudeProcessedFiles
	superseded           map[string]bool // files that lose to a longer copy of their session
	chunkBudget          *int            // chunks this cycle may still insert; nil means no limit
	summarizer           SessionSummarizer
	exportCleanup        exportCleanup
}

type exportCleanup interface {
	QueueInTx(context.Context, *sql.Tx, string, string, string) error
}

// harvestTally counts what one transcript produced across its owners.
type harvestTally struct {
	summary, fallback, skipped int
}

// WorkspaceHash returns the workspace hash this harvester was created for.
func (h *ClaudeCodeHarvester) WorkspaceHash() string { return h.workspace }

func (h *ClaudeCodeHarvester) setSummarizer(s SessionSummarizer) { h.summarizer = s }

func (h *ClaudeCodeHarvester) WithSummarizer(s SessionSummarizer) *ClaudeCodeHarvester {
	h.summarizer = s
	return h
}

// NewClaudeCodeHarvester creates a new Claude Code session harvester.
func NewClaudeCodeHarvester(db *sql.DB, logger zerolog.Logger, sessionDir, workspace string) *ClaudeCodeHarvester {
	return &ClaudeCodeHarvester{
		db:         db,
		logger:     logger.With().Str("component", "claudecode-harvester").Logger(),
		sessionDir: sessionDir,
		workspace:  workspace,
	}
}

// NewClaudeCodeHarvesterWithWorkspacePath creates a harvester bound to a
// registered workspace root. The path is used as a fail-closed guard for
// modern transcripts that carry cwd, mitigating non-injective encoded leaf
// collisions when multiple projects roots are scanned. Unless withAttribution
// supplies the full registered set, cwds attribute against this workspace only,
// so a nested registered workspace is unknown to it; discovery always supplies
// the set. failClosedWithoutCwd
// is set when multiple registered workspaces encode to the same leaf; in that
// case a cwd-less transcript is ambiguous and is skipped rather than exposed
// to every colliding workspace.
func NewClaudeCodeHarvesterWithWorkspacePath(db *sql.DB, logger zerolog.Logger, sessionDir, workspace, workspacePath string, failClosedWithoutCwd bool) *ClaudeCodeHarvester {
	h := NewClaudeCodeHarvester(db, logger, sessionDir, workspace)
	h.workspacePath = workspacePath
	h.failClosedWithoutCwd = failClosedWithoutCwd
	return h
}

// withAttribution lets a path-bound harvester attribute transcript cwds to any
// of the registered workspaces, not only its own, and remember transcripts it
// has fully processed so unchanged files are not re-parsed every cycle.
func (h *ClaudeCodeHarvester) withAttribution(attributor *cwdAttributor, processed *claudeProcessedFiles) *ClaudeCodeHarvester {
	h.attributor = attributor
	h.processed = processed
	return h
}

// EncodeClaudeProjectsDir converts a workspace path into Claude Code's
// projects leaf name. Claude Code replaces every non-alphanumeric UTF-16
// code unit with a dash; this encoding is not injective (path separators,
// punctuation, and literal dashes collapse), so callers binding a workspace
// must validate transcript cwd when it is available.
//
// Claude Code NFC-normalizes the resolved cwd before slugifying, so the
// input is NFC-normalized here first — before UTF-16 encoding and before
// the long-path hash input is fixed. macOS Finder-created accented or
// Japanese paths are often NFD; without normalization, canonically
// equivalent spellings ("/x/é" vs "/x/e\u0301") would encode to different
// leaf names and such workspaces would silently never harvest.
func EncodeClaudeProjectsDir(workspacePath string) string {
	workspacePath = norm.NFC.String(workspacePath)
	units := utf16.Encode([]rune(workspacePath))
	var b strings.Builder
	b.Grow(len(units) + 12)
	for _, u := range units {
		if u == '-' || (u >= '0' && u <= '9') || (u >= 'A' && u <= 'Z') || (u >= 'a' && u <= 'z') {
			b.WriteByte(byte(u))
		} else {
			b.WriteByte('-')
		}
	}
	encoded := b.String()
	if len(units) <= 200 {
		return encoded
	}
	return encoded[:200] + "-" + claudePathHashBase36(units)
}

// claudePathHashBase36 mirrors Claude Code's Java-style string hash over
// UTF-16 code units, rendered unsigned-base36 after Math.abs.
func claudePathHashBase36(units []uint16) string {
	var h int32
	for _, u := range units {
		h = (h << 5) - h + int32(u)
	}
	var magnitude uint64
	if h < 0 {
		magnitude = uint64(-int64(h))
	} else {
		magnitude = uint64(h)
	}
	return strconv.FormatUint(magnitude, 36)
}

// HarvestAll scans the session directory and ingests all JSONL sessions.
// Returns counts of harvested, skipped, and errored sessions.
func (h *ClaudeCodeHarvester) HarvestAll(ctx context.Context, enqueuer ChunkEnqueuer) (harvested, skipped, errCount int) {
	if _, err := os.Stat(h.sessionDir); os.IsNotExist(err) {
		h.logger.Debug().Str("dir", h.sessionDir).Msg("session directory does not exist, skipping")
		return 0, 0, 0
	}

	entries, err := os.ReadDir(h.sessionDir)
	if err != nil {
		h.logger.Error().Err(err).Str("dir", h.sessionDir).Msg("failed to read session directory")
		return 0, 0, 1
	}

	var (
		summarySuccess  int
		summaryFallback int
	)

	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		filePath := filepath.Join(h.sessionDir, e.Name())
		tally, err := h.harvestSession(ctx, filePath, enqueuer)
		summarySuccess += tally.summary
		summaryFallback += tally.fallback
		skipped += tally.skipped
		if err != nil {
			h.logger.Error().Err(err).Str("file", filePath).Msg("failed to harvest session")
			errCount++
		}
		children, truncated, err := discoverClaudeSubagents(h.sessionDir, strings.TrimSuffix(e.Name(), ".jsonl"))
		if err != nil {
			h.logger.Error().Err(err).Str("file", filePath).Msg("failed to discover subagents")
			errCount++
			continue
		}
		if truncated {
			h.logger.Warn().Str("file", filePath).Msg("subagent scan limit reached")
		}
		for _, child := range children {
			if ctx.Err() != nil {
				break
			}
			tally, err := h.harvestClaudeTranscript(ctx, child, filePath, enqueuer)
			summarySuccess += tally.summary
			summaryFallback += tally.fallback
			skipped += tally.skipped
			if err != nil {
				h.logger.Error().Err(err).Str("file", child).Msg("failed to harvest subagent")
				errCount++
			}
		}
	}

	harvested = summarySuccess + summaryFallback
	h.logger.Info().
		Str("source", "claudecode").
		Int("summary_success", summarySuccess).
		Int("summary_fallback", summaryFallback).
		Int("skipped", skipped).
		Int("errors", errCount).
		Msg("harvest cycle complete")
	return
}

func (h *ClaudeCodeHarvester) harvestSession(ctx context.Context, sessionFile string, enqueuer ChunkEnqueuer) (harvestTally, error) {
	return h.harvestClaudeTranscript(ctx, sessionFile, "", enqueuer)
}

func (h *ClaudeCodeHarvester) harvestClaudeTranscript(ctx context.Context, sessionFile, parentFile string, enqueuer ChunkEnqueuer) (harvestTally, error) {
	// A file name is not guaranteed to be valid UTF-8. sessionFile stays raw
	// for opening the file; the id used for the source path, title and
	// metadata is sanitized once here so the lookup and the write agree.
	sessionID := sanitizeID(strings.TrimSuffix(filepath.Base(sessionFile), ".jsonl"))
	parentID, agentID := "", ""
	if parentFile != "" {
		if h.workspacePath == "" {
			return harvestTally{skipped: 1}, nil
		}
		parentID = sanitizeID(strings.TrimSuffix(filepath.Base(parentFile), ".jsonl"))
		agentID = sessionID
		sessionID = parentID + "/subagent/" + agentID
	}
	sourcePath := "summary://claude/" + sessionID
	if h.superseded[sessionFile] {
		return harvestTally{skipped: 1}, nil
	}

	// The presence check that decides whether a file needs any work is
	// answerable without reading it, so it runs before the parse. A
	// path-bound harvester cannot know the owners before parsing, so it
	// skips unchanged files it has already fully processed instead.
	if h.workspacePath == "" {
		skip, err := h.sessionAlreadyHarvested(ctx, h.workspace, sessionID, sourcePath)
		if err != nil {
			return harvestTally{}, err
		}
		if skip {
			return harvestTally{skipped: 1}, nil
		}
	}
	// A subagent is remembered under its own stamp, or under both stamps when
	// its parent had a say in the outcome.
	source := claudeSourceOf(sessionFile)
	stamp := claudeFileStamp(sessionFile)
	stampWithParent := stamp + "/" + claudeFileStamp(parentFile)
	if h.workspacePath != "" {
		owners, ok := h.processed.unchanged(sessionFile, stamp)
		if !ok && parentFile != "" {
			owners, ok = h.processed.unchanged(sessionFile, stampWithParent)
		}
		if ok {
			if tally, done, err := h.skipIfOwnersPresent(ctx, owners, sessionID, sourcePath); err != nil || done {
				return tally, err
			}
		}
	}

	if h.chunkBudget != nil && *h.chunkBudget <= 0 {
		var stored bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM documents WHERE source_path = $1)`, sourcePath).Scan(&stored); err != nil {
			return harvestTally{}, fmt.Errorf("lookup stored session: %w", err)
		}
		if stored {
			return harvestTally{skipped: 1}, nil
		}
	}

	msgs, parseErr := parseClaudeTranscript(sessionFile)
	if parseErr != nil {
		return harvestTally{}, fmt.Errorf("parse JSONL: %w", parseErr)
	}
	hasPlaceholder := false
	for _, msg := range msgs {
		if msg.malformed {
			hasPlaceholder = true
			h.logger.Warn().Str("file", sessionFile).Int("line", msg.line).Msg("malformed transcript line becomes an unattributed boundary")
		}
	}

	if len(msgs) == 0 {
		return harvestTally{skipped: 1}, nil
	}
	cacheable := true
	var parent []claudeCodeMessage
	parentUnreadable := false
	if parentFile != "" && needsClaudeParent(msgs) {
		stamp = stampWithParent
		var err error
		if parent, err = parseClaudeParentStrict(parentFile); err != nil {
			h.logger.Warn().Err(err).Str("file", parentFile).Msg("cannot attribute cwd-less subagent records from parent")
			// The same bytes fail the same way, so the outcome holds until
			// either file changes, unless the file system itself failed.
			var pathErr *os.PathError
			cacheable = !errors.As(err, &pathErr)
			parent, parentUnreadable = nil, true
		}
		msgs = h.inheritClaudeParentCwds(msgs, parent)
	}
	plans, undecided := h.planOwners(sessionID, msgs)
	if undecided {
		// Ownership cannot be decided (every line malformed, or a placeholder
		// may have eaten the only cwd): write nothing, delete nothing, and do
		// not parse this version of the file again.
		if cacheable && h.workspacePath != "" {
			h.processed.record(sessionFile, stamp, nil)
		}
		return harvestTally{skipped: 1}, nil
	}
	for i := range plans {
		plans[i].parentID, plans[i].agentID = parentID, agentID
	}
	existing, err := h.sessionDocs(ctx, sourcePath)
	if err != nil {
		return harvestTally{}, err
	}
	attr := h.cwdOwners()
	if h.workspacePath != "" {
		for _, doc := range existing {
			doc.compareSource(source, attr, parentUnreadable)
		}
	}

	// Reconcile in two phases. Preparing runs every LLM call and decides, per
	// owner, what to write, without touching the store. Committing then runs every
	// database change of the reconciliation in ONE transaction: the owners'
	// documents and chunks (replaced in place, the upsert keeps the document id),
	// the deletion of owners that no longer own
	// any record. A failure anywhere rolls all of it back, so the previous state
	// is exactly as it was and the next cycle retries. Disk side effects run only
	// after the commit.
	writes := make([]ownerWrite, 0, len(plans))
	planned := make(map[string]bool, len(plans))
	for _, plan := range plans {
		planned[plan.workspace] = true
		doc := existing[plan.workspace]
		if doc != nil && doc.keep {
			writes = append(writes, ownerWrite{res: harvestSkipped})
			continue
		}
		w, err := h.prepareOwnerPlan(ctx, sessionID, sourcePath, plan, doc)
		if err != nil {
			return harvestTally{}, err
		}
		if h.workspacePath != "" {
			src := source.withCwds(plan, parent, attr)
			// A parent can visit new directories without changing the text.
			if w.apply != nil || doc.source.File != src.File || parent != nil && !slices.Equal(doc.source.Cwds, src.Cwds) {
				w.workspace, w.source = plan.workspace, src
			}
		}
		writes = append(writes, w)
	}
	var obsolete []*claudeSessionDoc
	// A workspace that holds a segmented document of this transcript but no
	// longer owns any record of it (a nested workspace registered since, or a
	// later boundary swallowed its share) must not keep that document.
	for workspace, doc := range existing {
		// A placeholder means part of the transcript is unreadable, so an empty
		// plan can never prove an owner lost its share: delete nothing.
		if !hasPlaceholder && !planned[workspace] && !doc.keep && doc.signature != "" && h.workspacePath != "" {
			doc.workspace = workspace
			obsolete = append(obsolete, doc)
		}
	}
	if err := h.commitReconciliation(ctx, sessionID, sourcePath, writes, obsolete, enqueuer); err != nil {
		return harvestTally{}, err
	}

	var tally harvestTally
	for _, w := range writes {
		switch w.res {
		case harvestSummary:
			tally.summary++
		case harvestFallback:
			tally.fallback++
		case harvestSkipped:
			tally.skipped++
		}
	}
	if len(plans) == 0 {
		tally.skipped++
	}
	owners := make([]string, 0, len(plans))
	for _, plan := range plans {
		owners = append(owners, plan.workspace)
	}
	if cacheable {
		h.processed.record(sessionFile, stamp, owners)
	}
	return tally, nil
}

// ownerWrite is one owner's prepared share of a reconciliation. apply is nil
// when there is nothing to write because the stored document is current. source,
// when set, is recorded in the document's metadata.
type ownerWrite struct {
	res       harvestResult
	doc       *claudeSessionDoc
	content   string
	workspace string
	source    *claudeSource
	apply     func(ctx context.Context, tx *sql.Tx) (after func(), chunkIDs []uuid.UUID, err error)
}

// summaryPreparer produces the summary before storing it in the caller's transaction.
type summaryPreparer interface {
	PrepareSummary(ctx context.Context, content string, meta SummaryMeta) (string, error)
	PersistPreparedInTx(ctx context.Context, tx *sql.Tx, summary string, meta SummaryMeta) (func(), error)
}

// commitReconciliation runs the database part of a reconciliation in one
// transaction and the disk side effects after it.
func (h *ClaudeCodeHarvester) commitReconciliation(ctx context.Context, sessionID, sourcePath string, writes []ownerWrite, obsolete []*claudeSessionDoc, enqueuer ChunkEnqueuer) error {
	pending := false
	for _, w := range writes {
		pending = pending || w.apply != nil || w.source != nil
	}
	if !pending && len(obsolete) == 0 {
		return nil
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reconcile tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	owners := make(map[string]bool)
	for _, w := range writes {
		if w.apply != nil || w.source != nil {
			owners[w.workspace] = true
		}
	}
	for _, doc := range obsolete {
		owners[doc.workspace] = true
	}
	orderedOwners := make([]string, 0, len(owners))
	for owner := range owners {
		orderedOwners = append(orderedOwners, owner)
	}
	sort.Strings(orderedOwners)
	for _, owner := range orderedOwners {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext('summary-export-workspace'))`, owner); err != nil {
			return fmt.Errorf("lock workspace exports: %w", err)
		}
	}
	for _, owner := range orderedOwners {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, owner, sessionID); err != nil {
			return fmt.Errorf("lock session export: %w", err)
		}
	}

	var afters []func()
	var chunkIDs []uuid.UUID
	var stale []*claudeSessionDoc // documents whose export the commit leaves behind
	for _, w := range writes {
		if w.apply != nil {
			if w.doc != nil && w.doc.content != w.content {
				stale = append(stale, w.doc)
			}
			after, ids, err := w.apply(ctx, tx)
			if err != nil {
				return err
			}
			if after != nil {
				afters = append(afters, after)
			}
			chunkIDs = append(chunkIDs, ids...)
		}
		if w.source != nil {
			meta, err := json.Marshal(map[string]any{claudeSourceKey: w.source})
			if err != nil {
				return fmt.Errorf("encode session document source: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE documents SET metadata = COALESCE(metadata, '{}') || $1::jsonb WHERE source_path = $2 AND workspace_hash = $3`, meta, sourcePath, w.workspace); err != nil {
				return fmt.Errorf("record session document source: %w", err)
			}
		}
	}
	for _, doc := range obsolete {
		stale = append(stale, doc)
		if _, err := sqlc.New(tx).DeleteDocumentByIDAndWorkspace(ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{ID: doc.id, WorkspaceHash: doc.workspace}); err != nil {
			return fmt.Errorf("remove obsolete session document: %w", err)
		}
		h.logger.Info().Str("session", sessionID).Str("workspace", doc.workspace).Msg("removed session document that no longer owns any record")
	}
	if h.exportCleanup != nil {
		for _, doc := range stale {
			if err := h.exportCleanup.QueueInTx(ctx, tx, doc.workspace, sessionID, doc.content); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reconcile tx: %w", err)
	}
	// Disk side effects run only after the commit.
	if h.exportCleanup == nil {
		h.removeExports(ctx, sessionID, stale)
	}
	for _, after := range afters {
		after()
	}
	if h.chunkBudget != nil {
		*h.chunkBudget -= len(chunkIDs)
	}
	h.enqueueChunks(sessionID, chunkIDs, enqueuer)
	return nil
}

// claudeSessionDoc is a stored document of one transcript in one workspace.
type claudeSessionDoc struct {
	id        uuid.UUID
	workspace string
	content   string
	signature string
	raw       bool // stored as rendered, not as an LLM summary
	source    claudeSource

	// Set by compareSource. keep means the transcript at hand cannot improve on
	// the document, so it is neither rewritten nor deleted.
	keep     bool
	disowned bool
}

// claudeSource says which file a document was written from. It is stored in the
// document's metadata, so it survives a restart and the loss of the file.
type claudeSource struct {
	File string   `json:"file"` // hash of the path
	Size int64    `json:"size"`
	Cwds []string `json:"cwds"` // of the document's records and of the parent they may inherit from
}

const claudeSourceKey = "source_file"

// claudeSourceOf is taken before the transcript is parsed, so Size never counts
// records the document does not have.
func claudeSourceOf(path string) claudeSource {
	sum := sha256.Sum256([]byte(path))
	source := claudeSource{File: hex.EncodeToString(sum[:8])}
	if info, err := os.Stat(path); err == nil {
		source.Size = info.Size()
	}
	return source
}

// withCwds adds the plan's cwds, and those of the parent that belong to the
// plan's workspace: inherited records rest on all of them, not only on one.
func (s claudeSource) withCwds(plan claudeOwnerPlan, parent []claudeCodeMessage, attr *cwdAttributor) *claudeSource {
	s.Cwds = []string{}
	for _, msgs := range [][]claudeCodeMessage{plan.msgs, parent} {
		for i := range msgs {
			cwd := sanitizeText(msgs[i].Cwd)
			if cwd != "" && !slices.Contains(s.Cwds, cwd) && attr.ownerOf(cwd) == plan.workspace {
				s.Cwds = append(s.Cwds, cwd)
			}
		}
	}
	return &s
}

// compareSource relates a stored document to the transcript about to be
// reconciled. A shorter transcript in another file is an older copy of the
// session: it cannot prove that the document's owner lost anything, so the
// document stays as it is. The same file getting shorter is a rewrite and
// reconciles. So does a document holding records of a directory its workspace no
// longer owns, whichever copy is left: isolation wins over keeping text.
//
// Without its parent a subagent cannot improve on a document either: planning
// would shrink what an earlier cycle attributed with it. That holds only while
// the record proves that the owner did not change.
func (d *claudeSessionDoc) compareSource(source claudeSource, attr *cwdAttributor, parentUnreadable bool) {
	d.disowned = slices.ContainsFunc(d.source.Cwds, func(cwd string) bool { return attr.ownerOf(cwd) != d.workspace })
	shorterCopy := d.source.File != source.File && d.source.Size > source.Size
	d.keep = d.source.File != "" && !d.disowned && (shorterCopy || parentUnreadable)
}

const claudeSignatureTagPrefix = "harvest-sig:"

// claudeRawTag marks a document that holds the rendered transcript itself.
const claudeRawTag = "fallback"

func claudeSignatureTag(signature string) string { return claudeSignatureTagPrefix + signature }

// sessionDocs lists the documents stored for a transcript, by workspace.
func (h *ClaudeCodeHarvester) sessionDocs(ctx context.Context, sourcePath string) (map[string]*claudeSessionDoc, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, workspace_hash, content, tags, metadata->$2 FROM document_views WHERE source_path = $1`, sourcePath, claudeSourceKey)
	if err != nil {
		return nil, fmt.Errorf("list session documents: %w", err)
	}
	defer rows.Close()
	docs := make(map[string]*claudeSessionDoc)
	for rows.Next() {
		var (
			doc       claudeSessionDoc
			workspace string
			tags      []string
			source    []byte
		)
		if err := rows.Scan(&doc.id, &workspace, &doc.content, pq.Array(&tags), &source); err != nil {
			return nil, fmt.Errorf("scan session document: %w", err)
		}
		if source != nil {
			if err := json.Unmarshal(source, &doc.source); err != nil {
				return nil, fmt.Errorf("decode session document source: %w", err)
			}
		}
		for _, tag := range tags {
			if sig, ok := strings.CutPrefix(tag, claudeSignatureTagPrefix); ok {
				doc.signature = sig
			}
			doc.raw = doc.raw || tag == claudeRawTag
		}
		doc.workspace = workspace
		docs[workspace] = &doc
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list session documents: %w", err)
	}
	return docs, nil
}

// upToDate reports whether a stored document already reflects the plan. A
// document without a signature predates segmentation and was stored whole, so
// it stands for a plan that is still whole, and only for that.
func (d *claudeSessionDoc) upToDate(plan claudeOwnerPlan) bool {
	switch plan.signature {
	case "":
		return true
	case claudeWholeSignature:
		return d.signature == "" || d.signature == claudeWholeSignature
	}
	return d.signature == plan.signature
}

// exportRemover is the optional summarizer capability that deletes the disk
// exports of a stored document. Removal is best effort: the summarizer logs a
// warning naming each file it could not remove (durable cleanup is #783).
type exportRemover interface {
	RemoveSummaryFromDisk(ctx context.Context, content string, meta SummaryMeta)
}

// removeExports tries to delete the exports of documents that a committed
// reconciliation replaced or removed. It never fails the harvest.
func (h *ClaudeCodeHarvester) removeExports(ctx context.Context, sessionID string, docs []*claudeSessionDoc) {
	rm, ok := h.summarizer.(exportRemover)
	if !ok {
		return
	}
	for _, doc := range docs {
		rm.RemoveSummaryFromDisk(ctx, doc.content, sanitizeSummaryMeta(SummaryMeta{
			Source:        "claude",
			SessionID:     sessionID,
			Title:         "Claude Code Session " + sessionID,
			WorkspaceHash: doc.workspace,
		}))
	}
}

// skipIfOwnersPresent is the cheap path for an unchanged transcript: when every
// workspace it was persisted to still has its document the file is skipped
// without a parse. A missing document (a workspace reset) sends it through the
// full path again.
func (h *ClaudeCodeHarvester) skipIfOwnersPresent(ctx context.Context, owners []string, sessionID, sourcePath string) (harvestTally, bool, error) {
	var tally harvestTally
	for _, owner := range owners {
		skip, err := h.sessionAlreadyHarvested(ctx, owner, sessionID, sourcePath)
		if err != nil {
			return harvestTally{}, true, err
		}
		if !skip {
			return harvestTally{}, false, nil
		}
		tally.skipped++
	}
	if len(owners) == 0 {
		tally.skipped = 1
	}
	return tally, true, nil
}

// cwdOwners returns the attributor of a path-bound harvester. Without the full
// registered set, cwds attribute against the bound workspace only.
func (h *ClaudeCodeHarvester) cwdOwners() *cwdAttributor {
	if h.attributor != nil {
		return h.attributor
	}
	return newCwdAttributor([]claudeWorkspaceRef{{hash: h.workspace, path: h.workspacePath}})
}

// planOwners decides which workspaces get which records of a transcript.
// Without a bound workspace path the whole transcript belongs to the one
// workspace. A transcript with no cwd at all belongs to the bound workspace
// unless several workspaces share the leaf, in which case it is dropped.
// Otherwise every record is attributed through its cwd (see
// planClaudeOwners); a record is persisted only to the workspace it
// attributes to.
func (h *ClaudeCodeHarvester) planOwners(sessionID string, msgs []claudeCodeMessage) ([]claudeOwnerPlan, bool) {
	var real []claudeCodeMessage
	hasPlaceholder := false
	for _, m := range msgs {
		if m.malformed {
			hasPlaceholder = true
			continue
		}
		real = append(real, m)
	}
	if len(real) == 0 {
		return nil, true
	}
	whole := []claudeOwnerPlan{{workspace: h.workspace, msgs: real}}
	if h.workspacePath == "" {
		return whole, false
	}
	hasCwd := false
	for i := range real {
		if real[i].Cwd != "" {
			hasCwd = true
			break
		}
	}
	if !hasCwd {
		if hasPlaceholder {
			h.logger.Warn().
				Str("session", sessionID).
				Msg("skipping session: malformed transcript lines and no record carries a cwd")
			return nil, true
		}
		if h.failClosedWithoutCwd {
			h.logger.Warn().
				Str("session", sessionID).
				Msg("skipping cwd-less session in ambiguous encoded workspace leaf")
			return nil, false
		}
		return whole, false
	}

	plans := planClaudeOwners(sessionID, msgs, h.cwdOwners())
	kept := 0
	for _, plan := range plans {
		kept += len(plan.msgs)
	}
	event := h.logger.Debug()
	if len(plans) != 1 || kept != len(msgs) {
		event = h.logger.Info()
	}
	event.
		Str("session", sessionID).
		Int("records", len(msgs)).
		Int("owners", len(plans)).
		Int("records_kept", kept).
		Int("records_dropped", len(msgs)-kept).
		Msg("attributed transcript records by cwd")
	return plans, false
}

// sessionAlreadyHarvested reports whether a summary document already exists
// for the session in the workspace.
func (h *ClaudeCodeHarvester) sessionAlreadyHarvested(ctx context.Context, workspace, sessionID, sourcePath string) (bool, error) {
	// Opportunistically backfill disk: if this summary was created before
	// write_to_disk was enabled, the file may be absent. The type assertion
	// keeps the SessionSummarizer interface stable — mocks and other
	// implementations that do not support disk backfill are unaffected.
	dw, backfills := h.summarizer.(interface {
		EnsureSummaryOnDisk(context.Context, string, SummaryMeta)
	})
	if !backfills {
		// Runs for every stored session every cycle, so it leaves the text alone.
		var stored bool
		err := h.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM documents WHERE source_path = $1 AND workspace_hash = $2 AND content_hash <> '')`, sourcePath, workspace).Scan(&stored)
		if err != nil {
			return true, fmt.Errorf("lookup existing summary: %w", err)
		}
		return stored, nil
	}
	existing, err := sqlc.New(h.db).GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    sourcePath,
		WorkspaceHash: workspace,
	})
	// A non-"no rows" DB error (e.g. a connection blip) must NOT fall through to
	// re-summarization — that would burn an LLM call on every session every cycle
	// during an outage. Skip this session for now; the next cycle retries.
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return true, fmt.Errorf("lookup existing summary: %w", err)
	}
	// Presence-based dedup (mirrors OpenCodeSQLiteHarvester): once a session
	// has been summarized, skip it — don't re-run the LLM every cycle.
	if err != nil || existing.ContentHash == "" {
		return false, nil
	}
	dw.EnsureSummaryOnDisk(ctx, existing.Content, sanitizeSummaryMeta(SummaryMeta{
		Source:        "claude",
		SessionID:     sessionID,
		Title:         "Claude Code Session " + sessionID,
		CreatedAt:     existing.CreatedAt,
		WorkspaceHash: workspace,
	}))
	return true, nil
}

// prepareOwnerPlan decides what one owner's share of a transcript needs and
// runs the LLM call when there is one, without writing to the store. The
// returned write is applied by commitReconciliation inside its transaction.
func (h *ClaudeCodeHarvester) prepareOwnerPlan(ctx context.Context, sessionID, sourcePath string, plan claudeOwnerPlan, doc *claudeSessionDoc) (ownerWrite, error) {
	msgs := plan.msgs
	md := renderClaudeCodeMarkdown(sessionID, msgs)
	// A stale document (ownership of this transcript's records changed since it
	// was written: a later boundary, a returning owner, a newly registered
	// nested workspace, a rewritten transcript) is replaced in place. A current
	// raw one follows its transcript, but only forward: another profile can hold
	// a shorter copy of the session. A summary is left as it is, since
	// refreshing it would cost an LLM call per append.
	grown := false
	if doc != nil && !doc.disowned && doc.upToDate(plan) {
		grown = doc.raw && len(md) > len(doc.content)
		if !grown {
			skip, err := h.sessionAlreadyHarvested(ctx, plan.workspace, sessionID, sourcePath)
			if err != nil || skip {
				return ownerWrite{res: harvestSkipped}, err
			}
		}
	}

	sum := sha256.Sum256([]byte(md))
	contentHash := hex.EncodeToString(sum[:])

	// Find createdAt from the first message that actually carries a timestamp.
	// Leading records (type=="mode", "file-history-snapshot", etc.) have no
	// timestamp, so msgs[0].Timestamp is always "" and yielded a zero time.
	var createdAt time.Time
	for _, m := range msgs {
		if m.Timestamp != "" {
			if t, parseErr := time.Parse(time.RFC3339, m.Timestamp); parseErr == nil {
				createdAt = t
				break
			}
		}
	}

	title := "Claude Code Session " + sessionID

	var branch string
	for _, m := range msgs {
		if m.GitBranch != "" {
			branch = m.GitBranch
			break
		}
	}
	ticketTags := sessionTicketTags(md, branch)
	if plan.parentID != "" {
		ticketTags = append(ticketTags, "parent-session:"+plan.parentID, "agent:"+plan.agentID)
	}
	if plan.signature != "" {
		ticketTags = append(ticketTags, claudeSignatureTag(plan.signature))
	}

	if plan.provenance != nil {
		h.logger.Info().
			Str("session", sessionID).
			Str("workspace", plan.workspace).
			Int("segments", len(plan.provenance.Segments)).
			Int("omitted_other_workspace", plan.provenance.Omitted.OtherWorkspace).
			Int("omitted_unattributed", plan.provenance.Omitted.Unattributed).
			Msg("persisting segmented transcript")
	}

	rawWrite := func(res harvestResult) ownerWrite {
		return ownerWrite{res: res, doc: doc, content: md, workspace: plan.workspace, apply: func(ctx context.Context, tx *sql.Tx) (func(), []uuid.UUID, error) {
			ids, err := h.writeRawFallbackTx(ctx, tx, plan, sessionID, md, contentHash, title, sourcePath, ticketTags)
			if err != nil {
				return nil, nil, fmt.Errorf("raw fallback failed: %w", err)
			}
			return nil, ids, nil
		}}
	}

	if h.summarizer == nil || plan.parentID != "" || grown {
		return rawWrite(harvestFallback), nil
	}
	smeta := sanitizeSummaryMeta(SummaryMeta{
		Source:        "claude",
		SessionID:     sessionID,
		Title:         title,
		CreatedAt:     createdAt,
		Branch:        branch,
		Tags:          ticketTags,
		WorkspaceHash: plan.workspace,
	})
	if p, ok := h.summarizer.(summaryPreparer); ok {
		summary, err := p.PrepareSummary(ctx, md, smeta)
		if err != nil {
			h.logger.Warn().Err(err).Str("session", sessionID).Msg("summarization failed, falling back to raw")
			return rawWrite(harvestFallback), nil
		}
		// A provider can return text PostgreSQL refuses (an embedded NUL). Clean
		// it here, as the raw writer does, so one unstorable summary cannot roll
		// back the other owners' writes.
		summary = sanitizeText(summary)
		return ownerWrite{res: harvestSummary, doc: doc, content: summary, workspace: plan.workspace, apply: func(ctx context.Context, tx *sql.Tx) (func(), []uuid.UUID, error) {
			after, err := p.PersistPreparedInTx(ctx, tx, summary, smeta)
			return after, nil, err
		}}, nil
	}

	return ownerWrite{}, fmt.Errorf("claude summarizer does not support transactional preparation")
}

// sameFilesystemPath reports whether two absolute paths are one directory.
// When both exist, filesystem identity (os.SameFile) is the ground truth and
// decides in both directions: canonical-string equality is not enough, since
// on a normalization-sensitive filesystem (ext4) two distinct directories can
// differ only in Unicode normalization (#762). When identity cannot be
// established because either path is missing, only a byte-identical resolved
// spelling counts; anything else fails closed (not the same).
func sameFilesystemPath(a, b string) bool {
	ra := resolveFilesystemPath(a)
	rb := resolveFilesystemPath(b)
	if !filepath.IsAbs(ra) || !filepath.IsAbs(rb) {
		return false
	}
	infoA, errA := os.Stat(ra)
	infoB, errB := os.Stat(rb)
	if errA == nil && errB == nil {
		return os.SameFile(infoA, infoB)
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ra, rb)
	}
	return ra == rb
}

// resolveFilesystemPath cleans a path and resolves its symlinks, keeping the
// spelling the filesystem returns (no Unicode normalization).
func resolveFilesystemPath(p string) string {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return p
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return filepath.Clean(p)
}

func canonicalFilesystemPath(p string) string {
	// NFC-normalize the final result — deliberately AFTER EvalSymlinks, whose
	// output may carry the filesystem's own (often NFD on macOS) spelling.
	// Canonically equivalent Unicode spellings of the same path then compare
	// equal as keys; identity questions go through sameFilesystemPath.
	return norm.NFC.String(resolveFilesystemPath(p))
}

func (h *ClaudeCodeHarvester) writeRawFallback(
	ctx context.Context,
	plan claudeOwnerPlan,
	sessionID, md, contentHash, title, sourcePath string,
	ticketTags []string,
	enqueuer ChunkEnqueuer,
) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	chunkIDs, err := h.writeRawFallbackTx(ctx, tx, plan, sessionID, md, contentHash, title, sourcePath, ticketTags)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("commit: %w", err)
	}
	h.enqueueChunks(sessionID, chunkIDs, enqueuer)
	return nil
}

func (h *ClaudeCodeHarvester) enqueueChunks(sessionID string, chunkIDs []uuid.UUID, enqueuer ChunkEnqueuer) {
	if enqueuer != nil {
		for _, id := range chunkIDs {
			enqueuer.Enqueue(id)
		}
	}
	h.logger.Info().Str("session", sessionID).Bool("fallback", true).Int("chunks", len(chunkIDs)).Msg("raw fallback persisted")
}

// writeRawFallbackTx upserts the owner's document and reconciles its chunks
// inside tx, which the caller commits or rolls back. It returns the ids of the
// chunks it inserted.
func (h *ClaudeCodeHarvester) writeRawFallbackTx(
	ctx context.Context,
	tx *sql.Tx,
	plan claudeOwnerPlan,
	sessionID, md, contentHash, title, sourcePath string,
	ticketTags []string,
) ([]uuid.UUID, error) {
	workspace := plan.workspace
	metadata := map[string]any{
		"source":        "claude",
		"session_id":    sessionID,
		"message_count": len(plan.msgs),
		"fallback":      true,
	}
	if plan.parentID != "" {
		metadata["parent_session_id"] = plan.parentID
		metadata["agent_id"] = plan.agentID
	}
	if plan.provenance != nil {
		metadata["segmentation"] = plan.provenance
	}
	metaBytes, _ := json.Marshal(sanitizeMetadata(metadata))
	meta := pqtype.NullRawMessage{RawMessage: metaBytes, Valid: true}

	md = sanitizeText(md)
	chunks := chunk.Split(md, chunk.DefaultConfig())
	params := sanitizeDocParams(sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: workspace,
		ContentHash:   contentHash,
		Title:         title,
		Content:       md,
		SourcePath:    sourcePath,
		Collection:    "sessions",
		Tags:          append([]string{"claude_code", "session", claudeRawTag}, ticketTags...),
		Metadata:      meta,
	})

	tq := sqlc.New(tx)
	var replacedBlob sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT blob_id FROM documents WHERE source_path = $1 AND workspace_hash = $2`, params.SourcePath, workspace).Scan(&replacedBlob)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup replaced content: %w", err)
	}
	docRow, err := tq.UpsertDocumentBySourcePath(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("upsert document: %w", err)
	}

	stored, err := storedChunks(ctx, tx, docRow.ID)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(chunks))
	for _, c := range chunks {
		wanted[c.Hash] = true
	}
	var vanished []uuid.UUID
	for hash, s := range stored {
		if !wanted[hash] {
			vanished = append(vanished, s.id)
		}
	}
	if len(vanished) > 0 {
		if err := tq.DeleteChunksByIDs(ctx, vanished); err != nil {
			return nil, fmt.Errorf("delete vanished chunks: %w", err)
		}
	}

	var chunkIDs []uuid.UUID
	placed := make(map[string]bool, len(chunks))
	for i, c := range chunks {
		// A text that repeats in the document is one row, at its first position.
		if placed[c.Hash] {
			continue
		}
		placed[c.Hash] = true
		if s, ok := stored[c.Hash]; ok {
			if s.index == i && s.startLine == c.StartLine && s.endLine == c.EndLine {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE chunks SET chunk_index = $2, start_line = $3, end_line = $4 WHERE id = $1`, s.id, i, c.StartLine, c.EndLine); err != nil {
				return nil, fmt.Errorf("move chunk %d: %w", i, err)
			}
			continue
		}
		chunkID, err := tq.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID:        docRow.ID,
			WorkspaceHash:     workspace,
			ContentHash:       c.Hash,
			Content:           c.Content,
			ChunkIndex:        int32(i),
			StartLine:         sql.NullInt32{Int32: int32(c.StartLine), Valid: true},
			EndLine:           sql.NullInt32{Int32: int32(c.EndLine), Valid: true},
			Metadata:          pqtype.NullRawMessage{},
			ChunkType:         "raw",
			EmbeddingStrategy: "raw_code",
		})
		if err != nil {
			return nil, fmt.Errorf("chunk upsert %d: %w", i, err)
		}
		chunkIDs = append(chunkIDs, chunkID)
	}

	// A session that is followed as it grows would leave a full copy of its text
	// behind per append until someone runs cleanup-orphan-storage.
	// A blob with a vector stays: deleting it would cascade to that vector.
	if replacedBlob.Valid {
		if _, err := tx.ExecContext(ctx, `DELETE FROM content_blobs b WHERE b.id = $1
			AND NOT EXISTS (SELECT 1 FROM documents WHERE blob_id = b.id)
			AND NOT EXISTS (SELECT 1 FROM chunks WHERE blob_id = b.id)
			AND NOT EXISTS (SELECT 1 FROM embedding_vectors WHERE blob_id = b.id)`, replacedBlob.Int64); err != nil {
			return nil, fmt.Errorf("remove replaced content: %w", err)
		}
	}
	return chunkIDs, nil
}

// storedChunk is what reconciling needs to know about an existing chunk.
type storedChunk struct {
	id                        uuid.UUID
	index, startLine, endLine int
}

// storedChunks lists a document's chunks by content hash, which is unique
// within a document.
func storedChunks(ctx context.Context, tx *sql.Tx, documentID uuid.UUID) (map[string]storedChunk, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, content_hash, chunk_index, COALESCE(start_line, 0), COALESCE(end_line, 0) FROM chunks WHERE document_id = $1`, documentID)
	if err != nil {
		return nil, fmt.Errorf("list stored chunks: %w", err)
	}
	defer rows.Close()
	out := make(map[string]storedChunk)
	for rows.Next() {
		var (
			c    storedChunk
			hash string
		)
		if err := rows.Scan(&c.id, &hash, &c.index, &c.startLine, &c.endLine); err != nil {
			return nil, fmt.Errorf("scan stored chunk: %w", err)
		}
		out[hash] = c
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list stored chunks: %w", err)
	}
	return out, nil
}

// claudeCodeMessage represents a single line from a Claude Code JSONL transcript.
//
// Claude Code's actual schema nests message content under a "message" envelope:
//
//	user line:      { "type":"user",      "timestamp":"...", "message": {"role":"user",      "content":"<text>"} }
//	assistant line: { "type":"assistant", "timestamp":"...", "message": {"role":"assistant", "content":[{"type":"text","text":"..."},{"type":"tool_use","name":"...","input":{...}},...]} }
//
// The old top-level content/tool_name/tool_input/tool_output fields do not exist
// in real transcripts and always unmarshal to zero values.
type claudeCodeMessage struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	// Message holds the nested envelope present on user/assistant lines.
	Message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"` // string (user) or []contentBlock (assistant)
	} `json:"message"`
	GitBranch   string `json:"gitBranch"`
	Cwd         string `json:"cwd"`
	IsSidechain bool   `json:"isSidechain"`

	// line is the 1-based transcript line the record was parsed from.
	line int
	// malformed marks a placeholder for a line that failed to parse.
	malformed bool
	// gapBefore marks the first kept record of a segment that does not follow
	// the previous kept record directly.
	gapBefore bool
}

// contentBlock is one element of an assistant message's content array.
type contentBlock struct {
	Type  string          `json:"type"`  // "text", "tool_use", "tool_result"
	Text  string          `json:"text"`  // set when Type=="text"
	Name  string          `json:"name"`  // set when Type=="tool_use"
	Input json.RawMessage `json:"input"` // set when Type=="tool_use"
	// tool_result carries content as either a string or []contentBlock.
	Content json.RawMessage `json:"content"` // set when Type=="tool_result"
}

// extractText returns the human-readable text from a claudeCodeMessage.
// For user lines message.content is a plain string; for assistant lines it
// is a JSON array of typed blocks.
func (m *claudeCodeMessage) extractText() string {
	if len(m.Message.Content) == 0 {
		return ""
	}
	// Try plain string first (user messages).
	var s string
	if json.Unmarshal(m.Message.Content, &s) == nil {
		return s
	}
	// Try typed-block array (assistant messages).
	var blocks []contentBlock
	if json.Unmarshal(m.Message.Content, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, blk := range blocks {
		switch blk.Type {
		case "text":
			if blk.Text != "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(blk.Text)
			}
		case "tool_use":
			fmt.Fprintf(&b, "\nTool: %s\n", blk.Name)
			if len(blk.Input) > 0 {
				var inputMap map[string]interface{}
				if json.Unmarshal(blk.Input, &inputMap) == nil && inputMap != nil {
					keys := make([]string, 0, len(inputMap))
					for k := range inputMap {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						fmt.Fprintf(&b, "%s: %v\n", k, inputMap[k])
					}
				}
			}
		case "tool_result":
			// tool_result content is string or []contentBlock.
			if len(blk.Content) > 0 {
				var rs string
				if json.Unmarshal(blk.Content, &rs) == nil {
					if rs != "" {
						fmt.Fprintf(&b, "\nResult: %s\n", rs)
					}
				} else {
					var rblocks []contentBlock
					if json.Unmarshal(blk.Content, &rblocks) == nil {
						for _, rb := range rblocks {
							if rb.Type == "text" && rb.Text != "" {
								fmt.Fprintf(&b, "\nResult: %s\n", rb.Text)
							}
						}
					}
				}
			}
		}
	}
	return b.String()
}

// claudeUnattributedCwd is the sentinel relative cwd that attributes to no
// workspace.
const claudeUnattributedCwd = "unattributed"

type claudeParseMode int

// claudeMaxLineBytes bounds the memory one transcript line can take. A longer
// line is not read; it counts as malformed.
const claudeMaxLineBytes = 10 * 1024 * 1024

const (
	// parseLenient skips malformed lines.
	parseLenient claudeParseMode = iota
	// parseBoundaries turns a malformed complete line into an unattributed
	// placeholder that acts as a segment boundary.
	parseBoundaries
	// parseStrict fails on any malformed line.
	parseStrict
)

// parseClaudeTranscript reads a transcript for harvest attribution: malformed
// complete lines become unattributed boundary placeholders.
func parseClaudeTranscript(path string) ([]claudeCodeMessage, error) {
	return parseClaudeJSONL(path, parseBoundaries)
}

// parseJSONLFile reads a Claude Code JSONL session file and returns the messages.
// Invalid lines are skipped with no error (log + continue pattern).
func parseJSONLFile(path string) ([]claudeCodeMessage, error) {
	return parseClaudeJSONL(path, parseLenient)
}

func parseClaudeParentStrict(path string) ([]claudeCodeMessage, error) {
	return parseClaudeJSONL(path, parseStrict)
}

func parseClaudeJSONL(path string, mode claudeParseMode) ([]claudeCodeMessage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var parentInfo os.FileInfo
	if mode == parseStrict {
		info, err := f.Stat()
		if err != nil {
			return nil, fmt.Errorf("stat parent JSONL: %w", err)
		}
		parentInfo = info
		if info.Size() > 0 {
			var last [1]byte
			if _, err := f.ReadAt(last[:], info.Size()-1); err != nil {
				return nil, fmt.Errorf("read parent JSONL tail: %w", err)
			}
			if last[0] != '\n' {
				return nil, fmt.Errorf("incomplete parent JSONL: missing final newline")
			}
		}
	}

	msgs, err := scanClaudeJSONL(f, mode)
	if err != nil {
		return nil, err
	}
	if mode == parseStrict {
		info, err := f.Stat()
		if err != nil {
			return nil, fmt.Errorf("restat parent JSONL: %w", err)
		}
		if info.Size() != parentInfo.Size() || !info.ModTime().Equal(parentInfo.ModTime()) {
			return nil, fmt.Errorf("parent JSONL changed while parsing")
		}
	}

	return msgs, nil
}

// scanClaudeJSONL scans JSONL records from r. Whether a trailing failed line
// was complete is decided from the bytes read, never from a second look at the
// file: the split func records for every token whether its advance included
// the terminating newline.
func scanClaudeJSONL(r io.Reader, mode claudeParseMode) ([]claudeCodeMessage, error) {
	var msgs []claudeCodeMessage
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 1024*1024), claudeMaxLineBytes)
	terminated := false
	discarding := false // inside an oversized line, dropping it piece by piece
	oversized := false  // the current token stands for an oversized line
	scanner.Split(func(data []byte, atEOF bool) (advance int, token []byte, err error) {
		advance, token, err = bufio.ScanLines(data, atEOF)
		if token == nil && len(data) >= claudeMaxLineBytes {
			discarding = true
			return len(data), nil, nil
		}
		if token == nil && discarding && atEOF {
			token = []byte{}
		}
		if token != nil {
			terminated = advance > 0 && data[advance-1] == '\n'
			oversized, discarding = discarding, false
		}
		return advance, token, err
	})

	lineNo := 0
	pendingLine := 0
	pendingTerminated := false
	for scanner.Scan() {
		lineNo++
		lineTerminated := terminated
		line := scanner.Bytes()
		if len(line) == 0 && !oversized {
			continue
		}
		var msg claudeCodeMessage
		unmarshalErr := bufio.ErrTooLong
		if !oversized {
			unmarshalErr = json.Unmarshal(line, &msg)
		}
		if mode == parseStrict {
			if unmarshalErr != nil {
				return nil, fmt.Errorf("invalid parent JSONL line %d: %w", lineNo, unmarshalErr)
			}
			if msg.Type == "" {
				return nil, fmt.Errorf("invalid parent JSONL line %d: missing type", lineNo)
			}
		}
		if mode == parseBoundaries && pendingLine > 0 {
			// A non-blank line proves the previous failure was complete.
			msgs = append(msgs, claudeCodeMessage{Cwd: claudeUnattributedCwd, line: pendingLine, malformed: true})
			pendingLine = 0
		}
		if unmarshalErr != nil || msg.Type == "" {
			if mode == parseBoundaries {
				pendingLine = lineNo
				pendingTerminated = lineTerminated
			}
			continue
		}
		msg.line = lineNo
		msgs = append(msgs, msg)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan JSONL: %w", err)
	}
	if mode == parseBoundaries && pendingLine > 0 && pendingTerminated {
		msgs = append(msgs, claudeCodeMessage{Cwd: claudeUnattributedCwd, line: pendingLine, malformed: true})
	}
	return msgs, nil
}

// renderClaudeCodeMarkdown renders Claude Code messages into a markdown document.
func renderClaudeCodeMarkdown(sessionID string, msgs []claudeCodeMessage) string {
	var b strings.Builder

	// Determine created_at from the first message that carries a timestamp.
	// The leading records (type=="mode", "file-history-snapshot", etc.) have no
	// timestamp field, so reading msgs[0].Timestamp always yielded "".
	var createdAt string
	for _, m := range msgs {
		if m.Timestamp != "" {
			createdAt = m.Timestamp
			break
		}
	}

	// Count user/assistant turns.
	messageCount := 0
	for _, m := range msgs {
		if m.Type == "user" || m.Type == "assistant" {
			messageCount++
		}
	}

	b.WriteString("---\n")
	fmt.Fprintf(&b, "session_id: %s\n", sessionID)
	b.WriteString("source: claude_code\n")
	fmt.Fprintf(&b, "message_count: %d\n", messageCount)
	if createdAt != "" {
		fmt.Fprintf(&b, "created_at: %s\n", createdAt)
	}
	b.WriteString("---\n")

	for _, msg := range msgs {
		ts := msg.Timestamp
		if msg.gapBefore {
			b.WriteString("\n> [segment break: records from other working directories omitted]\n")
		}
		switch msg.Type {
		case "user":
			fmt.Fprintf(&b, "\n## human (%s)\n\n", ts)
			b.WriteString(msg.extractText())
			b.WriteString("\n")

		case "assistant":
			fmt.Fprintf(&b, "\n## assistant (%s)\n\n", ts)
			b.WriteString(msg.extractText())
			b.WriteString("\n")
		}
	}

	return sanitizeText(b.String())
}
