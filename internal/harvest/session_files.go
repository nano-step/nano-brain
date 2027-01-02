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
	"github.com/nano-brain/nano-brain/internal/redact"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
	"github.com/sqlc-dev/pqtype"
)

// sessionFormat is what differs between the agents that keep one JSONL file per
// session.
type sessionFormat struct {
	// source names the agent in source paths, tags and metadata.
	source      string
	titlePrefix string
	// folders are the folders under the root that hold session files.
	folders []string
	// header reads the session header. ok is false when the file is not a
	// session of this agent.
	header func(scanner *bufio.Scanner) (header sessionHeader, ok bool, err error)
	// render reads the lines after the header.
	render   func(scanner *bufio.Scanner, sessionID string, header sessionHeader) (sessionBody, error)
	subagent func(root, path string, header sessionHeader) (nested bool, parentID string)
}

// Tool output is most of a session's bytes, so a long one keeps only its two
// ends. Lengths are in runes.
const (
	toolOutputLimit = 1000
	toolOutputHead  = 700
	toolOutputTail  = 300
)

func cutToolOutput(output string) string {
	runes := []rune(output)
	if len(runes) <= toolOutputLimit {
		return output
	}
	// A secret cut in half no longer matches when the text is scrubbed before it
	// is sent to a provider, so scrub it while it is whole.
	if runes = []rune(redact.Scrub(output)); len(runes) <= toolOutputLimit {
		return string(runes)
	}
	return fmt.Sprintf("%s\n[%d characters cut]\n%s", string(runes[:toolOutputHead]),
		len(runes)-toolOutputHead-toolOutputTail, string(runes[len(runes)-toolOutputTail:]))
}

type sessionHeader struct {
	id        string
	timestamp string
	cwd       string
	branch    string
	// subagent and parentID are set by formats that record them in the header.
	subagent bool
	parentID string
}

type sessionBody struct {
	markdown string
	// messages is zero when there is nothing to store yet.
	messages int
	// started is the time of the first message, used when the header has none.
	started time.Time
	// warning says why a file that should hold messages gave none.
	warning string
}

// SessionFileHarvester ingests the JSONL session files of one agent into the
// document store. Each session goes to the registered workspace that contains
// its header cwd.
type SessionFileHarvester struct {
	db         *sql.DB
	logger     zerolog.Logger
	root       string
	format     sessionFormat
	summarizer SessionSummarizer
	processed  *processedFiles
	// warned holds the files whose render warning was already logged.
	warned map[string]bool
	// chunksPerCycle stops a cycle once it has inserted that many chunks.
	chunksPerCycle int
	exportCleanup  exportCleanup
}

func (h *SessionFileHarvester) WithExportCleanup(cleanup exportCleanup) *SessionFileHarvester {
	h.exportCleanup = cleanup
	return h
}

func (h *SessionFileHarvester) setSummarizer(s SessionSummarizer) { h.summarizer = s }

func (h *SessionFileHarvester) WithSummarizer(s SessionSummarizer) *SessionFileHarvester {
	h.summarizer = s
	return h
}

func newSessionFileHarvester(db *sql.DB, logger zerolog.Logger, root string, format sessionFormat) *SessionFileHarvester {
	return &SessionFileHarvester{
		db:             db,
		logger:         logger.With().Str("component", format.source+"-harvester").Logger(),
		root:           root,
		format:         format,
		processed:      newProcessedFiles(),
		warned:         make(map[string]bool),
		chunksPerCycle: defaultChunksPerCycle,
	}
}

// sessionEntry is one JSONL file found under the session directory.
type sessionEntry struct {
	path    string
	modTime time.Time
}

// sessionFiles lists the JSONL files, newest first. Symlinked folders directly
// under a session folder are followed.
func (h *SessionFileHarvester) sessionFiles(ctx context.Context) (files []sessionEntry, errCount int) {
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
		files = append(files, sessionEntry{path: path, modTime: info.ModTime()})
	}
	for _, folder := range h.format.folders {
		dir := filepath.Join(h.root, folder)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			h.logger.Debug().Str("dir", dir).Msg("session directory does not exist, skipping")
			continue
		}
		if err != nil {
			fail(dir, err)
			continue
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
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
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].modTime.After(files[j].modTime) })
	return files, errCount
}

