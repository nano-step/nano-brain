//go:build integration

package harvest

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/lib/pq"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

// TestBackfillSessionTicketTags_RealSchema runs the backfill against the real
// migrated schema (content in content_blobs, referenced by documents.blob_id).
// The in-memory SQLite unit tests cannot catch a column/table mismatch with
// production; this one does.
func TestBackfillSessionTicketTags_RealSchema(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	ctx := context.Background()

	dir := t.TempDir()
	wsHash, err := storage.WorkspaceHash(dir)
	if err != nil {
		t.Fatalf("workspace hash: %v", err)
	}
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: wsHash, Path: dir, Name: "backfill-test"}); err != nil {
		t.Fatalf("register workspace: %v", err)
	}

	seed := func(id, collection, content string) {
		t.Helper()
		if _, err := q.UpsertDocumentBySourcePath(ctx, sqlc.UpsertDocumentBySourcePathParams{
			WorkspaceHash: wsHash,
			ContentHash:   "hash-" + id,
			Title:         id,
			Content:       content,
			SourcePath:    "session://" + id,
			Collection:    collection,
		}); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	seed("untagged", "sessions", "Branch: feature/ABC-123-thing\n\nworked on ABC-123")
	seed("no-ticket", "sessions", "just chatting, nothing to see")
	seed("other-collection", "memory", "Branch: feature/ZZZ-999-thing\n\nZZZ-999")

	te, err := NewTicketExtractor(nil)
	if err != nil {
		t.Fatalf("NewTicketExtractor: %v", err)
	}

	tagged, err := BackfillSessionTicketTags(ctx, db, te, zerolog.Nop())
	if err != nil {
		t.Fatalf("BackfillSessionTicketTags on real schema: %v", err)
	}
	if tagged != 1 {
		t.Errorf("tagged = %d, want 1", tagged)
	}

	tagsOf := func(sourcePath string) []string {
		t.Helper()
		var tags []string
		if err := db.QueryRowContext(ctx,
			`SELECT COALESCE(tags, '{}') FROM document_views WHERE source_path = $1`, sourcePath,
		).Scan(pq.Array(&tags)); err != nil {
			t.Fatalf("read tags %s: %v", sourcePath, err)
		}
		return tags
	}
	if got := tagsOf("session://untagged"); !slices.Contains(got, "ticket:ABC-123") {
		t.Errorf("untagged doc tags = %v, want ticket:ABC-123", got)
	}
	if got := tagsOf("session://no-ticket"); len(got) != 0 {
		t.Errorf("no-ticket doc tags = %v, want none", got)
	}
	if got := tagsOf("session://other-collection"); len(got) != 0 {
		t.Errorf("non-session doc tags = %v, want none", got)
	}

	again, err := BackfillSessionTicketTags(ctx, db, te, zerolog.Nop())
	if err != nil || again != 0 {
		t.Errorf("second run = (%d, %v), want (0, nil)", again, err)
	}
}
