package summarize

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/google/uuid"
	"github.com/nano-brain/nano-brain/internal/chunk"
	"github.com/nano-brain/nano-brain/internal/links"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
	"github.com/sqlc-dev/pqtype"
)

// ErrWorkspaceNotRegistered is returned by Persister.Save when meta.WorkspaceHash
// does not correspond to a row in the workspaces table. This is defense-in-depth
// against bypassing HTTP middleware or harvester validation. See issue #238.
var ErrWorkspaceNotRegistered = errors.New("workspace_not_registered")

// PersisterEnqueuer enqueues chunk IDs for embedding.
// Defined locally to avoid circular imports with the harvest package.
type PersisterEnqueuer interface {
	Enqueue(chunkID uuid.UUID) bool
}

// Persister saves a summary to the DB.
type Persister struct {
	db            *sql.DB
	enqueuer      PersisterEnqueuer
	linkResolver  *links.Resolver
	linkExtractor *links.Extractor
	logger        zerolog.Logger
	writeToDisk   bool   // write summary markdown to outputDir after DB commit
	outputDir     string // absolute path (already tilde-expanded by config Load)
}

// NewPersister constructs a Persister.
func NewPersister(db *sql.DB, enqueuer PersisterEnqueuer, writeToDisk bool, outputDir string, logger zerolog.Logger) *Persister {
	return &Persister{
		db:          db,
		enqueuer:    enqueuer,
		writeToDisk: writeToDisk,
		outputDir:   outputDir,
		logger:      logger.With().Str("component", "summary-persister").Logger(),
	}
}

// SetLinkExtractor wires optional wikilink extraction after summary persistence.
func (p *Persister) SetLinkExtractor(resolver *links.Resolver, extractor *links.Extractor) {
	p.linkResolver = resolver
	p.linkExtractor = extractor
}

// Save upserts summaryMarkdown into the document store in a transaction of its
// own. It is idempotent: if the content hash matches the stored hash, it skips
// all work.
//
// Returns ErrWorkspaceNotRegistered if meta.WorkspaceHash is not in the workspaces
// table (defense-in-depth — issue #238).
func (p *Persister) Save(ctx context.Context, summaryMarkdown string, meta SessionMetadata) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("persist: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	afterCommit, err := p.SaveInTx(ctx, tx, summaryMarkdown, meta)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("persist: commit tx: %w", err)
	}
	afterCommit()
	return nil
}