// HarvestAll scans the session directory tree and ingests its JSONL sessions.
// Returns counts of harvested, skipped, and errored sessions.
func (h *SessionFileHarvester) HarvestAll(ctx context.Context, enqueuer ChunkEnqueuer) (harvested, skipped, errCount int) {
	files, errCount := h.sessionFiles(ctx)
	if len(files) == 0 {
		return 0, 0, errCount
	}

	workspaces, err := sqlc.New(h.db).ListWorkspaces(ctx)
	if err != nil {
		h.logger.Error().Err(err).Msg("failed to list workspaces")
		return 0, 0, errCount + 1
	}
	registered := make([]workspaceRef, 0, len(workspaces))
	for _, ws := range workspaces {
		registered = append(registered, workspaceRef{hash: ws.Hash, path: ws.Path})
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
		Str("source", h.format.source).
		Int("summary_success", summarySuccess).
		Int("summary_fallback", summaryFallback).
		Int("skipped", skipped).
		Int("errors", errCount).
		Int("files_left_for_next_cycle", deferred).
		Msg("harvest cycle complete")
	return
}

// folderSubagent reports whether a file sits below a session folder, which is where
// pi and omp keep subagent runs, and the parent session id when the folder is named
// <timestamp>_<session id>.
func folderSubagent(root, path string, _ sessionHeader) (nested bool, parentID string) {
	rel, err := filepath.Rel(root, path)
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
func (h *SessionFileHarvester) harvestSession(ctx context.Context, file sessionEntry, attributor *cwdAttributor, claimed map[string]bool, enqueuer ChunkEnqueuer) (harvestResult, int, error) {
	sessionFile := file.path
	stamp := fileStamp(sessionFile)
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

	// The session's identity lives in the header, not in the file name, so it is
	// read before any dedup check. A header-level failure discards the whole
	// session, while a bad later line only skips that line.
	header, ok, err := h.format.header(scanner)
	if err != nil {
		return harvestSkipped, 0, fmt.Errorf("read session header: %w", err)
	}
	if !ok {
		h.processed.record(sessionFile, stamp, nil)
		return harvestSkipped, 0, nil
	}
	// The id reaches the source path, the title and the JSONB metadata, and a
	// JSON string may carry "\u0000". It is sanitized once here so the dedup
	// lookup below and the later write use the same source path.
	sessionID := sanitizeID(header.id)
	if sessionID == "" {
		return harvestSkipped, 0, errors.New("session header has no id")
	}
	sourcePath := sessionSourcePath(h.format.source, sessionID)
	workspace := attributor.ownerOf(header.cwd)
	if workspace == "" {
		h.processed.record(sessionFile, stamp, nil)
		return harvestSkipped, 0, nil
	}
	if claimed[sourcePath] {
		return harvestSkipped, 0, nil
	}
	claimed[sourcePath] = true
	title := h.format.titlePrefix + " Session " + sessionID
	smeta := SummaryMeta{
		Source:        h.format.source,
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
	body, err := h.format.render(scanner, sessionID, header)
	if err != nil {
		return harvestSkipped, 0, fmt.Errorf("scan JSONL: %w", err)
	}
	if body.warning != "" && !h.warned[sessionFile] {
		h.warned[sessionFile] = true
		h.logger.Warn().Str("file", sessionFile).Msg(body.warning)
	}
	if body.messages == 0 {
		h.processed.record(sessionFile, stamp, nil)
		return harvestSkipped, 0, nil
	}
	md := body.markdown

	sum := sha256.Sum256([]byte(md))
	contentHash := hex.EncodeToString(sum[:])
	// Any change is followed, a shorter file included: the agent keeps one file per
	// session, so there is no longer copy to protect.
	if raw && contentHash == existing.ContentHash {
		return skipStored()
	}

	createdAt := parseSessionTimestamp(header.timestamp)
	if createdAt.IsZero() {
		createdAt = body.started
	}

	smeta.CreatedAt = createdAt
	smeta.Tags = sessionTicketTags(md, header.branch)
	nested, parentID := h.format.subagent(h.root, sessionFile, header)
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

	chunks, written, err := h.writeRawFallback(ctx, smeta, sourcePath, md, contentHash, body.messages, file.modTime, enqueuer)
	if err != nil {
		return harvestSkipped, 0, fmt.Errorf("raw fallback failed: %w", err)
	}
	if !written {
		return done(harvestSkipped, 0)
	}
	return done(harvestFallback, chunks)
}

func (h *SessionFileHarvester) writeSummary(ctx context.Context, smeta SummaryMeta, sourcePath, md string, modTime time.Time) error {
	p, ok := h.summarizer.(summaryPreparer)
	if !ok {
		return errors.New("summarizer does not support transactional preparation")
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
func (h *SessionFileHarvester) writeRawFallback(
	ctx context.Context,
	smeta SummaryMeta,
	sourcePath, md, contentHash string,
	messageCount int,
	modTime time.Time,
	enqueuer ChunkEnqueuer,
) (chunkCount int, written bool, err error) {
	smeta = sanitizeSummaryMeta(smeta)
	metaBytes, _ := json.Marshal(sanitizeMetadata(map[string]any{
		"source":        h.format.source,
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
		Tags:          append([]string{h.format.source, "session", "fallback"}, smeta.Tags...),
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
func (h *SessionFileHarvester) writeDocument(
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

// sessionSourcePath matches internal/summarize/persist.go's buildSourcePath.
func sessionSourcePath(source, sessionID string) string {
	return "summary://" + source + "/" + sessionID
}

func parseSessionTimestamp(ts string) time.Time {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return time.Time{}
	}
	return t
}
