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
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nano-brain/nano-brain/internal/chunk"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
	"github.com/sqlc-dev/pqtype"
)

// PiHarvester ingests Pi CLI agent JSONL session files into the document store.
// Each session goes to the registered workspace that contains its header cwd.
type PiHarvester struct {
	db         *sql.DB
	logger     zerolog.Logger
	sessionDir string
	summarizer SessionSummarizer
	processed  *claudeProcessedFiles
	// chunksPerCycle stops a cycle once it has inserted that many chunks.
	chunksPerCycle int
	exportCleanup  exportCleanup
}

func (h *PiHarvester) WithExportCleanup(cleanup exportCleanup) *PiHarvester {
	h.exportCleanup = cleanup
	return h
}

func (h *PiHarvester) setSummarizer(s SessionSummarizer) { h.summarizer = s }

func (h *PiHarvester) WithSummarizer(s SessionSummarizer) *PiHarvester {
	h.summarizer = s
	return h
}

// NewPiHarvester creates a new Pi session harvester.
func NewPiHarvester(db *sql.DB, logger zerolog.Logger, sessionDir string) *PiHarvester {
	return &PiHarvester{
		db:             db,
		logger:         logger.With().Str("component", "pi-harvester").Logger(),
		sessionDir:     sessionDir,
		processed:      newClaudeProcessedFiles(),
		chunksPerCycle: claudeChunksPerCycle,
	}
}

// piFile is one JSONL file found under the session directory.
type piFile struct {
	path    string
	modTime time.Time
}

// sessionFiles lists the JSONL files, newest first. Symlinked folders directly
// under the session directory are followed.
func (h *PiHarvester) sessionFiles(ctx context.Context) (files []piFile, errCount int) {
	entries, err := os.ReadDir(h.sessionDir)
	if errors.Is(err, os.ErrNotExist) {
		h.logger.Debug().Str("dir", h.sessionDir).Msg("session directory does not exist, skipping")
		return nil, 0
	}
	if err != nil {
		h.logger.Error().Err(err).Str("dir", h.sessionDir).Msg("failed to read session directory")
		return nil, 1
	}
	fail := func(path string, err error) {
		h.logger.Error().Err(err).Str("path", path).Msg("failed to read session directory")
		errCount++
	}
	add := func(path string) {
		if !strings.HasSuffix(path, ".jsonl") {
			return
		}
		info, err := os.Stat(path)
		if err != nil {
			fail(path, err)
			return
		}
		files = append(files, piFile{path: path, modTime: info.ModTime()})
	}
	for _, e := range entries {
		path := filepath.Join(h.sessionDir, e.Name())
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			add(path)
			continue
		}
		// The trailing separator makes WalkDir enter a symlinked folder.
		walkErr := filepath.WalkDir(path+string(filepath.Separator), func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return filepath.SkipAll
			}
			if err != nil {
				fail(path, err)
			} else if !d.IsDir() {
				add(path)
			}
			return nil
		})
		if walkErr != nil {
			fail(path, walkErr)
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].modTime.After(files[j].modTime) })
	return files, errCount
}

// HarvestAll scans the session directory tree and ingests its JSONL sessions.
// Returns counts of harvested, skipped, and errored sessions.
func (h *PiHarvester) HarvestAll(ctx context.Context, enqueuer ChunkEnqueuer) (harvested, skipped, errCount int) {
	files, errCount := h.sessionFiles(ctx)
	if len(files) == 0 {
		return 0, 0, errCount
	}

	workspaces, err := sqlc.New(h.db).ListWorkspaces(ctx)
	if err != nil {
		h.logger.Error().Err(err).Msg("pi harvester: failed to list workspaces")
		return 0, 0, errCount + 1
	}
	registered := make([]claudeWorkspaceRef, 0, len(workspaces))
	for _, ws := range workspaces {
		registered = append(registered, claudeWorkspaceRef{hash: ws.Hash, path: ws.Path})
	}
	attributor := newCwdAttributor(registered)
	h.processed.reset(registeredFingerprint(registered))

	var (
		summarySuccess  int
		summaryFallback int
		inserted        int
		deferred        int
	)
	// Two files can carry one session id. The newest one owns the session,
	// otherwise each would remove the other's document.
	claimed := make(map[string]bool)

	for i, file := range files {
		if ctx.Err() != nil {
			break
		}
		// Newest first, so the session being worked on never waits.
		if inserted >= h.chunksPerCycle {
			deferred = len(files) - i
			skipped += deferred
			break
		}
		res, chunks, err := h.harvestSession(ctx, file, attributor, claimed, enqueuer)
		inserted += chunks
		if err != nil {
			h.logger.Error().Err(err).Str("file", file.path).Msg("failed to harvest session")
			errCount++
			continue
		}
		switch res {
		case harvestSummary:
			summarySuccess++
		case harvestFallback:
			summaryFallback++
		case harvestSkipped:
			skipped++
		}
	}

	harvested = summarySuccess + summaryFallback
	h.logger.Info().
		Str("source", "pi").
		Int("summary_success", summarySuccess).
		Int("summary_fallback", summaryFallback).
		Int("skipped", skipped).
		Int("errors", errCount).
		Int("files_left_for_next_cycle", deferred).
		Msg("harvest cycle complete")
	return
}

