//go:build integration

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
)

func TestBackfillWaitsForCleanupLockAndSkipsRetiredSummary(t *testing.T) {
	for _, retire := range []bool{false, true} {
		t.Run(fmt.Sprintf("retired_%v", retire), func(t *testing.T) {
			db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
			t.Cleanup(func() { _ = db.Close() })
			ctx := context.Background()
			const workspace = "backfill-lock-owner"
			q := sqlc.New(db)
			if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: workspace, Name: "owner", Path: "/tmp/backfill-lock-owner"}); err != nil {
				t.Fatal(err)
			}
			row, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{WorkspaceHash: workspace, ContentHash: "hash", Title: "Summary: test", Content: "summary", SourcePath: "summary://claude/s1", Collection: "sessions"})
			if err != nil {
				t.Fatal(err)
			}
			doc := sqlc.ListSummaryDocumentsForBackfillRow{ID: row.ID, WorkspaceHash: workspace, ContentHash: "hash", Title: "Summary: test", Content: "summary", SourcePath: "summary://claude/s1"}
			file := filepath.Join(t.TempDir(), "export.md")
			holder, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Rollback() }()
			if _, err := holder.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext('summary-export-workspace'))`, workspace); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := writeBackfillSummary(ctx, db, doc, file, "s1"); done <- err }()
			select {
			case err := <-done:
				t.Fatalf("backfill bypassed advisory lock: %v", err)
			case <-time.After(250 * time.Millisecond):
			}
			if retire {
				if _, err := sqlc.New(holder).DeleteDocumentByIDAndWorkspace(ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{ID: row.ID, WorkspaceHash: workspace}); err != nil {
					t.Fatal(err)
				}
			}
			if err := holder.Commit(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("backfill did not finish")
			}
			_, err = os.Stat(file)
			if retire && !os.IsNotExist(err) {
				t.Fatalf("retired summary exported: %v", err)
			}
			if !retire && err != nil {
				t.Fatalf("live summary not exported: %v", err)
			}
		})
	}
}