// SaveInTx writes the summary inside tx, which the caller commits or rolls
// back. It returns the side effects that must only run after a successful
// commit: the disk export, link extraction and chunk enqueueing.
func (p *Persister) SaveInTx(ctx context.Context, tx *sql.Tx, summaryMarkdown string, meta SessionMetadata) (func(), error) {
	tq := sqlc.New(tx)
	noop := func() {}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext('summary-export-workspace'))`, meta.WorkspaceHash); err != nil {
		return noop, fmt.Errorf("persist: lock workspace exports: %w", err)
	}

	if _, err := tq.GetWorkspaceByHash(ctx, meta.WorkspaceHash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			p.logger.Warn().
				Str("workspace_hash", meta.WorkspaceHash).
				Str("session_id", meta.SessionID).
				Msg("persist: refusing to save summary for unregistered workspace")
			return noop, fmt.Errorf("%w: %s", ErrWorkspaceNotRegistered, meta.WorkspaceHash)
		}
		return noop, fmt.Errorf("persist: workspace lookup failed: %w", err)
	}

	sum := sha256.Sum256([]byte(summaryMarkdown))
	contentHash := hex.EncodeToString(sum[:])

	sourcePath := buildSourcePath(meta)

	existing, lookupErr := tq.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    sourcePath,
		WorkspaceHash: meta.WorkspaceHash,
	})
	title := "Summary: " + meta.Title
	if meta.Title == "" {
		title = "Summary: Untitled Session"
	}

	metaJSON, _ := json.Marshal(map[string]any{
		"source":     string(meta.Source),
		"session_id": meta.SessionID,
		"summary":    true,
	})

	chunks := chunk.Split(summaryMarkdown, chunk.DefaultConfig())

	baseTags := []string{"summary", string(meta.Source)}
	docTags := append(baseTags, meta.Tags...)

	docRow, err := tq.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: meta.WorkspaceHash,
		ContentHash:   contentHash,
		Title:         title,
		Content:       summaryMarkdown,
		SourcePath:    sourcePath,
		Collection:    "sessions",
		Tags:          docTags,
		Metadata:      pqtype.NullRawMessage{RawMessage: metaJSON, Valid: true},
	})
	if err != nil {
		return noop, fmt.Errorf("persist: upsert document: %w", err)
	}
	if lookupErr == nil && existing.ContentHash == contentHash {
		p.logger.Debug().Str("source_path", sourcePath).Msg("summary content unchanged")
		return func() {
			if p.writeToDisk && p.outputDir != "" {
				p.persistToDisk(ctx, summaryMarkdown, meta)
			}
		}, nil
	}

	// The upsert keeps the document id when the summary is replaced in place, so
	// the previous version's chunks have to go or they stay searchable.
	if err := tq.DeleteChunksByDocumentID(ctx, sqlc.DeleteChunksByDocumentIDParams{
		DocumentID:    docRow.ID,
		WorkspaceHash: meta.WorkspaceHash,
	}); err != nil {
		return noop, fmt.Errorf("persist: delete old chunks: %w", err)
	}

	var chunkIDs []uuid.UUID
	for i, c := range chunks {
		chunkHash := sha256.Sum256([]byte(c.Content))
		chunkID, err := tq.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID:        docRow.ID,
			WorkspaceHash:     meta.WorkspaceHash,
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
			return noop, fmt.Errorf("persist: chunk upsert %d: %w", i, err)
		}
		chunkIDs = append(chunkIDs, chunkID)
	}

	return func() {
		if p.writeToDisk && p.outputDir != "" {
			p.persistToDisk(ctx, summaryMarkdown, meta)
		}

		if p.linkResolver != nil && p.linkExtractor != nil {
			p.linkResolver.FlushWorkspace(meta.WorkspaceHash)
			if err := p.linkExtractor.Extract(ctx, links.Document{
				ID:         docRow.ID,
				Workspace:  meta.WorkspaceHash,
				SourcePath: sourcePath,
				Title:      title,
				Content:    summaryMarkdown,
				Collection: "sessions",
			}); err != nil {
				p.logger.Warn().Err(err).Msg("link extractor failed; summary persisted")
			}
		}

		if p.enqueuer != nil {
			for _, id := range chunkIDs {
				p.enqueuer.Enqueue(id)
			}
		}

		p.logger.Info().
			Str("source_path", sourcePath).
			Int("chunks", len(chunkIDs)).
			Msg("summary persisted")
	}, nil
}

// persistToDisk writes the summary markdown to a file under outputDir. Errors
// are logged but never propagated — DB persist already succeeded; disk is a
// derivative view. See issue #258.
//
// The write is idempotent: if the file already exists at the resolved path and
// its content is byte-for-byte identical to summaryMarkdown, the function
// returns without rewriting. This prevents per-cycle rewrites when the
// harvester calls EnsureSummaryOnDisk on unchanged sessions.
func (p *Persister) persistToDisk(ctx context.Context, summaryMarkdown string, meta SessionMetadata) {
	err := WithExportWriteLock(ctx, p.db, meta.WorkspaceHash, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		current, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: buildSourcePath(meta), WorkspaceHash: meta.WorkspaceHash})
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lookup current summary: %w", err)
		}
		sum := sha256.Sum256([]byte(summaryMarkdown))
		if current.ContentHash != hex.EncodeToString(sum[:]) {
			return nil
		}
		p.persistToDiskLocked(ctx, summaryMarkdown, meta, q)
		return nil
	})
	if err != nil {
		p.logger.Warn().Err(err).Str("workspace_hash", meta.WorkspaceHash).Msg("disk persist: export lock failed")
	}
}

func (p *Persister) persistToDiskLocked(ctx context.Context, summaryMarkdown string, meta SessionMetadata, q *sqlc.Queries) {
	ws, err := q.GetWorkspaceByHash(ctx, meta.WorkspaceHash)
	var wsName string
	if err == nil {
		wsName = ws.Name
	}
	targetPath := BuildDiskPath(p.outputDir, wsName, meta.WorkspaceHash, string(meta.Source), meta.Title, meta.CreatedAt)
	if err := EnsureDir(targetPath); err != nil {
		p.logger.Warn().Err(err).Str("path", targetPath).Msg("disk persist: ensureDir failed")
		return
	}
	finalPath, err := ResolveCollision(targetPath, []byte(summaryMarkdown), meta.SessionID)
	if err != nil {
		p.logger.Warn().Err(err).Str("path", targetPath).Msg("disk persist: resolveCollision failed")
		return
	}
	// Idempotent skip: ResolveCollision returns the base path (targetPath)
	// when the file exists with matching content. If finalPath == targetPath
	// and the file exists, the content already matches — skip the write.
	// This avoids a second full file read; os.Stat is sufficient to confirm
	// existence (ResolveCollision already did the byte comparison).
	if finalPath == targetPath {
		if _, statErr := os.Stat(finalPath); statErr == nil {
			p.logger.Debug().Str("path", finalPath).Str("session_id", meta.SessionID).Msg("disk persist: file unchanged, skipping rewrite")
			return
		}
	}
	if err := WriteFileAtomic(finalPath, []byte(summaryMarkdown)); err != nil {
		p.logger.Warn().Err(err).Str("path", finalPath).Msg("disk persist: writeFileAtomic failed")
		return
	}
	p.logger.Info().Str("path", finalPath).Str("session_id", meta.SessionID).Msg("summary written to disk")
}

// EnsureSummaryOnDisk writes an already-stored summary to disk if the file is
// absent. It is a no-op when writeToDisk is false, outputDir is empty, or the
// file already exists with identical content (idempotent). Errors are logged
// inside persistToDisk and never propagated.
//
// This is used by harvesters on the content-unchanged skip path to backfill
// summaries that were created before write_to_disk was enabled.
func (p *Persister) EnsureSummaryOnDisk(ctx context.Context, summaryMarkdown string, meta SessionMetadata) {
	if !p.writeToDisk || p.outputDir == "" {
		return
	}
	p.persistToDisk(ctx, summaryMarkdown, meta)
}

// RemoveSummaryFromDisk deletes the exports of a stored document the harvester
// has replaced or removed, after the database change committed. It is best
// effort and never fails the harvest: every file that could not be removed
// (unreadable, permission denied, disk export disabled, removal error) is
// logged as a warning with its full path, the owning workspace hash and the
// reason. Durable cleanup is tracked in #783.
func (p *Persister) RemoveSummaryFromDisk(ctx context.Context, summaryMarkdown string, meta SessionMetadata) {
	if p.outputDir == "" {
		return
	}
	var wsName string
	if ws, err := sqlc.New(p.db).GetWorkspaceByHash(ctx, meta.WorkspaceHash); err == nil {
		wsName = ws.Name
	}
	title := meta.Title
	if title == "" {
		title = "Untitled Session"
	}
	sum := sha256.Sum256([]byte(summaryMarkdown))
	_, leftovers := RemoveSummaryExports(p.outputDir, wsName, meta.WorkspaceHash, string(meta.Source), title, hex.EncodeToString(sum[:]), p.writeToDisk)
	for _, l := range leftovers {
		p.logger.Warn().
			Str("path", l.Path).
			Str("workspace_hash", meta.WorkspaceHash).
			Str("reason", l.Reason).
			Msg("obsolete summary export left on disk")
	}
}

// buildSourcePath returns the canonical source path for summary documents.
// Each known source has an explicit case. Unknown sources fall through to a
// generic pattern ("summary://<source>/<sessionID>") rather than wrongly
// defaulting to opencode.
func buildSourcePath(meta SessionMetadata) string {
	switch meta.Source {
	case SourceClaude:
		return "summary://claude/" + meta.SessionID
	case SourceOpenCode:
		return "summary://opencode/" + meta.SessionID
	case SourcePi:
		return "summary://pi/" + meta.SessionID
	case SourceCodex:
		return "summary://codex/" + meta.SessionID
	default:
		return "summary://" + string(meta.Source) + "/" + meta.SessionID
	}
}
