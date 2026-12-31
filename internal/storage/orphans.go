package storage

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

const orphanBatchSize = 1000

// OrphanCounts is content that no document or chunk uses any more.
type OrphanCounts struct {
	Vectors, Blobs, BlobBytes int64
}

// CountOrphans changes nothing. Parallel plans are off because they can need more shared
// memory than a Postgres container has by default.
func CountOrphans(ctx context.Context, db *sql.DB) (OrphanCounts, error) {
	var n OrphanCounts
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return n, fmt.Errorf("begin count: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SET LOCAL max_parallel_workers_per_gather = 0"); err != nil {
		return n, fmt.Errorf("disable parallel plans: %w", err)
	}
	q := sqlc.New(tx)
	if n.Vectors, err = q.CountOrphanVectors(ctx); err != nil {
		return n, fmt.Errorf("count orphan vectors: %w", err)
	}
	blobs, err := q.CountOrphanBlobs(ctx)
	if err != nil {
		return n, fmt.Errorf("count orphan content: %w", err)
	}
	n.Blobs, n.BlobBytes = blobs.Blobs, blobs.Bytes
	return n, nil
}

// DeleteOrphanVectors must run before DeleteOrphanBlobs, which skips blobs that still
// have a vector. Both commit per batch and can run beside a live server.
func DeleteOrphanVectors(ctx context.Context, db *sql.DB, progress func(deleted int64)) (int64, error) {
	return deleteOrphans(ctx, db, progress, func(q *sqlc.Queries, after int64) ([]int64, error) {
		return q.LockOrphanVectors(ctx, sqlc.LockOrphanVectorsParams{AfterID: after, BatchSize: orphanBatchSize})
	}, func(q *sqlc.Queries, ids []int64) (int64, error) {
		return q.DeleteOrphanVectors(ctx, ids)
	})
}

func DeleteOrphanBlobs(ctx context.Context, db *sql.DB, progress func(deleted int64)) (int64, error) {
	return deleteOrphans(ctx, db, progress, func(q *sqlc.Queries, after int64) ([]int64, error) {
		return q.LockOrphanBlobs(ctx, sqlc.LockOrphanBlobsParams{AfterID: after, BatchSize: orphanBatchSize})
	}, func(q *sqlc.Queries, ids []int64) (int64, error) {
		return q.DeleteOrphanBlobs(ctx, ids)
	})
}

// deleteOrphans locks a batch and then deletes it in a second statement. That statement
// sees references committed while the first one ran, and the locks keep new ones out.
// With a single DELETE, the cascade could remove an embedding that had just been linked.
func deleteOrphans(ctx context.Context, db *sql.DB, progress func(int64),
	lock func(*sqlc.Queries, int64) ([]int64, error), del func(*sqlc.Queries, []int64) (int64, error)) (int64, error) {
	var total, after int64
	for {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return total, fmt.Errorf("begin batch: %w", err)
		}
		q := sqlc.New(tx)
		ids, err := lock(q, after)
		if err != nil {
			_ = tx.Rollback()
			return total, fmt.Errorf("lock batch after id %d: %w", after, err)
		}
		if len(ids) == 0 {
			_ = tx.Rollback()
			return total, nil
		}
		n, err := del(q, ids)
		if err != nil {
			_ = tx.Rollback()
			return total, fmt.Errorf("delete batch after id %d: %w", after, err)
		}
		if err := tx.Commit(); err != nil {
			return total, fmt.Errorf("commit batch after id %d: %w", after, err)
		}
		total += n
		after = ids[len(ids)-1]
		progress(total)
	}
}
