package summarize

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
)

type workspaceExportMutex struct {
	mu   sync.Mutex
	refs int
}

var exportMutexes = struct {
	sync.Mutex
	byWorkspace map[string]*workspaceExportMutex
}{byWorkspace: make(map[string]*workspaceExportMutex)}

func acquireExportMutex(workspace string, try bool) (func(), bool) {
	exportMutexes.Lock()
	entry := exportMutexes.byWorkspace[workspace]
	if entry == nil {
		entry = &workspaceExportMutex{}
		exportMutexes.byWorkspace[workspace] = entry
	}
	entry.refs++
	exportMutexes.Unlock()
	if try {
		if !entry.mu.TryLock() {
			releaseExportMutexRef(workspace, entry)
			return nil, false
		}
	} else {
		entry.mu.Lock()
	}
	return func() {
		entry.mu.Unlock()
		releaseExportMutexRef(workspace, entry)
	}, true
}

func releaseExportMutexRef(workspace string, entry *workspaceExportMutex) {
	exportMutexes.Lock()
	defer exportMutexes.Unlock()
	entry.refs--
	if entry.refs == 0 {
		delete(exportMutexes.byWorkspace, workspace)
	}
}

// WithExportWriteLock serializes a disk write against cleanup in this process
// and in other processes sharing the database.
func WithExportWriteLock(ctx context.Context, db *sql.DB, workspace string, write func(*sql.Tx) error) error {
	unlock, _ := acquireExportMutex(workspace, false)
	defer unlock()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin export lock: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext('summary-export-workspace'))`, workspace); err != nil {
		return fmt.Errorf("lock workspace export: %w", err)
	}
	if err := write(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit export lock: %w", err)
	}
	return nil
}
