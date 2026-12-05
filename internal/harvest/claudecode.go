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
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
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
	summarizer           SessionSummarizer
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
// collisions when multiple projects roots are scanned. failClosedWithoutCwd
// is set when multiple registered workspaces encode to the same leaf; in that
// case a cwd-less transcript is ambiguous and is skipped rather than exposed
// to every colliding workspace.
func NewClaudeCodeHarvesterWithWorkspacePath(db *sql.DB, logger zerolog.Logger, sessionDir, workspace, workspacePath string, failClosedWithoutCwd bool) *ClaudeCodeHarvester {
	h := NewClaudeCodeHarvester(db, logger, sessionDir, workspace)
	h.workspacePath = workspacePath
	h.failClosedWithoutCwd = failClosedWithoutCwd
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
		res, err := h.harvestSession(ctx, filePath, enqueuer)
		if err != nil {
			h.logger.Error().Err(err).Str("file", filePath).Msg("failed to harvest session")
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
		Str("source", "claudecode").
		Int("summary_success", summarySuccess).
		Int("summary_fallback", summaryFallback).
		Int("skipped", skipped).
		Int("errors", errCount).
		Msg("harvest cycle complete")
	return
}

func (h *ClaudeCodeHarvester) harvestSession(ctx context.Context, sessionFile string, enqueuer ChunkEnqueuer) (harvestResult, error) {
	// The session's identity comes from its filename, so the presence check that
	// decides whether this file needs any work is answerable without reading it.
	// It runs first for that reason: the parse, render and hash below are pure
	// waste on the skip path, which is every already-harvested session on every
	// cycle. Ordering matches OpenCodeSQLiteHarvester.HarvestAll.
	// A file name is not guaranteed to be valid UTF-8. sessionFile stays raw
	// for opening the file; the id used for the source path, title and
	// metadata is sanitized once here so the lookup and the write agree.
	sessionID := sanitizeID(strings.TrimSuffix(filepath.Base(sessionFile), ".jsonl"))
	sourcePath := "summary://claude/" + sessionID

	queries := sqlc.New(h.db)
	existing, err := queries.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    sourcePath,
		WorkspaceHash: h.workspace,
	})
	// A non-"no rows" DB error (e.g. a connection blip) must NOT fall through to
	// re-summarization — that would burn an LLM call on every session every cycle
	// during an outage. Skip this session for now; the next cycle retries.
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return harvestSkipped, fmt.Errorf("lookup existing summary: %w", err)
	}
	// Presence-based dedup (mirrors OpenCodeSQLiteHarvester): once a session
	// has been summarized, skip it — don't re-run the LLM every cycle. The old
	// `existing.ContentHash == contentHash` compared the transcript hash against
	// the stored SUMMARY hash, which never matched, so every session was
	// re-summarized on every harvest cycle (burning tokens, never reaching the
	// disk-backfill skip path).
	if err == nil && existing.ContentHash != "" {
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
				WorkspaceHash: h.workspace,
			}))
		}
		return harvestSkipped, nil
	}

	// Only now is the file's content needed.
	msgs, parseErr := parseJSONLFile(sessionFile)
	if parseErr != nil {
		return harvestSkipped, fmt.Errorf("parse JSONL: %w", parseErr)
	}

	if len(msgs) == 0 {
		return harvestSkipped, nil
	}

	if h.workspacePath != "" {
		// Claude Code sessions can change directory mid-session (e.g. `/cd`),
		// so every record's cwd participates in attribution — not just the
		// first. A transcript spanning 2+ distinct canonical working
		// directories cannot be attributed to a single workspace and is
		// skipped for all of them (fail closed) before any per-workspace
		// matching is even attempted.
		cwds := distinctCanonicalClaudeCodeCwds(msgs)
		if len(cwds) > 1 {
			h.logger.Warn().
				Str("session", sessionID).
				Int("distinct_cwds", len(cwds)).
				Str("workspace_path", h.workspacePath).
				Msg("skipping session spanning multiple distinct working directories")
			return harvestSkipped, nil
		}
		if len(cwds) == 1 && !sameFilesystemPath(cwds[0], h.workspacePath) {
			h.logger.Warn().
				Str("session", sessionID).
				Str("cwd", cwds[0]).
				Str("workspace_path", h.workspacePath).
				Msg("skipping session whose cwd does not match bound workspace")
			return harvestSkipped, nil
		}
		if len(cwds) == 0 && h.failClosedWithoutCwd {
			h.logger.Warn().
				Str("session", sessionID).
				Str("workspace_path", h.workspacePath).
				Msg("skipping cwd-less session in ambiguous encoded workspace leaf")
			return harvestSkipped, nil
		}
	}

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

	if h.summarizer != nil {
		smeta := sanitizeSummaryMeta(SummaryMeta{
			Source:        "claude",
			SessionID:     sessionID,
			Title:         title,
			CreatedAt:     createdAt,
			Branch:        branch,
			Tags:          ticketTags,
			WorkspaceHash: h.workspace,
		})
		if sumErr := h.summarizer.SummarizeAndPersist(ctx, md, smeta); sumErr != nil {
			h.logger.Warn().Err(sumErr).Str("session", sessionID).Msg("summarization failed, falling back to raw")
			if fbErr := h.writeRawFallback(ctx, sessionID, md, contentHash, title, sourcePath, len(msgs), ticketTags, enqueuer); fbErr != nil {
				return harvestSkipped, fmt.Errorf("raw fallback failed: %w", fbErr)
			}
			return harvestFallback, nil
		}
		return harvestSummary, nil
	}

	if fbErr := h.writeRawFallback(ctx, sessionID, md, contentHash, title, sourcePath, len(msgs), ticketTags, enqueuer); fbErr != nil {
		return harvestSkipped, fmt.Errorf("raw fallback failed: %w", fbErr)
	}
	return harvestFallback, nil
}

