//go:build integration

package summarize

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

func TestExportLockChildProcess(t *testing.T) {
	if os.Getenv("NANO_BRAIN_EXPORT_LOCK_CHILD") != "1" {
		return
	}
	db, err := sql.Open("pgx", os.Getenv("NANO_BRAIN_EXPORT_LOCK_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fmt.Println("READY")
	if err := WithExportWriteLock(context.Background(), db, os.Getenv("NANO_BRAIN_EXPORT_LOCK_WORKSPACE"), func(*sql.Tx) error {
		return WriteFileAtomic(os.Getenv("NANO_BRAIN_EXPORT_LOCK_PATH"), []byte("new summary"))
	}); err != nil {
		t.Fatal(err)
	}
}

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
	if err := svc.QueueInTx(ctx, tx, claudeMeta(workspace), "private"); err != nil {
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

func TestCleanupPreservesOtherLiveSessionWithSameExport(t *testing.T) {
	for _, tc := range []struct {
		name, obsolete, live string
		unresolved           bool
	}{
		{"exact", "same/id", "same-id", false},
		{"folder", "same/id", "same-id", true},
		{"subagent", "parent/subagent/a", "parent-subagent-a", false},
		{"subagent-folder", "parent/subagent/a", "parent-subagent-a", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupExportCleanupDB(t)
			ctx := context.Background()
			const workspace = "same-export-owner"
			q := sqlc.New(db)
			if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/same-export-owner"}); err != nil {
				t.Fatal(err)
			}
			content := "shared summary"
			digest := sha256.Sum256([]byte(content))
			hash := hex.EncodeToString(digest[:])
			if _, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: workspace, ContentHash: hash, Content: content, SourcePath: "summary://claude/" + tc.live, Collection: "sessions"}); err != nil {
				t.Fatal(err)
			}
			old, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: workspace, ContentHash: hash, Content: content, SourcePath: "summary://claude/" + tc.obsolete, Collection: "sessions"})
			if err != nil {
				t.Fatal(err)
			}
			out := t.TempDir()
			date := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			file := BuildDiskPath(out, "owner", workspace, "claude", "Claude Code Session "+tc.obsolete, date)
			if live := BuildDiskPath(out, "owner", workspace, "claude", "Claude Code Session "+tc.live, date); live != file {
				t.Fatalf("test sessions do not collide: %s != %s", live, file)
			}
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			path, marker := file, ""
			if tc.unresolved {
				path = filepath.Dir(file)
				marker = "--claude-" + Slugify("Claude Code Session "+tc.obsolete) + "--" + hashPrefix(workspace, 12)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sqlc.New(tx).DeleteDocumentByIDAndWorkspace(ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{ID: old.ID, WorkspaceHash: workspace}); err != nil {
				t.Fatal(err)
			}
			if err := queueExport(ctx, tx, path, marker, workspace, tc.obsolete, hash); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			if err := NewExportCleanup(db, out, zerolog.New(&logs)).Drain(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(file); err != nil {
				t.Fatalf("live export removed: %v", err)
			}
			var attempts int
			if err := db.QueryRowContext(ctx, `SELECT attempts FROM pending_export_removals`).Scan(&attempts); err != nil || attempts != 1 {
				t.Fatalf("protected export must remain queued: attempts=%d err=%v", attempts, err)
			}
			if !strings.Contains(logs.String(), "referenced by a current workspace document") || !strings.Contains(logs.String(), `"level":"warn"`) {
				t.Fatalf("missing protection warning: %s", logs.String())
			}
		})
	}
}

func TestCleanupWaitsForWorkspaceSummaryTransaction(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "concurrent-export-owner"
	if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/concurrent-export-owner"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "shared.md")
	content := "shared summary"
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(content))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueExport(ctx, tx, file, "", workspace, "obsolete", hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	writer, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Rollback() }()
	meta := SessionMetadata{Source: SourceClaude, SessionID: "live", WorkspaceHash: workspace}
	if _, err := NewPersister(db, nil, false, "", zerolog.Nop()).SaveInTx(ctx, writer, content, meta); err != nil {
		t.Fatal(err)
	}
	svc := NewExportCleanup(db, "", zerolog.Nop())
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("file removed during transaction: %v", err)
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("file removed after transaction: %v", err)
	}
}