// piSubagent reports whether a file sits below a session folder, which is where
// pi keeps subagent runs, and the parent session id when the folder is named
// <timestamp>_<session id>.
func (h *PiHarvester) piSubagent(path string) (nested bool, parentID string) {
	rel, err := filepath.Rel(h.sessionDir, path)
	if err != nil {
		return false, ""
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) <= 2 {
		return false, ""
	}
	stamp, id, ok := strings.Cut(parts[1], "_")
	const layout = "2006-01-02T15-04-05"
	if !ok || len(stamp) < len(layout) {
		return true, ""
	}
	if _, err := time.Parse(layout, stamp[:len(layout)]); err != nil {
		return true, ""
	}
	return true, sanitizeID(id)
}

// harvestSession returns, besides the outcome, how many chunks it inserted.
func (h *PiHarvester) harvestSession(ctx context.Context, file piFile, attributor *cwdAttributor, claimed map[string]bool, enqueuer ChunkEnqueuer) (harvestResult, int, error) {
	sessionFile := file.path
	stamp := claudeFileStamp(sessionFile)
	owners, unchanged := h.processed.unchanged(sessionFile, stamp)
	if unchanged && len(owners) == 0 {
		return harvestSkipped, 0, nil
	}

	f, err := os.Open(sessionFile)
	if err != nil {
		return harvestSkipped, 0, fmt.Errorf("open session file: %w", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024) // 10MB max line

	// The session's identity lives in the header line's "id" field, not the
	// filename (unlike Claude Code, whose filename IS the session ID) — so the
	// header must be read before any dedup check is possible. Only the header
	// is read at this point; a header-level failure discards the whole session
	// (there is no ID to key a partial harvest on), while a failure on any
	// later line skips only that line (see the event loop below).
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return harvestSkipped, 0, fmt.Errorf("read session header: %w", err)
		}
		h.processed.record(sessionFile, stamp, nil)
		return harvestSkipped, 0, nil // empty file
	}
	var header piSessionHeader
	err = json.Unmarshal(scanner.Bytes(), &header)
	// Other tools may keep JSONL files of their own under the session directory.
	if json.Valid(scanner.Bytes()) && header.Type != "session" {
		h.processed.record(sessionFile, stamp, nil)
		return harvestSkipped, 0, nil
	}
	// The id reaches the source path, the title and the JSONB metadata, and a
	// JSON string may carry "\u0000". It is sanitized once here so the dedup
	// lookup below and the later write use the same source path.
	sessionID := sanitizeID(header.ID)
	if err != nil || sessionID == "" {
		return harvestSkipped, 0, fmt.Errorf("parse session header: %w", err)
	}
	sourcePath := piSourcePath(sessionID)
	workspace := attributor.ownerOf(header.Cwd)
	if workspace == "" {
		h.processed.record(sessionFile, stamp, nil)
		return harvestSkipped, 0, nil
	}
	if claimed[sourcePath] {
		return harvestSkipped, 0, nil
	}
	claimed[sourcePath] = true
	title := "Pi Session " + sessionID
	smeta := SummaryMeta{
		Source:        "pi",
		SessionID:     sessionID,
		Title:         title,
		WorkspaceHash: workspace,
	}
	// A workspace reset deletes documents without touching their files.
	if unchanged {
		stored, err := documentStored(ctx, h.db, h.summarizer, sourcePath, smeta)
		if err != nil || stored {
			return harvestSkipped, 0, err
		}
	}

	queries := sqlc.New(h.db)
	existing, err := queries.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    sourcePath,
		WorkspaceHash: workspace,
	})
	// A non-"no rows" DB error must NOT fall through to re-summarization — see
	// ClaudeCodeHarvester.harvestSession for the same guard and rationale.
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return harvestSkipped, 0, fmt.Errorf("lookup existing summary: %w", err)
	}
	stored := err == nil && existing.ContentHash != ""
	raw := false
	if stored {
		var meta struct {
			Fallback bool `json:"fallback"`
		}
		raw = json.Unmarshal(existing.Metadata.RawMessage, &meta) == nil && meta.Fallback
	}
	done := func(res harvestResult, chunks int) (harvestResult, int, error) {
		h.processed.record(sessionFile, stamp, []string{workspace})
		return res, chunks, nil
	}
	// skipStored leaves the stored document alone and remembers the file.
	skipStored := func() (harvestResult, int, error) {
		if _, err := documentStored(ctx, h.db, h.summarizer, sourcePath, smeta); err != nil {
			return harvestSkipped, 0, err
		}
		return done(harvestSkipped, 0)
	}
	// A summary is not refreshed, since that would cost an LLM call per append.
	if stored && !raw {
		return skipStored()
	}

	// Only now is the rest of the file's content needed.
	events, parseErr := parsePiEvents(scanner)
	if parseErr != nil {
		return harvestSkipped, 0, fmt.Errorf("scan JSONL: %w", parseErr)
	}

	if len(events) == 0 {
		h.processed.record(sessionFile, stamp, nil)
		return harvestSkipped, 0, nil
	}

	md := renderPiMarkdown(sessionID, events)

	sum := sha256.Sum256([]byte(md))
	contentHash := hex.EncodeToString(sum[:])
	// Any change is followed, a shorter file included: pi keeps one file per
	// session, so there is no longer copy to protect.
	if raw && contentHash == existing.ContentHash {
		return skipStored()
	}

	createdAt := parsePiTimestamp(header.Timestamp)
	if createdAt.IsZero() {
		for _, ev := range events {
			if t := parsePiTimestamp(ev.Timestamp); !t.IsZero() {
				createdAt = t
				break
			}
		}
	}

	smeta.CreatedAt = createdAt
	smeta.Tags = sessionTicketTags(md, "")
	nested, parentID := h.piSubagent(sessionFile)
	if parentID != "" {
		smeta.Tags = append(smeta.Tags, "parent-session:"+parentID, "agent:"+sessionID)
	}

	// A grown raw session is rewritten raw, and a subagent run is stored raw:
	// neither costs an LLM call.
	if h.summarizer != nil && !raw && !nested {
		err := h.writeSummary(ctx, sanitizeSummaryMeta(smeta), sourcePath, md, file.modTime)
		if err == nil {
			return done(harvestSummary, 0)
		}
		h.logger.Warn().Err(err).Str("session", sessionID).Msg("summarization failed, falling back to raw")
	}

	chunks, written, err := h.writeRawFallback(ctx, smeta, sourcePath, md, contentHash, len(events), file.modTime, enqueuer)
	if err != nil {
		return harvestSkipped, 0, fmt.Errorf("raw fallback failed: %w", err)
	}
	if !written {
		return done(harvestSkipped, 0)
	}
	return done(harvestFallback, chunks)
}

