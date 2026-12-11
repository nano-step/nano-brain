//go:build integration

package harvest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

// TestClaudeDiscoveryCollisionAttribution proves that an encoded-leaf
// collision does not copy ambiguous cwd-less transcripts into every colliding
// workspace, while modern transcripts with cwd still reach the matching one.
func TestClaudeDiscoveryCollisionAttribution(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	ctx := context.Background()

	root := t.TempDir()
	wsAPath := filepath.Join(root, "work space")
	wsBPath := filepath.Join(root, "work-space")
	for _, path := range []string{wsAPath, wsBPath} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	encodedA := EncodeClaudeProjectsDir(wsAPath)
	encodedB := EncodeClaudeProjectsDir(wsBPath)
	if encodedA != encodedB {
		t.Fatalf("test workspace paths do not encode to the same leaf: %q vs %q", encodedA, encodedB)
	}

	baseDir := filepath.Join(root, "projects")
	leafDir := filepath.Join(baseDir, encodedA)
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}

	wsAHash, err := storage.WorkspaceHash(wsAPath)
	if err != nil {
		t.Fatalf("workspace A hash: %v", err)
	}
	wsBHash, err := storage.WorkspaceHash(wsBPath)
	if err != nil {
		t.Fatalf("workspace B hash: %v", err)
	}
	for _, ws := range []struct {
		hash string
		path string
		name string
	}{
		{wsAHash, wsAPath, "collision-a"},
		{wsBHash, wsBPath, "collision-b"},
	} {
		if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: ws.hash, Path: ws.path, Name: ws.name}); err != nil {
			t.Fatalf("register %s: %v", ws.name, err)
		}
	}

	writeTranscript := func(name, cwd string) {
		t.Helper()
		record := map[string]any{
			"type":      "user",
			"timestamp": "2026-01-01T10:00:00Z",
			"message":   map[string]any{"role": "user", "content": name},
		}
		if cwd != "" {
			record["cwd"] = cwd
		}
		line, _ := json.Marshal(record)
		if err := os.WriteFile(filepath.Join(leafDir, name+".jsonl"), append(line, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assertDocumentAbsent := func(workspaceHash, sessionID string) {
		t.Helper()
		_, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
			SourcePath:    "summary://claude/" + sessionID,
			WorkspaceHash: workspaceHash,
		})
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("%s in %s: err = %v, want sql.ErrNoRows", sessionID, workspaceHash, err)
		}
	}

	writeTranscript("ses_legacy", "")
	sum := &countingSummarizer{db: q}
	h := NewClaudeCodeDiscoveryHarvester(db, zerolog.Nop(), func() []string { return []string{baseDir} })
	h.setSummarizer(sum)

	harvested, _, errCount := h.HarvestAll(ctx, nil)
	if harvested != 0 || errCount != 0 {
		t.Fatalf("cwd-less collision harvest = harvested %d errors %d, want 0/0", harvested, errCount)
	}
	if got := sum.calls.Load(); got != 0 {
		t.Fatalf("cwd-less collision summarizer calls = %d, want 0", got)
	}
	assertDocumentAbsent(wsAHash, "ses_legacy")
	assertDocumentAbsent(wsBHash, "ses_legacy")

	writeTranscript("ses_modern", wsBPath)
	harvested, _, errCount = h.HarvestAll(ctx, nil)
	if harvested != 1 || errCount != 0 {
		t.Fatalf("modern collision harvest = harvested %d errors %d, want 1/0", harvested, errCount)
	}
	if got := sum.calls.Load(); got != 1 {
		t.Fatalf("modern collision summarizer calls = %d, want 1", got)
	}
	assertDocumentAbsent(wsAHash, "ses_modern")
	if _, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    "summary://claude/ses_modern",
		WorkspaceHash: wsBHash,
	}); err != nil {
		t.Fatalf("modern transcript missing from matching workspace: %v", err)
	}
}

