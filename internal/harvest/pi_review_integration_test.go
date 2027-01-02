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

func piContent(t *testing.T, q *sqlc.Queries, id, wsHash string) sqlc.DocumentView {
	t.Helper()
	doc, err := q.GetDocumentBySourcePath(context.Background(), sqlc.GetDocumentBySourcePathParams{SourcePath: piSourcePath(id), WorkspaceHash: wsHash})
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return doc
}

func TestPiHarvester_SubagentRunsAreStoredRaw(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	sessions := t.TempDir()
	folder := filepath.Join(sessions, "--example-app--")
	writePiSession(t, filepath.Join(folder, "main.jsonl"), "pi-main", dir, "hello")
	writePiSession(t, filepath.Join(folder, "2026-01-01T10-00-00-000Z_pi-parent", "ab12", "run-0", "session.jsonl"), "pi-child", dir, "child work")
	writePiSession(t, filepath.Join(folder, "my_notes", "session.jsonl"), "pi-orphan", dir, "other work")

	sum := &persistingSummarizer{q: q}
	wantCycle(t, NewPiHarvester(db, zerolog.Nop(), sessions).WithSummarizer(sum), 3, 0, 0)
	if sum.calls != 1 {
		t.Errorf("summarizer calls = %d, want 1 (the top-level session only)", sum.calls)
	}
	child := piContent(t, q, "pi-child", wsHash)
	for _, tag := range []string{"fallback", "parent-session:pi-parent", "agent:pi-child"} {
		if !slices.Contains(child.Tags, tag) {
			t.Errorf("subagent tags %v miss %q", child.Tags, tag)
		}
	}
	for _, tag := range piContent(t, q, "pi-orphan", wsHash).Tags {
		if strings.HasPrefix(tag, "parent-session:") || strings.HasPrefix(tag, "agent:") {
			t.Errorf("unexpected tag %q without a session folder name", tag)
		}
	}
}

func TestPiHarvester_FollowsSymlinkedSessionFolder(t *testing.T) {
	db, _, dir, _ := setupSanitizeDB(t)
	sessions, elsewhere := t.TempDir(), t.TempDir()
	writePiSession(t, filepath.Join(elsewhere, "s.jsonl"), "pi-linked", dir, "hello")
	if err := os.Symlink(elsewhere, filepath.Join(sessions, "--linked--")); err != nil {
		t.Fatal(err)
	}
	wantCycle(t, NewPiHarvester(db, zerolog.Nop(), sessions), 1, 0, 0)
}

func TestPiHarvester_ChunkBudgetTakesNewestFirst(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	sessions := t.TempDir()
	// Names sort the opposite way from the file times.
	now := time.Now().Truncate(time.Second)
	for i, id := range []string{"pi-a-oldest", "pi-b-middle", "pi-c-newest"} {
		file := filepath.Join(sessions, id+".jsonl")
		writePiSession(t, file, id, dir, piLongText(id))
		when := now.Add(time.Duration(i-10) * time.Hour)
		if err := os.Chtimes(file, when, when); err != nil {
			t.Fatal(err)
		}
	}
	h := NewPiHarvester(db, zerolog.Nop(), sessions)
	h.chunksPerCycle = 1
	for _, id := range []string{"pi-c-newest", "pi-b-middle", "pi-a-oldest"} {
		// The files left for later cycles count as skipped.
		wantCycle(t, h, 1, 2, 0)
		piContent(t, q, id, wsHash)
	}
}

func TestPiHarvester_UpdatedAtIsTheFileTime(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	file := filepath.Join(dir, "s.jsonl")
	h := NewPiHarvester(db, zerolog.Nop(), dir)
	check := func(when time.Time, sum SessionSummarizer, id string) {
		t.Helper()
		if err := os.Chtimes(file, when, when); err != nil {
			t.Fatal(err)
		}
		h.summarizer = sum
		wantCycle(t, h, 1, 0, 0)
		if got := piContent(t, q, id, wsHash).UpdatedAt; !got.Equal(when) {
			t.Errorf("updated_at = %s, want %s", got, when)
		}
	}
	old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	writePiSession(t, file, "pi-old", dir, "hello")
	check(old, nil, "pi-old")
	writePiSession(t, file, "pi-old", dir, "hello", "more")
	check(old.Add(time.Hour), nil, "pi-old")
	writePiSession(t, file, "pi-summed", dir, "hello")
	check(old.Add(2*time.Hour), &persistingSummarizer{q: q}, "pi-summed")

	// A file time in the future would keep the session on top until then.
	writePiSession(t, file, "pi-future", dir, "hello")
	future := time.Now().Add(48 * time.Hour)
	if err := os.Chtimes(file, future, future); err != nil {
		t.Fatal(err)
	}
	h.summarizer = nil
	wantCycle(t, h, 1, 0, 0)
	if got := piContent(t, q, "pi-future", wsHash).UpdatedAt; got.After(time.Now().Add(time.Hour)) {
		t.Errorf("updated_at = %s is in the future", got)
	}
}