func (h *PiHarvester) writeSummary(ctx context.Context, smeta SummaryMeta, sourcePath, md string, modTime time.Time) error {
	p, ok := h.summarizer.(summaryPreparer)
	if !ok {
		return errors.New("pi summarizer does not support transactional preparation")
	}
	summary, err := p.PrepareSummary(ctx, md, smeta)
	if err != nil {
		return err
	}
	summary = sanitizeText(summary)
	_, _, err = h.writeDocument(ctx, smeta, sourcePath, summary, modTime, false, func(ctx context.Context, tx *sql.Tx) (func(), []uuid.UUID, error) {
		after, err := p.PersistPreparedInTx(ctx, tx, summary, smeta)
		return after, nil, err
	}, nil)
	return err
}

// writeRawFallback stores the rendered session. written is false when a summary
// took the document's place in the meantime.
func (h *PiHarvester) writeRawFallback(
	ctx context.Context,
	smeta SummaryMeta,
	sourcePath, md, contentHash string,
	messageCount int,
	modTime time.Time,
	enqueuer ChunkEnqueuer,
) (chunkCount int, written bool, err error) {
	smeta = sanitizeSummaryMeta(smeta)
	metaBytes, _ := json.Marshal(sanitizeMetadata(map[string]any{
		"source":        "pi",
		"session_id":    smeta.SessionID,
		"message_count": messageCount,
		"fallback":      true,
	}))
	md = sanitizeText(md)
	chunks := chunk.Split(md, chunk.DefaultConfig())
	params := sanitizeDocParams(sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: smeta.WorkspaceHash,
		ContentHash:   contentHash,
		Title:         smeta.Title,
		Content:       md,
		SourcePath:    sourcePath,
		Collection:    "sessions",
		Tags:          append([]string{"pi", "session", "fallback"}, smeta.Tags...),
		Metadata:      pqtype.NullRawMessage{RawMessage: metaBytes, Valid: true},
	})
	chunkCount, written, err = h.writeDocument(ctx, smeta, params.SourcePath, md, modTime, true, func(ctx context.Context, tx *sql.Tx) (func(), []uuid.UUID, error) {
		ids, err := writeRawDocumentTx(ctx, tx, params, chunks)
		return nil, ids, err
	}, enqueuer)
	if err == nil && written {
		h.logger.Info().Str("session", smeta.SessionID).Bool("fallback", true).Int("chunks", chunkCount).Msg("raw fallback persisted")
	}
	return chunkCount, written, err
}