// TestClaudeDiscoveryMultiCwdSegments proves that a transcript whose records
// span two workspaces (a mid-session `/cd`) is split: each workspace receives
// only the segment that attributes to it, never the other's.
func TestClaudeDiscoveryMultiCwdSegments(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	ctx := context.Background()

	root := t.TempDir()
	wsAPath := filepath.Join(root, "work space")
	wsBPath := filepath.Join(root, "work-space")
	for _, path := range []string{wsAPath, wsBPath} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	encodedA := EncodeClaudeProjectsDir(wsAPath)
	encodedB := EncodeClaudeProjectsDir(wsBPath)
	if encodedA != encodedB {
		t.Fatalf("test workspace paths do not encode to the same leaf: %q vs %q", encodedA, encodedB)
	}

	baseDir := filepath.Join(root, "projects")
	leafDir := filepath.Join(baseDir, encodedA)
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}

	wsAHash, err := storage.WorkspaceHash(wsAPath)
	if err != nil {
		t.Fatalf("workspace A hash: %v", err)
	}
	wsBHash, err := storage.WorkspaceHash(wsBPath)
	if err != nil {
		t.Fatalf("workspace B hash: %v", err)
	}
	for _, ws := range []struct {
		hash string
		path string
		name string
	}{
		{wsAHash, wsAPath, "multicwd-a"},
		{wsBHash, wsBPath, "multicwd-b"},
	} {
		if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: ws.hash, Path: ws.path, Name: ws.name}); err != nil {
			t.Fatalf("register %s: %v", ws.name, err)
		}
	}

	userRecord := func(cwd, text, ts string) map[string]any {
		rec := map[string]any{
			"type":      "user",
			"timestamp": ts,
			"message":   map[string]any{"role": "user", "content": text},
		}
		if cwd != "" {
			rec["cwd"] = cwd
		}
		return rec
	}
	assistantRecord := func(cwd, text, ts string) map[string]any {
		rec := map[string]any{
			"type":      "assistant",
			"timestamp": ts,
			"message": map[string]any{
				"role":    "assistant",
				"content": []map[string]any{{"type": "text", "text": text}},
			},
		}
		if cwd != "" {
			rec["cwd"] = cwd
		}
		return rec
	}
	writeRecords := func(name string, records []map[string]any) {
		t.Helper()
		var buf bytes.Buffer
		for _, rec := range records {
			line, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			buf.Write(line)
			buf.WriteByte('\n')
		}
		if err := os.WriteFile(filepath.Join(leafDir, name+".jsonl"), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assertDocumentAbsent := func(workspaceHash, sessionID string) {
		t.Helper()
		_, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
			SourcePath:    "summary://claude/" + sessionID,
			WorkspaceHash: workspaceHash,
		})
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("%s in %s: err = %v, want sql.ErrNoRows", sessionID, workspaceHash, err)
		}
	}

	// ses_multicwd starts in workspace A and mid-session `/cd`s into workspace
	// B — the second cwd rides on an assistant record to prove cwd capture is
	// not limited to user lines. A gets only the A segment, B only the B one.
	var multi []map[string]any
	for i := 0; i < 3; i++ {
		multi = append(multi,
			userRecord(wsAPath, fmt.Sprintf("working in A %d", i), "2026-01-01T10:00:00Z"),
			assistantRecord(wsAPath, fmt.Sprintf("ack in A %d", i), "2026-01-01T10:00:01Z"))
	}
	for i := 0; i < 3; i++ {
		multi = append(multi,
			userRecord(wsBPath, fmt.Sprintf("now in B after cd %d", i), "2026-01-01T10:01:00Z"),
			assistantRecord(wsBPath, fmt.Sprintf("ack in B %d", i), "2026-01-01T10:01:01Z"))
	}
	writeRecords("ses_multicwd", multi)
	// ses_single stays in workspace A for every record.
	writeRecords("ses_single", []map[string]any{
		userRecord(wsAPath, "hello from A", "2026-01-01T11:00:00Z"),
		assistantRecord(wsAPath, "ack from A", "2026-01-01T11:00:01Z"),
	})

	sum := &countingSummarizer{db: q}
	h := NewClaudeCodeDiscoveryHarvester(db, zerolog.Nop(), func() []string { return []string{baseDir} })
	h.setSummarizer(sum)

	harvested, _, errCount := h.HarvestAll(ctx, nil)
	if harvested != 3 || errCount != 0 {
		t.Fatalf("multi-cwd harvest = harvested %d errors %d, want 3/0 (single in A, multi in A and B)", harvested, errCount)
	}
	if got := sum.calls.Load(); got != 3 {
		t.Fatalf("summarizer calls = %d, want 3", got)
	}
	for _, tc := range []struct {
		ws, session string
	}{{wsAHash, "ses_multicwd"}, {wsBHash, "ses_multicwd"}, {wsAHash, "ses_single"}} {
		if _, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
			SourcePath:    "summary://claude/" + tc.session,
			WorkspaceHash: tc.ws,
		}); err != nil {
			t.Fatalf("%s missing from %s: %v", tc.session, tc.ws, err)
		}
	}
	assertDocumentAbsent(wsBHash, "ses_single")
}
