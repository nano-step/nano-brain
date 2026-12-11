package summarize

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
)

func seedWorkspaceForDisk(t *testing.T, q *sqlc.Queries, hash, name string) {
	t.Helper()
	if _, err := q.UpsertWorkspace(context.Background(), sqlc.UpsertWorkspaceParams{
		Hash: hash,
		Name: name,
		Path: "/tmp/disk-test-" + hash,
	}); err != nil {
		t.Fatalf("seed workspace %s: %v", hash, err)
	}
}

func TestPersist_WritesToDisk_WhenEnabled(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	outputDir := t.TempDir()
	ctx := context.Background()
	q := sqlc.New(pgDB)

	seedWorkspaceForDisk(t, q, "test-ws-disk-001", "test-disk-workspace")

	p := NewPersister(pgDB, nil, true, outputDir, zerolog.Nop())
	meta := SessionMetadata{
		Source:        SourceOpenCode,
		SessionID:     "ses_disk001",
		Title:         "My Test Session",
		CreatedAt:     time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC),
		WorkspaceHash: "test-ws-disk-001",
	}
	if err := p.Save(ctx, "# Summary\n\nbody", meta); err != nil {
		t.Fatalf("Save: %v", err)
	}

	expectedPath := BuildDiskPath(outputDir, "test-disk-workspace", "test-ws-disk-001", "opencode", "My Test Session", meta.CreatedAt)
	content, err := os.ReadFile(expectedPath)
	if err != nil {
		t.Fatalf("file not created at %s: %v", expectedPath, err)
	}
	if string(content) != "# Summary\n\nbody" {
		t.Errorf("file content mismatch: got %q", string(content))
	}
}

func TestPersist_NoFile_WhenWriteToDiskDisabled(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	outputDir := t.TempDir()
	ctx := context.Background()
	q := sqlc.New(pgDB)

	seedWorkspaceForDisk(t, q, "test-ws-disk-002", "disk-disabled-workspace")

	p := NewPersister(pgDB, nil, false, outputDir, zerolog.Nop())
	meta := SessionMetadata{
		Source:        SourceOpenCode,
		SessionID:     "ses_nodisk002",
		Title:         "No Disk Session",
		CreatedAt:     time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC),
		WorkspaceHash: "test-ws-disk-002",
	}
	if err := p.Save(ctx, "# Summary\n\nbody", meta); err != nil {
		t.Fatalf("Save: %v", err)
	}

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected no files in outputDir, found %d entries", len(entries))
	}
}

func TestPersist_DBSucceeds_WhenDiskFails(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	ctx := context.Background()
	q := sqlc.New(pgDB)

	seedWorkspaceForDisk(t, q, "test-ws-disk-003", "disk-fail-workspace")

	p := NewPersister(pgDB, nil, true, "/nonexistent/readonly/path/xyz123", zerolog.Nop())
	meta := SessionMetadata{
		Source:        SourceOpenCode,
		SessionID:     "ses_diskfail003",
		Title:         "Disk Fail Session",
		CreatedAt:     time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC),
		WorkspaceHash: "test-ws-disk-003",
	}

	err := p.Save(ctx, "# Summary\n\nbody", meta)
	if err != nil {
		t.Fatalf("Save must return nil even on disk failure, got: %v", err)
	}

	doc, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    "summary://opencode/ses_diskfail003",
		WorkspaceHash: "test-ws-disk-003",
	})
	if err != nil {
		t.Fatalf("DB row not found after disk failure: %v", err)
	}
	if doc.Collection != "sessions" {
		t.Errorf("collection = %q, want sessions", doc.Collection)
	}
}

