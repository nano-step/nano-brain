//go:build integration

package harvest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
)

// piLongText renders a message large enough to span several chunks.
func piLongText(tag string) string {
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, "%s paragraph %d talks about the session harvester.\n\n", tag, i)
	}
	return b.String()
}

func writePiSession(t *testing.T, path, id, cwd string, texts ...string) {
	t.Helper()
	lines := []string{piHeaderLine(id, "2026-01-01T10:00:00Z", cwd)}
	for _, text := range texts {
		lines = append(lines, piMessageLine("2026-01-01T10:00:01Z", "user", []map[string]any{piTextBlock(text)}))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func chunkIDsByHash(t *testing.T, ctx context.Context, db *sql.DB, sourcePath string) map[string]uuid.UUID {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT c.content_hash, c.id FROM chunks c JOIN documents d ON d.id = c.document_id WHERE d.source_path = $1`, sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]uuid.UUID{}
	for rows.Next() {
		var hash string
		var id uuid.UUID
		if err := rows.Scan(&hash, &id); err != nil {
			t.Fatal(err)
		}
		out[hash] = id
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPiHarvester_GrownSessionIsRewritten(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	ctx := context.Background()
	file := filepath.Join(dir, "session.jsonl")
	source := piSourcePath("pi-grow")

	writePiSession(t, file, "pi-grow", dir, piLongText("first"))
	h := NewPiHarvester(db, zerolog.Nop(), dir)
	enq := &recordingEnqueuer{}
	if harvested, _, errCount := h.HarvestAll(ctx, enq); harvested != 1 || errCount != 0 {
		t.Fatalf("first cycle: harvested=%d errCount=%d, want 1/0", harvested, errCount)
	}
	before := chunkIDsByHash(t, ctx, db, source)
	if len(before) < 2 {
		t.Fatalf("fixture needs several chunks, got %d", len(before))
	}

	writePiSession(t, file, "pi-grow", dir, piLongText("first"), "APPENDED-LATER")
	enq.ids = nil
	if harvested, _, errCount := h.HarvestAll(ctx, enq); harvested != 1 || errCount != 0 {
		t.Fatalf("second cycle: harvested=%d errCount=%d, want 1/0", harvested, errCount)
	}
	doc, err := q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: source, WorkspaceHash: wsHash})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Content, "APPENDED-LATER") {
		t.Fatal("stored document did not follow the grown session")
	}
	after := chunkIDsByHash(t, ctx, db, source)
	inserted := map[uuid.UUID]bool{}
	kept := 0
	for hash, id := range after {
		old, ok := before[hash]
		if !ok {
			inserted[id] = true
			continue
		}
		kept++
		if old != id {
			t.Errorf("unchanged chunk %s got a new id", hash)
		}
	}
	if kept == 0 || len(inserted) == 0 {
		t.Fatalf("kept=%d inserted=%d, want both above 0", kept, len(inserted))
	}
	if len(enq.ids) != len(inserted) {
		t.Errorf("enqueued %d chunks, want the %d inserted ones", len(enq.ids), len(inserted))
	}
	for _, id := range enq.ids {
		if !inserted[id] {
			t.Errorf("enqueued chunk %s was not inserted by this cycle", id)
		}
	}
}

func piDoc(t *testing.T, q *sqlc.Queries, id, wsHash string) (string, bool) {
	t.Helper()
	doc, err := q.GetDocumentBySourcePath(context.Background(), sqlc.GetDocumentBySourcePathParams{SourcePath: piSourcePath(id), WorkspaceHash: wsHash})
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return doc.Content, true
}

func registerPiWorkspace(t *testing.T, q *sqlc.Queries, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	hash, err := storage.WorkspaceHash(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertWorkspace(context.Background(), sqlc.UpsertWorkspaceParams{Hash: hash, Path: dir, Name: filepath.Base(dir)}); err != nil {
		t.Fatal(err)
	}
	return hash
}

func wantCycle(t *testing.T, h *SessionFileHarvester, harvested, skipped, errCount int) {
	t.Helper()
	gotH, gotS, gotE := h.HarvestAll(context.Background(), nil)
	if gotH != harvested || gotS != skipped || gotE != errCount {
		t.Errorf("harvested=%d skipped=%d errors=%d, want %d/%d/%d", gotH, gotS, gotE, harvested, skipped, errCount)
	}
}

func TestPiHarvester_GrowthLeavesSummaryAlone(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	file := filepath.Join(dir, "session.jsonl")
	writePiSession(t, file, "pi-sum", dir, "hello")
	sum := &persistingSummarizer{q: q}
	h := NewPiHarvester(db, zerolog.Nop(), dir).WithSummarizer(sum)
	wantCycle(t, h, 1, 0, 0)
	before, _ := piDoc(t, q, "pi-sum", wsHash)

	writePiSession(t, file, "pi-sum", dir, "hello", "APPENDED-LATER")
	wantCycle(t, h, 0, 1, 0)
	if after, _ := piDoc(t, q, "pi-sum", wsHash); after != before {
		t.Errorf("summary document changed on growth: %q", after)
	}
	if sum.calls != 1 {
		t.Errorf("summarizer calls = %d, want 1", sum.calls)
	}
}

// A raw document left by a failed or missing summarizer follows its file
// without an LLM call.
func TestPiHarvester_GrownRawSessionIsNotSummarized(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	file := filepath.Join(dir, "session.jsonl")
	writePiSession(t, file, "pi-raw", dir, "hello")
	wantCycle(t, NewPiHarvester(db, zerolog.Nop(), dir), 1, 0, 0)

	sum := &persistingSummarizer{q: q}
	h := NewPiHarvester(db, zerolog.Nop(), dir).WithSummarizer(sum)
	wantCycle(t, h, 0, 1, 0)
	writePiSession(t, file, "pi-raw", dir, "hello", "APPENDED-LATER")
	wantCycle(t, h, 1, 0, 0)
	if content, _ := piDoc(t, q, "pi-raw", wsHash); !strings.Contains(content, "APPENDED-LATER") {
		t.Errorf("raw document did not follow the file: %q", content)
	}
	if sum.calls != 0 {
		t.Errorf("summarizer calls = %d, want 0", sum.calls)
	}
}

func TestPiHarvester_AttributesByHeaderCwd(t *testing.T) {
	db, q, dir, _ := setupSanitizeDB(t)
	sessions := t.TempDir()
	outer := registerPiWorkspace(t, q, filepath.Join(dir, "example-app"))
	inner := registerPiWorkspace(t, q, filepath.Join(dir, "example-app", "nested"))

	writePiSession(t, filepath.Join(sessions, "a", "one.jsonl"), "pi-outer", filepath.Join(dir, "example-app", "src"), "hello")
	writePiSession(t, filepath.Join(sessions, "a", "b", "two.jsonl"), "pi-inner", filepath.Join(dir, "example-app", "nested", "src"), "hello")
	writePiSession(t, filepath.Join(sessions, "three.jsonl"), "pi-outside", t.TempDir(), "hello")
	writePiSession(t, filepath.Join(sessions, "four.jsonl"), "pi-nocwd", "", "hello")
	if err := os.WriteFile(filepath.Join(sessions, "other.jsonl"), []byte(`{"type":"message"}`+"\n[1]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessions, "array.jsonl"), []byte("[1]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(sessions, link); err != nil {
		t.Fatal(err)
	}
	h := NewPiHarvester(db, zerolog.Nop(), link)
	wantCycle(t, h, 2, 4, 0)
	for id, ws := range map[string]string{"pi-outer": outer, "pi-inner": inner} {
		if _, ok := piDoc(t, q, id, ws); !ok {
			t.Errorf("%s is not in its workspace", id)
		}
	}
	var docs int
	if err := db.QueryRow(`SELECT count(*) FROM documents`).Scan(&docs); err != nil {
		t.Fatal(err)
	}
	if docs != 2 {
		t.Errorf("documents = %d, want 2", docs)
	}
}

func TestPiHarvester_RegisterAndResetBetweenCycles(t *testing.T) {
	db, q, _, _ := setupSanitizeDB(t)
	sessions := t.TempDir()
	project := filepath.Join(t.TempDir(), "example-app")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	writePiSession(t, filepath.Join(sessions, "s.jsonl"), "pi-late", project, "hello")
	h := NewPiHarvester(db, zerolog.Nop(), sessions)
	wantCycle(t, h, 0, 1, 0)

	wsHash := registerPiWorkspace(t, q, project)
	wantCycle(t, h, 1, 0, 0)
	wantCycle(t, h, 0, 1, 0)

	if _, err := db.Exec(`DELETE FROM documents WHERE workspace_hash = $1`, wsHash); err != nil {
		t.Fatal(err)
	}
	wantCycle(t, h, 1, 0, 0)
	if _, ok := piDoc(t, q, "pi-late", wsHash); !ok {
		t.Errorf("deleted document did not come back")
	}
}

func TestPiHarvester_NoSessionFiles(t *testing.T) {
	db, _, _, _ := setupSanitizeDB(t)
	empty, other := t.TempDir(), t.TempDir()
	for _, name := range []string{"notes.txt", "data.json"} {
		if err := os.WriteFile(filepath.Join(other, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, sessions := range []string{empty, other} {
		wantCycle(t, NewPiHarvester(db, zerolog.Nop(), sessions), 0, 0, 0)
	}
}

// A header that is not valid JSON, or a session header with no id, is an error:
// there is nothing to key the session on.
func TestPiHarvester_BadHeaderCountsAsError(t *testing.T) {
	db, _, _, _ := setupSanitizeDB(t)
	for name, header := range map[string]string{"invalid json": "not json at all", "no id": `{"type":"session"}`} {
		t.Run(name, func(t *testing.T) {
			sessions := t.TempDir()
			if err := os.WriteFile(filepath.Join(sessions, "bad.jsonl"), []byte(header+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			wantCycle(t, NewPiHarvester(db, zerolog.Nop(), sessions), 0, 0, 1)
		})
	}
}

func TestPiHarvester_UnreadableSubfolderDoesNotStopTheWalk(t *testing.T) {
	db, _, dir, _ := setupSanitizeDB(t)
	sessions := t.TempDir()
	locked := filepath.Join(sessions, "a-locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("permissions are not enforced for this user")
	}
	writePiSession(t, filepath.Join(sessions, "b", "s.jsonl"), "pi-after-locked", dir, "hello")
	wantCycle(t, NewPiHarvester(db, zerolog.Nop(), sessions), 1, 0, 1)
}
