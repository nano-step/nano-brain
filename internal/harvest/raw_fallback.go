package harvest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/nano-brain/nano-brain/internal/chunk"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/sqlc-dev/pqtype"
)

// writeRawDocumentTx upserts a raw session document and reconciles its chunks
// by content hash inside tx, so unchanged chunks keep their embeddings. It
// returns the ids of the chunks it inserted.
func writeRawDocumentTx(
	ctx context.Context,
	tx *sql.Tx,
	params sqlc.UpsertDocumentBySourcePathParams,
	chunks []chunk.Chunk,
) ([]uuid.UUID, error) {
	workspace := params.WorkspaceHash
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