func TestPersist_Idempotent_SamePathOverwrite(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	outputDir := t.TempDir()
	ctx := context.Background()
	q := sqlc.New(pgDB)

	seedWorkspaceForDisk(t, q, "test-ws-disk-004", "idempotent-workspace")

	p := NewPersister(pgDB, nil, true, outputDir, zerolog.Nop())
	meta := SessionMetadata{
		Source:        SourceOpenCode,
		SessionID:     "ses_idem004",
		Title:         "Idempotent Session",
		CreatedAt:     time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC),
		WorkspaceHash: "test-ws-disk-004",
	}
	body := "# Summary\n\nbody"

	if err := p.Save(ctx, body, meta); err != nil {
		t.Fatalf("first Save: %v", err)
	}
	if err := p.Save(ctx, body, meta); err != nil {
		t.Fatalf("second Save: %v", err)
	}

	expectedPath := BuildDiskPath(outputDir, "idempotent-workspace", "test-ws-disk-004", "opencode", "Idempotent Session", meta.CreatedAt)
	entries, err := filepath.Glob(filepath.Join(filepath.Dir(expectedPath), "*.md"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("expected 1 file, found %d: %v", len(entries), entries)
	}
	content, err := os.ReadFile(expectedPath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if string(content) != body {
		t.Errorf("content mismatch: got %q", string(content))
	}
}

func TestPersist_CollisionDifferentContent(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	outputDir := t.TempDir()
	ctx := context.Background()
	q := sqlc.New(pgDB)

	seedWorkspaceForDisk(t, q, "test-ws-disk-005", "collision-workspace")

	p := NewPersister(pgDB, nil, true, outputDir, zerolog.Nop())
	sharedDate := time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC)

	metaA := SessionMetadata{
		Source:        SourceOpenCode,
		SessionID:     "ses_coll_a005",
		Title:         "Collision Title",
		CreatedAt:     sharedDate,
		WorkspaceHash: "test-ws-disk-005",
	}
	metaB := SessionMetadata{
		Source:        SourceOpenCode,
		SessionID:     "ses_coll_b005",
		Title:         "Collision Title",
		CreatedAt:     sharedDate,
		WorkspaceHash: "test-ws-disk-005",
	}

	if err := p.Save(ctx, "# Summary A\n\nbody A", metaA); err != nil {
		t.Fatalf("Save A: %v", err)
	}
	if err := p.Save(ctx, "# Summary B\n\nbody B", metaB); err != nil {
		t.Fatalf("Save B: %v", err)
	}

	basePath := BuildDiskPath(outputDir, "collision-workspace", "test-ws-disk-005", "opencode", "Collision Title", sharedDate)
	entries, err := filepath.Glob(filepath.Join(filepath.Dir(basePath), "*.md"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 files (original + collision suffix), found %d: %v", len(entries), entries)
	}

	hasBase := false
	hasSuffix := false
	for _, e := range entries {
		if e == basePath {
			hasBase = true
		} else if strings.HasPrefix(filepath.Base(e), strings.TrimSuffix(filepath.Base(basePath), ".md")+"_") {
			hasSuffix = true
		}
	}
	if !hasBase {
		t.Errorf("expected base file %s to exist; files: %v", basePath, entries)
	}
	if !hasSuffix {
		t.Errorf("expected collision-suffixed file; files: %v", entries)
	}
}

// TestPersist_ThreeSameNamedOwnersOfOneSessionKeepTheirOwnExports covers one
// session owned by three workspaces that share a name: each export lands in its
// own folder, a later backfill pass leaves all of them intact, and a legacy
// name-only folder from an earlier version is not touched.
func TestPersist_ThreeSameNamedOwnersOfOneSessionKeepTheirOwnExports(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	outputDir := t.TempDir()
	ctx := context.Background()
	q := sqlc.New(pgDB)
	p := NewPersister(pgDB, nil, true, outputDir, zerolog.Nop())

	legacyDir := filepath.Join(outputDir, "twin-workspace")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyFile := filepath.Join(legacyDir, "2026-05-30--claude-claude-code-session-ses-shared.md")
	if err := os.WriteFile(legacyFile, []byte("legacy export"), 0o600); err != nil {
		t.Fatal(err)
	}

	owners := []string{"aaaaaaaaaaaa-twin-1", "bbbbbbbbbbbb-twin-2", "cccccccccccc-twin-3"}
	for _, h := range owners {
		seedWorkspaceForDisk(t, q, h, "twin-workspace")
		meta := SessionMetadata{
			Source:        SourceClaude,
			SessionID:     "ses-shared",
			Title:         "Claude Code Session ses-shared",
			CreatedAt:     time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC),
			WorkspaceHash: h,
		}
		if err := p.Save(ctx, "# summary for "+h, meta); err != nil {
			t.Fatalf("Save %s: %v", h, err)
		}
	}
	check := func() {
		t.Helper()
		files := map[string]bool{}
		for _, h := range owners {
			meta := SessionMetadata{Source: SourceClaude, SessionID: "ses-shared", Title: "Claude Code Session ses-shared",
				CreatedAt: time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC), WorkspaceHash: h}
			path := BuildDiskPath(outputDir, "twin-workspace", h, "claude", meta.Title, meta.CreatedAt)
			got, err := os.ReadFile(path)
			if err != nil || string(got) != "# summary for "+h {
				t.Fatalf("%s: export = %q, err %v; want its own summary", h, got, err)
			}
			files[path] = true
		}
		if len(files) != 3 {
			t.Fatalf("exports share a path: %v", files)
		}
		if b, err := os.ReadFile(legacyFile); err != nil || string(b) != "legacy export" {
			t.Fatalf("legacy export was touched: %q %v", b, err)
		}
	}
	check()
	for _, h := range owners {
		p.EnsureSummaryOnDisk(ctx, "# summary for "+h, SessionMetadata{Source: SourceClaude, SessionID: "ses-shared",
			Title: "Claude Code Session ses-shared", CreatedAt: time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC), WorkspaceHash: h})
	}
	check()
}

// queueRemoval records a pending export removal the way the harvester does.
func queueRemoval(t *testing.T, p *Persister, hash, name, title string, content []byte) {
	t.Helper()
	if _, err := p.db.Exec(`INSERT INTO pending_export_removals (workspace_hash, workspace_name, source, title, content_sha256) VALUES ($1, $2, 'claude', $3, $4)`,
		hash, name, title, sha256Hex(content)); err != nil {
		t.Fatal(err)
	}
}

