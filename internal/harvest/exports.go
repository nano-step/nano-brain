package harvest

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
)

// staleExport is the disk export of a document a write replaced or removed.
type staleExport struct {
	meta    SummaryMeta
	content string
}

// lockSessionExports takes the export locks of every workspace a write touches.
// All writers take them in this order, so two of them cannot deadlock.
func lockSessionExports(ctx context.Context, tx *sql.Tx, sessionID string, owners map[string]bool) error {
	ordered := make([]string, 0, len(owners))
	for owner := range owners {
		ordered = append(ordered, owner)
	}
	sort.Strings(ordered)
	for _, owner := range ordered {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext('summary-export-workspace'))`, owner); err != nil {
			return fmt.Errorf("lock workspace exports: %w", err)
		}
	}
	for _, owner := range ordered {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, owner, sessionID); err != nil {
			return fmt.Errorf("lock session export: %w", err)
		}
	}
	return nil
}

// queueStaleExports records the removals inside the write's transaction.
func queueStaleExports(ctx context.Context, tx *sql.Tx, cleanup exportCleanup, stale []staleExport) error {
	if cleanup == nil {
		return nil
	}
	for _, e := range stale {
		if err := cleanup.QueueInTx(ctx, tx, e.meta, e.content); err != nil {
			return err
		}
	}
	return nil
}

// removeStaleExports deletes the exports after the commit when there is no
// cleanup queue. It never fails the harvest.
func removeStaleExports(ctx context.Context, cleanup exportCleanup, summarizer SessionSummarizer, stale []staleExport) {
	if cleanup != nil {
		return
	}
	rm, ok := summarizer.(exportRemover)
	if !ok {
		return
	}
	for _, e := range stale {
		rm.RemoveSummaryFromDisk(ctx, e.content, sanitizeSummaryMeta(e.meta))
	}
}
