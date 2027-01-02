//go:build integration

package harvest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
)

func writeSessionLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sessionDoc(t *testing.T, q *sqlc.Queries, source, id, wsHash string) sqlc.DocumentView {
	t.Helper()
	doc, err := q.GetDocumentBySourcePath(context.Background(), sqlc.GetDocumentBySourcePathParams{SourcePath: sessionSourcePath(source, id), WorkspaceHash: wsHash})
	if err != nil {
		t.Fatalf("%s %s: %v", source, id, err)
	}
	return doc
}

func wantSubagent(t *testing.T, doc sqlc.DocumentView, extra ...string) {
	t.Helper()
	for _, tag := range append([]string{"fallback"}, extra...) {
		if !slices.Contains(doc.Tags, tag) {
			t.Errorf("subagent tags %v miss %q", doc.Tags, tag)
		}
	}
}

// A header without a time leaves the first message to date the session.
func TestSessionFileHarvester_TitleAndTimeOfAPiSession(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	sessions := t.TempDir()
	writeSessionLines(t, filepath.Join(sessions, "s.jsonl"),
		jsonLine(map[string]any{"type": "session", "id": "pi-notime", "cwd": dir}),
		piMessageLineAny("2026-01-01T10:00:01Z", "user", []map[string]any{piTextBlock("hello")}))
	sum := &persistingSummarizer{q: q}
	wantCycle(t, NewPiHarvester(db, zerolog.Nop(), sessions).WithSummarizer(sum), 1, 0, 0)
	if want := time.Date(2026, 1, 1, 10, 0, 1, 0, time.UTC); len(sum.metas) != 1 || !sum.metas[0].CreatedAt.Equal(want) || sum.metas[0].Title != "Pi Session pi-notime" {
		t.Errorf("metas = %+v", sum.metas)
	}
	writeSessionLines(t, filepath.Join(sessions, "raw.jsonl"), jsonLine(map[string]any{"type": "session", "id": "pi-raw", "cwd": dir}),
		piMessageLineAny("2026-01-01T10:00:01Z", "user", []map[string]any{piTextBlock("hello")}))
	wantCycle(t, NewPiHarvester(db, zerolog.Nop(), sessions), 1, 1, 0)
	if doc := sessionDoc(t, q, "pi", "pi-raw", wsHash); doc.Title != "Pi Session pi-raw" || !strings.Contains(string(doc.Metadata.RawMessage), `"message_count": 1`) {
		t.Errorf("title=%q metadata=%s", doc.Title, doc.Metadata.RawMessage)
	}
}

func TestOmpHarvester_GrowthAndSubagent(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	sessions := t.TempDir()
	folder := filepath.Join(sessions, "-example-app")
	session := func(id string, texts ...string) []string {
		lines := []string{jsonLine(map[string]any{"type": "title"}), piHeaderLine(id, "2026-01-01T10:00:00Z", dir)}
		for _, text := range texts {
			lines = append(lines, piMessageLineAny("2026-01-01T10:00:01Z", "user", text))
		}
		return lines
	}
	main := filepath.Join(folder, "main.jsonl")
	writeSessionLines(t, main, session("omp-main", "hello")...)
	writeSessionLines(t, filepath.Join(folder, "2026-01-01T10-00-00-000Z_omp-main", "Agent.jsonl"), session("omp-child", "child work")...)
	writeSessionLines(t, filepath.Join(folder, "no-header.jsonl"), jsonLine(map[string]any{"type": "change"}))

	sum := &persistingSummarizer{q: q}
	h := NewOmpHarvester(db, zerolog.Nop(), sessions).WithSummarizer(sum)
	wantCycle(t, h, 2, 1, 0)
	if sum.calls != 1 || sum.metas[0].Source != "omp" {
		t.Fatalf("summarizer metas = %+v, want one from omp", sum.metas)
	}
	wantSubagent(t, sessionDoc(t, q, "omp", "omp-child", wsHash), "omp", "parent-session:omp-main", "agent:omp-child")

	raw := NewOmpHarvester(db, zerolog.Nop(), sessions)
	writeSessionLines(t, filepath.Join(folder, "grow.jsonl"), session("omp-grow", "first")...)
	wantCycle(t, raw, 1, 3, 0)
	writeSessionLines(t, filepath.Join(folder, "grow.jsonl"), session("omp-grow", "first", "APPENDED-LATER")...)
	wantCycle(t, raw, 1, 3, 0)
	if doc := sessionDoc(t, q, "omp", "omp-grow", wsHash); !strings.Contains(doc.Content, "APPENDED-LATER") {
		t.Error("stored document did not follow the grown session")
	}
}