func pendingRemovals(t *testing.T, p *Persister) int {
	t.Helper()
	var n int
	if err := p.db.QueryRow(`SELECT count(*) FROM pending_export_removals`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestDrainPendingExportRemovals covers the durable cleanup with real files:
// a removal that succeeds, one deferred while disk export is disabled, and one
// that fails and is retried.
func TestDrainPendingExportRemovals(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	ctx := context.Background()
	const hash = "dddddddddddd-drain"
	title := "Claude Code Session ses-drain"
	content := []byte("# stored summary")
	date := time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC)

	export := func(out string) string {
		path := BuildDiskPath(out, "drain-ws", hash, "claude", title, date)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("removes the export and forgets the entry", func(t *testing.T) {
		out := t.TempDir()
		p := NewPersister(pgDB, nil, true, out, zerolog.Nop())
		path := export(out)
		queueRemoval(t, p, hash, "drain-ws", title, content)
		p.DrainPendingExportRemovals(ctx)
		if _, err := os.Stat(path); err == nil {
			t.Fatal("export still on disk")
		}
		if n := pendingRemovals(t, p); n != 0 {
			t.Fatalf("%d entries still queued", n)
		}
	})

	t.Run("disk export disabled keeps the entry for later", func(t *testing.T) {
		out := t.TempDir()
		off := NewPersister(pgDB, nil, false, out, zerolog.Nop())
		path := export(out)
		queueRemoval(t, off, hash, "drain-ws", title, content)
		off.DrainPendingExportRemovals(ctx)
		if _, err := os.Stat(path); err != nil {
			t.Fatal("export removed although disk export is disabled")
		}
		if n := pendingRemovals(t, off); n != 1 {
			t.Fatalf("queued = %d, want 1", n)
		}
		on := NewPersister(pgDB, nil, true, out, zerolog.Nop())
		on.DrainPendingExportRemovals(ctx)
		if _, err := os.Stat(path); err == nil {
			t.Fatal("export still on disk after disk export was enabled")
		}
		if n := pendingRemovals(t, on); n != 0 {
			t.Fatalf("%d entries still queued", n)
		}
	})

	t.Run("a failed removal is retried", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can remove files from a read-only folder")
		}
		out := t.TempDir()
		p := NewPersister(pgDB, nil, true, out, zerolog.Nop())
		path := export(out)
		queueRemoval(t, p, hash, "drain-ws", title, content)
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		p.DrainPendingExportRemovals(ctx)
		if _, err := os.Stat(path); err != nil {
			t.Fatal("export vanished although the folder was read-only")
		}
		if n := pendingRemovals(t, p); n != 1 {
			t.Fatalf("queued = %d, want 1 (failed removal must stay queued)", n)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p.DrainPendingExportRemovals(ctx)
		if _, err := os.Stat(path); err == nil {
			t.Fatal("export still on disk after retry")
		}
		if n := pendingRemovals(t, p); n != 0 {
			t.Fatalf("%d entries still queued after retry", n)
		}
	})
}

// TestSaveReplacesSummaryInPlaceAndDropsOldChunks: a changed summary keeps the
// document id and leaves none of the previous version's chunks searchable.
func TestSaveReplacesSummaryInPlaceAndDropsOldChunks(t *testing.T) {
	pgDB := setupPersistTestPG(t)
	ctx := context.Background()
	q := sqlc.New(pgDB)
	seedWorkspaceForDisk(t, q, "eeeeeeeeeeee-inplace", "inplace-ws")
	p := NewPersister(pgDB, nil, false, "", zerolog.Nop())
	meta := SessionMetadata{Source: SourceClaude, SessionID: "ses-inplace", Title: "Claude Code Session ses-inplace",
		CreatedAt: time.Date(2026, 5, 30, 12, 0, 0, 0, time.UTC), WorkspaceHash: "eeeeeeeeeeee-inplace"}
	if err := p.Save(ctx, "# first\n\noldphrase", meta); err != nil {
		t.Fatal(err)
	}
	var id1 string
	if err := pgDB.QueryRow(`SELECT id FROM documents WHERE workspace_hash = $1 AND source_path LIKE 'summary://%'`, meta.WorkspaceHash).Scan(&id1); err != nil {
		t.Fatal(err)
	}
	if err := p.Save(ctx, "# second\n\nnewphrase", meta); err != nil {
		t.Fatal(err)
	}
	var id2 string
	var oldChunks, newChunks int
	if err := pgDB.QueryRow(`SELECT id FROM documents WHERE workspace_hash = $1 AND source_path LIKE 'summary://%'`, meta.WorkspaceHash).Scan(&id2); err != nil {
		t.Fatal(err)
	}
	_ = pgDB.QueryRow(`SELECT count(*) FROM chunk_views WHERE document_id = $1 AND content LIKE '%oldphrase%'`, id2).Scan(&oldChunks)
	_ = pgDB.QueryRow(`SELECT count(*) FROM chunk_views WHERE document_id = $1 AND content LIKE '%newphrase%'`, id2).Scan(&newChunks)
	if id1 != id2 || oldChunks != 0 || newChunks == 0 {
		t.Fatalf("id kept = %v, old chunks = %d, new chunks = %d; want kept, 0, >0", id1 == id2, oldChunks, newChunks)
	}
}