// writeDocument runs apply in one transaction with everything that has to
// change with it: the session's documents in other workspaces, the update time
// and the queue of obsolete exports. With rawOnly it writes nothing when the
// stored document is a summary.
func (h *PiHarvester) writeDocument(
	ctx context.Context,
	smeta SummaryMeta,
	sourcePath, content string,
	modTime time.Time,
	rawOnly bool,
	apply func(context.Context, *sql.Tx) (func(), []uuid.UUID, error),
	enqueuer ChunkEnqueuer,
) (chunkCount int, written bool, err error) {
	workspace := smeta.WorkspaceHash
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	owners, err := documentOwners(ctx, tx, sourcePath)
	if err != nil {
		return 0, false, err
	}
	owners[workspace] = true
	if err := lockSessionExports(ctx, tx, smeta.SessionID, owners); err != nil {
		return 0, false, err
	}
	if rawOnly {
		var summary bool
		err := tx.QueryRowContext(ctx, `SELECT content_hash <> '' AND COALESCE(metadata->>'fallback', '') <> 'true'
			FROM documents WHERE source_path = $1 AND workspace_hash = $2 FOR UPDATE`, sourcePath, workspace).Scan(&summary)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, false, fmt.Errorf("lock stored session: %w", err)
		}
		if summary {
			return 0, false, nil
		}
	}

	tq := sqlc.New(tx)
	var stale []staleExport
	replaced, err := tq.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: sourcePath, WorkspaceHash: workspace})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false, fmt.Errorf("lookup replaced session: %w", err)
	}
	if err == nil && replaced.Content != content {
		stale = append(stale, staleExport{meta: smeta, content: replaced.Content})
	}

	after, chunkIDs, err := apply(ctx, tx)
	if err != nil {
		return 0, false, err
	}

	// The session has one owner: drop what an earlier attribution left behind.
	for owner := range owners {
		if owner == workspace {
			continue
		}
		doc, err := tq.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: sourcePath, WorkspaceHash: owner})
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, false, fmt.Errorf("lookup obsolete session: %w", err)
		}
		if _, err := tq.DeleteDocumentByIDAndWorkspace(ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{ID: doc.ID, WorkspaceHash: owner}); err != nil {
			return 0, false, fmt.Errorf("remove obsolete session: %w", err)
		}
		meta := smeta
		meta.WorkspaceHash = owner
		stale = append(stale, staleExport{meta: meta, content: doc.Content})
	}

	// A session harvested late must not rank as new.
	if _, err := tx.ExecContext(ctx, `UPDATE documents SET updated_at = LEAST($1, now()) WHERE source_path = $2 AND workspace_hash = $3`, modTime, sourcePath, workspace); err != nil {
		return 0, false, fmt.Errorf("set session update time: %w", err)
	}
	if err := queueStaleExports(ctx, tx, h.exportCleanup, stale); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit: %w", err)
	}

	removeStaleExports(ctx, h.exportCleanup, h.summarizer, stale)
	if after != nil {
		after()
	}
	if enqueuer != nil {
		for _, id := range chunkIDs {
			enqueuer.Enqueue(id)
		}
	}
	return len(chunkIDs), true, nil
}