func TestCodexHarvester_GrowthSubagentAndCopiedHistory(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "01", "01")
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{}}}

	main := []string{codexMeta("cx-main", dir, "cli", nil), codexMessage("user", "first")}
	child := []string{
		codexMeta("cx-child", dir, spawn, map[string]any{"branch": "feat/DEV-1234-example"}, "cx-main"),
		codexMeta("cx-main", dir, "cli", nil),
		codexMessage("user", "PARENTWORD"),
	}
	writeSessionLines(t, filepath.Join(day, "main.jsonl"), main...)
	writeSessionLines(t, filepath.Join(day, "child.jsonl"), child...)
	writeSessionLines(t, filepath.Join(home, "archived_sessions", "old.jsonl"), codexMeta("cx-old", dir, "cli", nil), codexMessage("user", "archived"))
	writeSessionLines(t, filepath.Join(day, "packed.jsonl.zst"), "not read")

	h := NewCodexHarvester(db, zerolog.Nop(), home)
	wantCycle(t, h, 2, 1, 0)
	old := sessionDoc(t, q, "codex", "cx-old", wsHash)
	if old.Title != "Codex Session cx-old" || !strings.Contains(string(old.Metadata.RawMessage), `"source": "codex"`) || !strings.Contains(string(old.Metadata.RawMessage), `"message_count": 1`) {
		t.Errorf("title=%q metadata=%s", old.Title, old.Metadata.RawMessage)
	}

	writeSessionLines(t, filepath.Join(day, "main.jsonl"), append(main, codexMessage("assistant", "APPENDED-LATER"))...)
	writeSessionLines(t, filepath.Join(day, "child.jsonl"), append(child, codexTurnStarted(1767261601), codexMessage("assistant", "own work"))...)
	wantCycle(t, h, 2, 1, 0)

	if doc := sessionDoc(t, q, "codex", "cx-main", wsHash); !strings.Contains(doc.Content, "APPENDED-LATER") {
		t.Error("stored document did not follow the grown session")
	}
	doc := sessionDoc(t, q, "codex", "cx-child", wsHash)
	if !strings.Contains(doc.Content, "own work") || strings.Contains(doc.Content, "PARENTWORD") {
		t.Errorf("child content:\n%s", doc.Content)
	}
	wantSubagent(t, doc, "codex", "parent-session:cx-main", "agent:cx-child", "ticket:DEV-1234")

	// Codex compresses old rollouts. The document stays.
	if err := os.Remove(filepath.Join(day, "main.jsonl")); err != nil {
		t.Fatal(err)
	}
	wantCycle(t, h, 0, 2, 0)
	sessionDoc(t, q, "codex", "cx-main", wsHash)

	writeSessionLines(t, filepath.Join(day, "review.jsonl"),
		codexMeta("cx-review", dir, map[string]any{"subagent": "review"}, nil), codexMessage("user", "review this"))
	sum := &persistingSummarizer{q: q}
	wantCycle(t, h.WithSummarizer(sum), 1, 2, 0)
	if sum.calls != 0 {
		t.Errorf("summarizer calls = %d, want 0 for a subagent", sum.calls)
	}
}

func TestCodexHarvester_StuckCopyIsWarnedOnce(t *testing.T) {
	db, _, dir, _ := setupSanitizeDB(t)
	home := t.TempDir()
	path := filepath.Join(home, "sessions", "child.jsonl")
	lines := []string{
		codexMeta("cx-child", dir, "cli", nil),
		codexMeta("cx-main", dir, "cli", nil),
		jsonLine(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "task_started"}}),
	}
	var logs strings.Builder
	h := NewCodexHarvester(db, zerolog.New(&logs), home)
	writeSessionLines(t, path, lines...)
	wantCycle(t, h, 0, 1, 0)
	writeSessionLines(t, path, append(lines, codexMessage("user", "more"))...)
	wantCycle(t, h, 0, 1, 0)
	if got := strings.Count(logs.String(), `"level":"warn"`); got != 1 {
		t.Errorf("warnings = %d, want 1:\n%s", got, logs.String())
	}
}