func TestPiHarvester_ShortenedFileIsFollowed(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	file := filepath.Join(dir, "s.jsonl")
	h := NewPiHarvester(db, zerolog.Nop(), dir)
	writePiSession(t, file, "pi-short", dir, piLongText("keep"), piLongText("removed"))
	wantCycle(t, h, 1, 0, 0)
	writePiSession(t, file, "pi-short", dir, piLongText("keep"))
	wantCycle(t, h, 1, 0, 0)
	if strings.Contains(piContent(t, q, "pi-short", wsHash).Content, "removed paragraph") {
		t.Error("stored text kept what the file lost")
	}
	var stale int
	if err := db.QueryRow(`SELECT count(*) FROM chunks c JOIN content_blobs b ON b.id = c.blob_id WHERE c.workspace_hash = $1 AND b.content LIKE '%removed paragraph%'`, wsHash).Scan(&stale); err != nil {
		t.Fatal(err)
	}
	if stale != 0 {
		t.Errorf("%d vanished chunks are still searchable", stale)
	}
}

// appendingSummarizer writes to the session while it is being harvested.
type appendingSummarizer struct {
	persistingSummarizer
	during func()
}

func (a *appendingSummarizer) PrepareSummary(context.Context, string, SummaryMeta) (string, error) {
	a.during()
	return "", context.DeadlineExceeded
}

func TestPiHarvester_LinesAppendedDuringAHarvestAreNotLost(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	file := filepath.Join(dir, "s.jsonl")
	writePiSession(t, file, "pi-race", dir, "hello")
	sum := &appendingSummarizer{during: func() { writePiSession(t, file, "pi-race", dir, "hello", "APPENDED-MEANWHILE") }}
	h := NewPiHarvester(db, zerolog.Nop(), dir).WithSummarizer(sum)
	wantCycle(t, h, 1, 0, 0)
	wantCycle(t, h, 1, 0, 0)
	if !strings.Contains(piContent(t, q, "pi-race", wsHash).Content, "APPENDED-MEANWHILE") {
		t.Error("appended line never reached the store")
	}
}

func TestPiHarvester_FailedWriteIsRetried(t *testing.T) {
	db, q, dir, wsHash := setupSanitizeDB(t)
	writePiSession(t, filepath.Join(dir, "s.jsonl"), "pi-retry", dir, "hello")
	h := NewPiHarvester(db, zerolog.Nop(), dir)
	if _, err := db.Exec(`ALTER TABLE chunks ADD CONSTRAINT injected_failure CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	wantCycle(t, h, 0, 0, 1)
	var docs int
	if err := db.QueryRow(`SELECT count(*) FROM documents`).Scan(&docs); err != nil || docs != 0 {
		t.Fatalf("documents after a failed write = %d (err %v), want 0", docs, err)
	}
	if _, err := db.Exec(`ALTER TABLE chunks DROP CONSTRAINT injected_failure`); err != nil {
		t.Fatal(err)
	}
	wantCycle(t, h, 1, 0, 0)
	piContent(t, q, "pi-retry", wsHash)
}

func TestPiHarvester_NewestOfTwoFilesOwnsTheSession(t *testing.T) {
	db, q, dir, _ := setupSanitizeDB(t)
	sessions := t.TempDir()
	older := registerPiWorkspace(t, q, filepath.Join(dir, "older-app"))
	newer := registerPiWorkspace(t, q, filepath.Join(dir, "newer-app"))
	for name, cwd := range map[string]string{"older": filepath.Join(dir, "older-app"), "newer": filepath.Join(dir, "newer-app")} {
		file := filepath.Join(sessions, name+".jsonl")
		writePiSession(t, file, "pi-twice", cwd, name)
		when := time.Now().Add(-time.Hour)
		if name == "older" {
			when = when.Add(-time.Hour)
		}
		if err := os.Chtimes(file, when, when); err != nil {
			t.Fatal(err)
		}
	}
	h := NewPiHarvester(db, zerolog.Nop(), sessions)
	wantCycle(t, h, 1, 1, 0)
	wantCycle(t, h, 0, 2, 0)
	piContent(t, q, "pi-twice", newer)
	if _, ok := piDoc(t, q, "pi-twice", older); ok {
		t.Error("the older file also stored the session")
	}
}
