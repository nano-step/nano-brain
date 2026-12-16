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
	stamp := claudeFileStamp(sessionFile)
	if parentFile != "" {
		stamp += "/" + claudeFileStamp(parentFile)
	}
	if h.workspacePath != "" {
		if owners, ok := h.processed.unchanged(sessionFile, stamp); ok {
			if tally, done, err := h.skipIfOwnersPresent(ctx, owners, sessionID, sourcePath); err != nil || done {
				return tally, err
			}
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
	if parentFile != "" {
		needsParent := false
		for _, msg := range msgs {
			needsParent = needsParent || msg.Cwd == ""
		}
		if needsParent {
			parent, err := parseClaudeParentStrict(parentFile)
			if err != nil {
				h.logger.Warn().Err(err).Str("file", parentFile).Msg("cannot attribute cwd-less subagent records from parent")
				cacheable = false
				parent = nil
			}
			msgs = h.inheritClaudeParentCwds(msgs, parent)
		}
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
		w, err := h.prepareOwnerPlan(ctx, sessionID, sourcePath, plan, existing[plan.workspace])
		if err != nil {
			return harvestTally{}, err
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
		if !hasPlaceholder && !planned[workspace] && doc.signature != "" && h.workspacePath != "" {
			doc.workspace = workspace
			obsolete = append(obsolete, doc)
		}
	}
	if err := h.commitReconciliation(ctx, sessionID, writes, obsolete, enqueuer); err != nil {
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
// when there is nothing to write because the stored document is current.
type ownerWrite struct {
	res       harvestResult
	doc       *claudeSessionDoc
	content   string
	workspace string
	apply     func(ctx context.Context, tx *sql.Tx) (after func(), chunkIDs []uuid.UUID, err error)
}

// summaryPreparer produces the summary before storing it in the caller's transaction.
type summaryPreparer interface {
	PrepareSummary(ctx context.Context, content string, meta SummaryMeta) (string, error)
	PersistPreparedInTx(ctx context.Context, tx *sql.Tx, summary string, meta SummaryMeta) (func(), error)
}

// commitReconciliation runs the database part of a reconciliation in one
// transaction and the disk side effects after it.
func (h *ClaudeCodeHarvester) commitReconciliation(ctx context.Context, sessionID string, writes []ownerWrite, obsolete []*claudeSessionDoc, enqueuer ChunkEnqueuer) error {
	pending := false
	for _, w := range writes {
		pending = pending || w.apply != nil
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
		if w.apply != nil {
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
		if w.apply == nil {
			continue
		}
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
	h.enqueueChunks(sessionID, chunkIDs, enqueuer)
	return nil
}

// claudeSessionDoc is a stored document of one transcript in one workspace.
type claudeSessionDoc struct {
	id        uuid.UUID
	workspace string
	content   string
	signature string
}

const claudeSignatureTagPrefix = "harvest-sig:"

func claudeSignatureTag(signature string) string { return claudeSignatureTagPrefix + signature }

// sessionDocs lists the documents stored for a transcript, by workspace.
func (h *ClaudeCodeHarvester) sessionDocs(ctx context.Context, sourcePath string) (map[string]*claudeSessionDoc, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, workspace_hash, content, tags FROM document_views WHERE source_path = $1`, sourcePath)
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
		)
		if err := rows.Scan(&doc.id, &workspace, &doc.content, pq.Array(&tags)); err != nil {
			return nil, fmt.Errorf("scan session document: %w", err)
		}
		for _, tag := range tags {
			if sig, ok := strings.CutPrefix(tag, claudeSignatureTagPrefix); ok {
				doc.signature = sig
			}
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

	attributor := h.attributor
	if attributor == nil {
		attributor = newCwdAttributor([]claudeWorkspaceRef{{hash: h.workspace, path: h.workspacePath}})
	}
	plans := planClaudeOwners(sessionID, msgs, attributor)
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
	// Opportunistically backfill disk: if this summary was created before
	// write_to_disk was enabled, the file may be absent. The type assertion
	// keeps the SessionSummarizer interface stable — mocks and other
	// implementations that do not support disk backfill are unaffected.
	if dw, ok := h.summarizer.(interface {
		EnsureSummaryOnDisk(context.Context, string, SummaryMeta)
	}); ok {
		dw.EnsureSummaryOnDisk(ctx, existing.Content, sanitizeSummaryMeta(SummaryMeta{
			Source:        "claude",
			SessionID:     sessionID,
			Title:         "Claude Code Session " + sessionID,
			CreatedAt:     existing.CreatedAt,
			WorkspaceHash: workspace,
		}))
	}
	return true, nil
}

// prepareOwnerPlan decides what one owner's share of a transcript needs and
// runs the LLM call when there is one, without writing to the store. The
// returned write is applied by commitReconciliation inside its transaction.
func (h *ClaudeCodeHarvester) prepareOwnerPlan(ctx context.Context, sessionID, sourcePath string, plan claudeOwnerPlan, doc *claudeSessionDoc) (ownerWrite, error) {
	if doc != nil && doc.upToDate(plan) {
		if skip, err := h.sessionAlreadyHarvested(ctx, plan.workspace, sessionID, sourcePath); err != nil || skip {
			return ownerWrite{res: harvestSkipped}, err
		}
	}
	// A stale document (ownership of this transcript's records changed since it
	// was written: a later boundary, a returning owner, a newly registered
	// nested workspace, a rewritten transcript) is replaced in place.
	msgs := plan.msgs
	md := renderClaudeCodeMarkdown(sessionID, msgs)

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

	if h.summarizer == nil || plan.parentID != "" {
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

// writeRawFallbackTx upserts the owner's document and replaces its chunks
// inside tx, which the caller commits or rolls back.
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
		Tags:          append([]string{"claude_code", "session", "fallback"}, ticketTags...),
		Metadata:      meta,
	})

	tq := sqlc.New(tx)
	docRow, err := tq.UpsertDocumentBySourcePath(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("upsert document: %w", err)
	}

	if err := tq.DeleteChunksByDocumentID(ctx, sqlc.DeleteChunksByDocumentIDParams{
		DocumentID:    docRow.ID,
		WorkspaceHash: workspace,
	}); err != nil {
		return nil, fmt.Errorf("delete old chunks: %w", err)
	}

	var chunkIDs []uuid.UUID
	for i, c := range chunks {
		chunkHash := sha256.Sum256([]byte(c.Content))
		chunkID, err := tq.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID:        docRow.ID,
			WorkspaceHash:     workspace,
			ContentHash:       hex.EncodeToString(chunkHash[:]),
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
	return chunkIDs, nil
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
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024) // 10MB max line
	terminated := false
	scanner.Split(func(data []byte, atEOF bool) (advance int, token []byte, err error) {
		advance, token, err = bufio.ScanLines(data, atEOF)
		if token != nil {
			terminated = advance > 0 && data[advance-1] == '\n'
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
		if len(line) == 0 {
			continue
		}
		var msg claudeCodeMessage
		unmarshalErr := json.Unmarshal(line, &msg)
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
