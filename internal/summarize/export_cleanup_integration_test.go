//go:build integration

package summarize

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

func setupExportCleanupDB(t *testing.T) *sql.DB {
	t.Helper()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestExportCleanupRemovesQueuedFile(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "test-export-cleanup-owner"
	q := sqlc.New(db)
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/export-cleanup-owner"}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	path := BuildDiskPath(out, "owner", workspace, "claude", "Claude Code Session s1", time.Now())
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	svc := NewExportCleanup(db, out, zerolog.Nop())
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.QueueInTx(ctx, tx, workspace, "s1", "private"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- svc.Run(runCtx) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var remaining int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&remaining); err == nil && remaining == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file remains: %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pending count %d: %v", count, err)
	}
}

func TestExportCleanupRetriesUnreadableFile(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "test-unreadable-owner"
	if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/unreadable-owner"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "private.md")
	if err := os.WriteFile(path, []byte("private"), 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	digest := sha256.Sum256([]byte("private"))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueExport(ctx, tx, path, "", workspace, "s1", hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	svc := NewExportCleanup(db, "", zerolog.Nop())
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	var attempts int
	if err := db.QueryRowContext(ctx, `SELECT attempts FROM pending_export_removals WHERE path=$1`, path).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE pending_export_removals SET next_attempt_at=now()`); err != nil {
		t.Fatal(err)
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file remains: %v", err)
	}
}

func TestExportCleanupRetriesUnremovableFile(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "test-unremovable-owner"
	if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/unremovable-owner"}); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	path := filepath.Join(folder, "private.md")
	if err := os.WriteFile(path, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("private"))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueExport(ctx, tx, path, "", workspace, "s1", hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(folder, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0700) })
	svc := NewExportCleanup(db, "", zerolog.Nop())
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	var attempts int
	if err := db.QueryRowContext(ctx, `SELECT attempts FROM pending_export_removals WHERE path=$1`, path).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
	if err := os.Chmod(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE pending_export_removals SET next_attempt_at=now()`); err != nil {
		t.Fatal(err)
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file remains: %v", err)
	}
}

func TestExportCleanupProtectsCurrentSessionContent(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "current-export-owner"
	q := sqlc.New(db)
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/current-export-owner"}); err != nil {
		t.Fatal(err)
	}
	content := "current session content"
	digest := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(digest[:])
	if _, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: workspace, ContentHash: hash, Content: content, SourcePath: "summary://claude/s1", Collection: "sessions"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "export.md")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueExport(ctx, tx, path, "", workspace, "s1", hash); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := NewExportCleanup(db, "", zerolog.Nop()).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("current export was removed: %v", err)
	}
	var attempts int
	if err := db.QueryRowContext(ctx, `SELECT attempts FROM pending_export_removals WHERE path=$1`, path).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
}

func TestExportCleanupRetriesAndMarksStuck(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "test-export-retry-owner"
	if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/export-retry-owner"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "export.md")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := queueExport(ctx, tx, path, "", workspace, "s1", "hash"); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	svc := NewExportCleanup(db, "", zerolog.Nop())
	for i := 0; i < exportCleanupMaxAttempts; i++ {
		if err := svc.Drain(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE pending_export_removals SET next_attempt_at=now()`); err != nil {
			t.Fatal(err)
		}
	}
	var count, attempts int
	var stuck bool
	if err := db.QueryRowContext(ctx, `SELECT count(*), max(attempts), bool_and(stuck) FROM pending_export_removals`).Scan(&count, &attempts, &stuck); err != nil {
		t.Fatal(err)
	}
	if count != 1 || attempts != exportCleanupMaxAttempts || !stuck {
		t.Fatalf("count=%d attempts=%d stuck=%v", count, attempts, stuck)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueExport(ctx, tx, path, "", workspace, "s1", "new-hash"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
}