// distinctCanonicalClaudeCodeCwds collects every distinct cwd carried by the
// transcript's records, canonicalized so lexically different spellings of the
// same directory (trailing `/.`, symlink aliases) count as one. Order of first
// appearance is preserved for deterministic logging.
func distinctCanonicalClaudeCodeCwds(msgs []claudeCodeMessage) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, msg := range msgs {
		if msg.Cwd == "" {
			continue
		}
		canonical := canonicalFilesystemPath(msg.Cwd)
		if _, dup := seen[canonical]; dup {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	return out
}

func sameFilesystemPath(a, b string) bool {
	ca := canonicalFilesystemPath(a)
	cb := canonicalFilesystemPath(b)
	if !filepath.IsAbs(ca) || !filepath.IsAbs(cb) {
		return false
	}
	if runtime.GOOS == "windows" {
		if strings.EqualFold(ca, cb) {
			return true
		}
	} else if ca == cb {
		return true
	}
	// The canonical spellings of one physical directory can still differ in
	// case on case-insensitive filesystems (default macOS APFS) because
	// EvalSymlinks does not canonicalize case. When both paths exist,
	// filesystem identity is the ground truth: os.SameFile is never true for
	// two distinct directories, so this cannot weaken fail-closed attribution.
	// When either path does not exist (workspace dirs are often absent), the
	// string comparison above is all there is and the paths are not equal.
	infoA, errA := os.Stat(ca)
	infoB, errB := os.Stat(cb)
	if errA != nil || errB != nil {
		return false
	}
	return os.SameFile(infoA, infoB)
}

func canonicalFilesystemPath(p string) string {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return norm.NFC.String(p)
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	// NFC-normalize the final result — deliberately AFTER EvalSymlinks, whose
	// output may carry the filesystem's own (often NFD on macOS) spelling.
	// Canonically equivalent Unicode spellings of the same path must compare
	// equal; this also makes sameFilesystemPath, distinctCanonicalClaudeCodeCwds
	// and the discovery grouping keys Unicode-aware, since all of them compare
	// canonical forms.
	return norm.NFC.String(filepath.Clean(p))
}

func (h *ClaudeCodeHarvester) writeRawFallback(
	ctx context.Context,
	sessionID, md, contentHash, title, sourcePath string,
	messageCount int,
	ticketTags []string,
	enqueuer ChunkEnqueuer,
) error {
	metaBytes, _ := json.Marshal(sanitizeMetadata(map[string]any{
		"source":        "claude",
		"session_id":    sessionID,
		"message_count": messageCount,
		"fallback":      true,
	}))
	meta := pqtype.NullRawMessage{RawMessage: metaBytes, Valid: true}

	md = sanitizeText(md)
	chunks := chunk.Split(md, chunk.DefaultConfig())
	params := sanitizeDocParams(sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: h.workspace,
		ContentHash:   contentHash,
		Title:         title,
		Content:       md,
		SourcePath:    sourcePath,
		Collection:    "sessions",
		Tags:          append([]string{"claude_code", "session", "fallback"}, ticketTags...),
		Metadata:      meta,
	})

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}

	tq := sqlc.New(tx)
	docRow, err := tq.UpsertDocumentBySourcePath(ctx, params)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("upsert document: %w", err)
	}

	if err := tq.DeleteChunksByDocumentID(ctx, sqlc.DeleteChunksByDocumentIDParams{
		DocumentID:    docRow.ID,
		WorkspaceHash: h.workspace,
	}); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("delete old chunks: %w", err)
	}

	var chunkIDs []uuid.UUID
	for i, c := range chunks {
		chunkHash := sha256.Sum256([]byte(c.Content))
		chunkID, err := tq.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID:        docRow.ID,
			WorkspaceHash:     h.workspace,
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
			_ = tx.Rollback()
			return fmt.Errorf("chunk upsert %d: %w", i, err)
		}
		chunkIDs = append(chunkIDs, chunkID)
	}

	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("commit: %w", err)
	}

	if enqueuer != nil {
		for _, id := range chunkIDs {
			enqueuer.Enqueue(id)
		}
	}

	h.logger.Info().Str("session", sessionID).Bool("fallback", true).Int("chunks", len(chunkIDs)).Msg("raw fallback persisted")
	return nil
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

// parseJSONLFile reads a Claude Code JSONL session file and returns the messages.
// Invalid lines are skipped with no error (log + continue pattern).
func parseJSONLFile(path string) ([]claudeCodeMessage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var msgs []claudeCodeMessage
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024) // 10MB max line

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg claudeCodeMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue // skip invalid lines
		}
		if msg.Type == "" {
			continue
		}
		msgs = append(msgs, msg)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan JSONL: %w", err)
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