func TestCleanupDoesNotRemovePostCommitExport(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace, sessionID = "postcommit-owner", "s1"
	if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/postcommit-owner"}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	meta := SessionMetadata{Source: SourceClaude, SessionID: sessionID, Title: "Claude Code Session " + sessionID, CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), WorkspaceHash: workspace}
	base := BuildDiskPath(out, "owner", workspace, "claude", meta.Title, meta.CreatedAt)
	if err := os.MkdirAll(filepath.Dir(base), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base, []byte("other session"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := ResolveCollision(base, []byte("new summary"), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old summary"), 0600); err != nil {
		t.Fatal(err)
	}
	oldHash := sha256.Sum256([]byte("old summary"))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueExport(ctx, tx, path, "", workspace, sessionID, hex.EncodeToString(oldHash[:])); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	p := NewPersister(db, nil, true, out, zerolog.Nop())
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := p.SaveInTx(ctx, tx, "new summary", meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	started, done := make(chan struct{}), make(chan struct{})
	svc := NewExportCleanup(db, out, zerolog.Nop())
	svc.beforeRemove = func(got string) {
		if got != path {
			t.Errorf("unexpected path: %s", got)
		}
		go func() { close(started); after(); close(done) }()
		<-started
		select {
		case <-done:
		case <-time.After(250 * time.Millisecond):
		}
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not finish")
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "new summary" {
		t.Fatalf("new export lost: content=%q err=%v", content, err)
	}
}

func TestCleanupSerializesBackfillAcrossProcesses(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "backfill-process-owner"
	q := sqlc.New(db)
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/backfill-process-owner"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "export.md")
	if err := os.WriteFile(file, []byte("old summary"), 0600); err != nil {
		t.Fatal(err)
	}
	oldHash := sha256.Sum256([]byte("old summary"))
	newHash := sha256.Sum256([]byte("new summary"))
	if _, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: workspace, ContentHash: hex.EncodeToString(newHash[:]), Content: "new summary", SourcePath: "summary://claude/live", Collection: "sessions"}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueExport(ctx, tx, file, "", workspace, "old", hex.EncodeToString(oldHash[:])); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	dsn, err := url.Parse(testutil.TestDSN())
	if err != nil {
		t.Fatal(err)
	}
	values := dsn.Query()
	values.Set("search_path", schema+",public")
	dsn.RawQuery = values.Encode()
	cmd := exec.Command(os.Args[0], "-test.run=^TestExportLockChildProcess$")
	cmd.Env = append(os.Environ(), "NANO_BRAIN_EXPORT_LOCK_CHILD=1", "NANO_BRAIN_EXPORT_LOCK_DSN="+dsn.String(), "NANO_BRAIN_EXPORT_LOCK_WORKSPACE="+workspace, "NANO_BRAIN_EXPORT_LOCK_PATH="+file)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var childOutput bytes.Buffer
	cmd.Stderr = &childOutput
	done := make(chan error, 1)
	svc := NewExportCleanup(db, "", zerolog.Nop())
	svc.beforeRemove = func(string) {
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "READY" {
			t.Fatalf("child not ready: %q %v", line, err)
		}
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			t.Fatalf("cross-process writer bypassed cleanup lock: %v %s", err, childOutput.String())
		case <-time.After(250 * time.Millisecond):
		}
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("child: %v %s", err, childOutput.String())
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("child writer did not finish")
	}
	content, err := os.ReadFile(file)
	if err != nil || string(content) != "new summary" {
		t.Fatalf("backfilled export lost: content=%q err=%v", content, err)
	}
}

func TestPostCommitExportSkipsRetiredDocument(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "retired-export-owner"
	q := sqlc.New(db)
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/retired-export-owner"}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	meta := SessionMetadata{Source: SourceClaude, SessionID: "s1", Title: "Claude Code Session s1", WorkspaceHash: workspace}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := NewPersister(db, nil, true, out, zerolog.Nop()).SaveInTx(ctx, tx, "old summary", meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	doc, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: "summary://claude/s1", WorkspaceHash: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.DeleteDocumentByIDAndWorkspace(ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{ID: doc.ID, WorkspaceHash: workspace}); err != nil {
		t.Fatal(err)
	}
	after()
	entries, err := os.ReadDir(out)
	if err != nil || len(entries) != 0 {
		t.Fatalf("retired document was exported: entries=%v err=%v", entries, err)
	}
}

func TestCleanupIgnoresOnlyTheExportsOwnIndexRow(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("live_reference_%v", live), func(t *testing.T) {
			db := setupExportCleanupDB(t)
			ctx := context.Background()
			const workspace = "indexed-export-owner"
			q := sqlc.New(db)
			if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/indexed-export-owner"}); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "export.md")
			content := "shared summary"
			if err := os.WriteFile(file, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte(content))
			hash := hex.EncodeToString(digest[:])
			for _, source := range []string{file, "summary://claude/live"} {
				if source != file && !live {
					continue
				}
				if _, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: workspace, ContentHash: hash, Content: content, SourcePath: source, Collection: "sessions"}); err != nil {
					t.Fatal(err)
				}
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := queueExport(ctx, tx, file, "", workspace, "obsolete", hash); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := NewExportCleanup(db, "", zerolog.Nop()).Drain(ctx); err != nil {
				t.Fatal(err)
			}
			_, err = os.Stat(file)
			if live && err != nil {
				t.Fatalf("live export removed: %v", err)
			}
			if !live && !os.IsNotExist(err) {
				t.Fatalf("obsolete indexed export remains: %v", err)
			}
		})
	}
}