// documentOwners lists the workspaces that hold a document at sourcePath.
func documentOwners(ctx context.Context, tx *sql.Tx, sourcePath string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT workspace_hash FROM documents WHERE source_path = $1`, sourcePath)
	if err != nil {
		return nil, fmt.Errorf("list session owners: %w", err)
	}
	defer rows.Close()
	owners := make(map[string]bool)
	for rows.Next() {
		var owner string
		if err := rows.Scan(&owner); err != nil {
			return nil, fmt.Errorf("scan session owner: %w", err)
		}
		owners[owner] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list session owners: %w", err)
	}
	return owners, nil
}

// piSourcePath returns the canonical source path for a Pi session document,
// matching internal/summarize/persist.go's buildSourcePath case for SourcePi.
func piSourcePath(sessionID string) string {
	return "summary://pi/" + sessionID
}

// piSessionHeader is the first line of a Pi JSONL session file.
type piSessionHeader struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
}

// piEvent is one subsequent line. Only type=="message" lines carry rendered
// content; "model_change"/"thinking_level_change" lines are metadata and are
// filtered out by parsePiEvents before rendering ever sees them.
type piEvent struct {
	Type      string    `json:"type"`
	Timestamp string    `json:"timestamp"`
	Message   piMessage `json:"message"`
}

// piMessage is the nested envelope on a type=="message" event. Role
// differentiation lives here, NOT on the top-level Type field: "user",
// "assistant", and "toolResult" are all distinct roles Pi actually emits —
// toolResult is not a sub-part of assistant content.
type piMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// piContentBlock is one element of a message's content array. Real Pi
// transcripts carry four block types: "text", "toolCall", "thinking", and
// "image" — a parser that only handles "text" silently drops roughly half of
// real transcript content (see openspec/changes/pi-session-harvesting/design.md).
type piContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`      // set when Type=="text" or "thinking"
	Name      string          `json:"name"`      // set when Type=="toolCall"
	Arguments json.RawMessage `json:"arguments"` // set when Type=="toolCall"
}

// parsePiEvents reads the remaining lines of a Pi session file (the header
// line must already have been consumed by the caller). A line that fails to
// parse as JSON is skipped — matching ClaudeCodeHarvester.parseJSONLFile's
// per-line-skip behavior exactly — the rest of the session still renders.
func parsePiEvents(scanner *bufio.Scanner) ([]piEvent, error) {
	var events []piEvent
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev piEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			continue // skip malformed (or truncated) line, keep parsing
		}
		if ev.Type != "message" {
			continue // skip model_change/thinking_level_change
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func parsePiTimestamp(ts string) time.Time {
	if ts == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return time.Time{}
	}
	return t
}

// renderPiMarkdown renders Pi session events into a markdown document. Tool
// calls and tool results are rendered using the same "Tool: <name>" /
// "Result: <text>" line conventions renderClaudeCodeMarkdown already uses, so
// that StripClaude's existing compaction regexes apply unchanged (see
// pipeline.go's Source switch and design.md Decision 5).
func renderPiMarkdown(sessionID string, events []piEvent) string {
	var b strings.Builder

	var createdAt string
	for _, ev := range events {
		if ev.Timestamp != "" {
			createdAt = ev.Timestamp
			break
		}
	}

	b.WriteString("---\n")
	fmt.Fprintf(&b, "session_id: %s\n", sessionID)
	b.WriteString("source: pi\n")
	fmt.Fprintf(&b, "message_count: %d\n", len(events))
	if createdAt != "" {
		fmt.Fprintf(&b, "created_at: %s\n", createdAt)
	}
	b.WriteString("---\n")

	for _, ev := range events {
		ts := ev.Timestamp
		switch ev.Message.Role {
		case "user", "assistant":
			label := "human"
			if ev.Message.Role == "assistant" {
				label = "assistant"
			}
			fmt.Fprintf(&b, "\n## %s (%s)\n\n", label, ts)
			b.WriteString(renderPiContent(ev.Message.Content))
			b.WriteString("\n")

		case "toolResult":
			fmt.Fprintf(&b, "\n## tool result (%s)\n\n", ts)
			if text := strings.TrimSpace(renderPiContent(ev.Message.Content)); text != "" {
				fmt.Fprintf(&b, "Result: %s\n", text)
			}
		}
	}

	return sanitizeText(b.String())
}

// renderPiContent renders one message's content blocks to markdown.
func renderPiContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var blocks []piContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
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
		case "toolCall":
			fmt.Fprintf(&b, "\nTool: %s\n", blk.Name)
			if len(blk.Arguments) > 0 {
				var argMap map[string]interface{}
				if json.Unmarshal(blk.Arguments, &argMap) == nil && argMap != nil {
					keys := make([]string, 0, len(argMap))
					for k := range argMap {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						fmt.Fprintf(&b, "%s: %v\n", k, argMap[k])
					}
				}
			}
		case "thinking":
			if blk.Text != "" {
				fmt.Fprintf(&b, "\nThinking:\n%s\n", blk.Text)
			}
		case "image":
			b.WriteString("\n[image omitted]\n")
		}
	}
	return b.String()
}
