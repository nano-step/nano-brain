package storage

import (
	"context"

	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

// maxExactVectors is the largest workspace that is searched by an exact scan. On a
// 1.2M-vector database a scan of 30k vectors took about 165 ms, while the shared index
// found only 28% of the right rows in the worst small workspace.
const maxExactVectors = 30000

// allWorkspaces is the workspace name that callers pass to search every workspace.
const allWorkspaces = "all"

// SearchQueries sends vector searches in small workspaces to an exact scan and
// everything else to the shared HNSW index.
type SearchQueries struct {
	*sqlc.Queries
}

func (q SearchQueries) VectorSearch(ctx context.Context, arg sqlc.VectorSearchParams) ([]sqlc.VectorSearchRow, error) {
	if arg.WorkspaceHash == allWorkspaces {
		all, err := q.VectorSearchAll(ctx, sqlc.VectorSearchAllParams{
			QueryEmbedding: arg.QueryEmbedding, ChunkType: arg.ChunkType, MaxResults: arg.MaxResults,
			UpdatedAfter: arg.UpdatedAfter, UpdatedBefore: arg.UpdatedBefore,
			CreatedAfter: arg.CreatedAfter, CreatedBefore: arg.CreatedBefore,
		})
		if err != nil {
			return nil, err
		}
		rows := make([]sqlc.VectorSearchRow, len(all))
		for i, r := range all {
			rows[i] = sqlc.VectorSearchRow(r)
		}
		return rows, nil
	}
	small, err := q.isSmall(ctx, arg.WorkspaceHash)
	if err != nil {
		return nil, err
	}
	if !small {
		return q.Queries.VectorSearch(ctx, arg)
	}
	exact, err := q.VectorSearchExact(ctx, sqlc.VectorSearchExactParams(arg))
	if err != nil {
		return nil, err
	}
	rows := make([]sqlc.VectorSearchRow, len(exact))
	for i, r := range exact {
		rows[i] = sqlc.VectorSearchRow(r)
	}
	return rows, nil
}

func (q SearchQueries) VectorSearchWithTags(ctx context.Context, arg sqlc.VectorSearchWithTagsParams) ([]sqlc.VectorSearchWithTagsRow, error) {
	if arg.WorkspaceHash == allWorkspaces {
		all, err := q.VectorSearchAllWithTags(ctx, sqlc.VectorSearchAllWithTagsParams{
			QueryEmbedding: arg.QueryEmbedding, Tags: arg.Tags, ChunkType: arg.ChunkType, MaxResults: arg.MaxResults,
			UpdatedAfter: arg.UpdatedAfter, UpdatedBefore: arg.UpdatedBefore,
			CreatedAfter: arg.CreatedAfter, CreatedBefore: arg.CreatedBefore,
		})
		if err != nil {
			return nil, err
		}
		rows := make([]sqlc.VectorSearchWithTagsRow, len(all))
		for i, r := range all {
			rows[i] = sqlc.VectorSearchWithTagsRow(r)
		}
		return rows, nil
	}
	small, err := q.isSmall(ctx, arg.WorkspaceHash)
	if err != nil {
		return nil, err
	}
	if !small {
		return q.Queries.VectorSearchWithTags(ctx, arg)
	}
	exact, err := q.VectorSearchExactWithTags(ctx, sqlc.VectorSearchExactWithTagsParams(arg))
	if err != nil {
		return nil, err
	}
	rows := make([]sqlc.VectorSearchWithTagsRow, len(exact))
	for i, r := range exact {
		rows[i] = sqlc.VectorSearchWithTagsRow(r)
	}
	return rows, nil
}

func (q SearchQueries) isSmall(ctx context.Context, workspaceHash string) (bool, error) {
	return q.HasAtMostEmbeddings(ctx, sqlc.HasAtMostEmbeddingsParams{
		MaxRows:       maxExactVectors,
		WorkspaceHash: workspaceHash,
	})
}