func TestCleanupFindsExportAfterWorkspaceRename(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "renamed-workspace-owner"
	q := sqlc.New(db)
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "old", Path: "/tmp/rename-owner"}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	file := BuildDiskPath(out, "old", workspace, "claude", "Claude Code Session s1", time.Now())
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("obsolete"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "new", Path: "/tmp/rename-owner"}); err != nil {
		t.Fatal(err)
	}
	svc := NewExportCleanup(db, out, zerolog.Nop())
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.QueueInTx(ctx, tx, claudeMeta(workspace), "obsolete"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_export_removals`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("queued=%d err=%v", count, err)
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("old export remains: %v", err)
	}
}

func TestCleanupDefersUnreadableRenamedFolder(t *testing.T) {
	for _, mode := range []string{"folder", "root"} {
		t.Run(mode, func(t *testing.T) {
			db := setupExportCleanupDB(t)
			ctx := context.Background()
			const workspace = "unreadable-renamed-owner"
			if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "new", Path: "/tmp/unreadable-rename"}); err != nil {
				t.Fatal(err)
			}
			out := t.TempDir()
			file := BuildDiskPath(out, "old", workspace, "claude", "Claude Code Session s1", time.Now())
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("obsolete"), 0600); err != nil {
				t.Fatal(err)
			}
			locked := filepath.Dir(file)
			if mode == "root" {
				locked = out
			}
			if err := os.Chmod(locked, 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(locked, 0700) })
			svc := NewExportCleanup(db, out, zerolog.Nop())
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.QueueInTx(ctx, tx, claudeMeta(workspace), "obsolete"); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_export_removals WHERE filename_marker <> ''`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("unresolved=%d err=%v", count, err)
			}
			if err := svc.Drain(ctx); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `UPDATE pending_export_removals SET next_attempt_at=now()`); err != nil {
				t.Fatal(err)
			}
			if err := svc.Drain(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("old export remains: %v", err)
			}
		})
	}
}

func TestCleanupDefersAmbiguousWorkspaceHashPrefix(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	q := sqlc.New(db)
	const workspace = "0123456789ab-owner"
	for _, ws := range []sqlc.UpsertWorkspaceParams{
		{Hash: workspace, Name: "old", Path: "/tmp/hash-owner"},
		{Hash: "0123456789ab-other", Name: "other", Path: "/tmp/hash-other"},
	} {
		if _, err := q.UpsertWorkspace(ctx, ws); err != nil {
			t.Fatal(err)
		}
	}
	out := t.TempDir()
	file := BuildDiskPath(out, "old", workspace, "claude", "Claude Code Session s1", time.Now())
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("obsolete"), 0600); err != nil {
		t.Fatal(err)
	}
	svc := NewExportCleanup(db, out, zerolog.Nop())
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.QueueInTx(ctx, tx, claudeMeta(workspace), "obsolete"); err != nil {
		t.Fatal(err)
	}
	if err := svc.QueueInTx(ctx, tx, claudeMeta("0123456789ab-other"), "obsolete"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pending_export_removals WHERE attempts=1`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("deferred=%d err=%v", count, err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("ambiguous export removed: %v", err)
	}
}

func TestCleanupFindsSymlinkedRenamedFolder(t *testing.T) {
	db := setupExportCleanupDB(t)
	ctx := context.Background()
	const workspace = "symlink-renamed-owner"
	if _, err := sqlc.New(db).UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "new", Path: "/tmp/symlink-renamed-owner"}); err != nil {
		t.Fatal(err)
	}
	out, target := t.TempDir(), t.TempDir()
	folder := filepath.Join(out, WorkspaceFolderName("old", workspace))
	if err := os.Symlink(target, folder); err != nil {
		t.Fatal(err)
	}
	file := BuildDiskPath(out, "old", workspace, "claude", "Claude Code Session s1", time.Now())
	if err := os.WriteFile(file, []byte("obsolete"), 0600); err != nil {
		t.Fatal(err)
	}
	svc := NewExportCleanup(db, out, zerolog.Nop())
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.QueueInTx(ctx, tx, claudeMeta(workspace), "obsolete"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := svc.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("old export remains: %v", err)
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

func claudeMeta(workspace string) harvest.SummaryMeta {
	return harvest.SummaryMeta{Source: "claude", SessionID: "s1", Title: "Claude Code Session s1", WorkspaceHash: workspace}
}
