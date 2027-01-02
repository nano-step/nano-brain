//go:build integration

package harvest_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/summarize"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

// piEnv is a workspace and one pi session, with the production summarizer over
// a real Persister that exports to disk.
type piEnv struct {
	t          *testing.T
	db         *sql.DB
	q          *sqlc.Queries
	dir, out   string
	wsHash     string
	persister  *summarize.Persister
	summarizer *summarize.HarvestSummarizer
}

func newPiEnv(t *testing.T) *piEnv {
	t.Helper()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	e := &piEnv{t: t, db: db, q: sqlc.New(db), dir: t.TempDir(), out: t.TempDir()}
	e.wsHash = e.register(e.dir, "example-app")
	e.persister = summarize.NewPersister(db, nil, true, e.out, zerolog.Nop())
	e.summarizer = summarize.NewHarvestSummarizer(summarize.NewPipeline(echoLLM{}, nil, 1, zerolog.Nop()), e.persister, zerolog.Nop())
	return e
}

func (e *piEnv) register(dir, name string) string {
	e.t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	hash, err := storage.WorkspaceHash(dir)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.q.UpsertWorkspace(context.Background(), sqlc.UpsertWorkspaceParams{Hash: hash, Path: dir, Name: name}); err != nil {
		e.t.Fatal(err)
	}
	return hash
}

func (e *piEnv) session(cwd string, texts ...string) {
	e.t.Helper()
	lines := []any{map[string]any{"type": "session", "id": "pi-env", "timestamp": "2026-01-01T10:00:00Z", "cwd": cwd}}
	for _, text := range texts {
		lines = append(lines, map[string]any{"type": "message", "timestamp": "2026-01-01T10:00:01Z",
			"message": map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": text}}}})
	}
	var b strings.Builder
	for _, l := range lines {
		raw, _ := json.Marshal(l)
		fmt.Fprintf(&b, "%s\n", raw)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "s.jsonl"), []byte(b.String()), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *piEnv) harvest(h *harvest.SessionFileHarvester) {
	e.t.Helper()
	if _, _, errCount := h.HarvestAll(context.Background(), nil); errCount != 0 {
		e.t.Fatalf("harvest errors = %d", errCount)
	}
}

func (e *piEnv) doc(wsHash string) (sqlc.DocumentView, error) {
	return e.q.GetDocumentBySourcePath(context.Background(), sqlc.GetDocumentBySourcePathParams{SourcePath: "summary://pi/pi-env", WorkspaceHash: wsHash})
}

func (e *piEnv) exports() []string {
	e.t.Helper()
	var out []string
	if err := filepath.WalkDir(e.out, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		out = append(out, string(data))
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *piEnv) forcedSummary() summarize.SessionMetadata {
	return summarize.SessionMetadata{Source: "pi", SessionID: "pi-env", Title: "Pi Session pi-env", CreatedAt: time.Now(), WorkspaceHash: e.wsHash}
}

func (e *piEnv) wantSummary() {
	e.t.Helper()
	doc, err := e.doc(e.wsHash)
	if err != nil {
		e.t.Fatal(err)
	}
	if doc.Content != "FORCED SUMMARY" {
		e.t.Errorf("summary was overwritten: %q", doc.Content)
	}
}

// A forced summary commits while a refresh of the same raw document is waiting
// to write.
func TestPiHarvester_SummaryWrittenDuringRefreshIsKept(t *testing.T) {
	e := newPiEnv(t)
	ctx := context.Background()
	e.session(e.dir, "hello")
	e.harvest(harvest.NewPiHarvester(e.db, zerolog.Nop(), e.dir))
	e.session(e.dir, "hello", "grown")

	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	after, err := e.persister.SaveInTx(ctx, tx, "FORCED SUMMARY", e.forcedSummary())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int)
	go func() {
		_, _, errCount := harvest.NewPiHarvester(e.db, zerolog.Nop(), e.dir).HarvestAll(ctx, nil)
		done <- errCount
	}()
	// Wait until the harvester has read the raw document and is blocked.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := e.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted AND locktype = 'advisory' AND classid = hashtext($1)::oid)`, e.wsHash).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("harvester never blocked")
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	after()
	if errCount := <-done; errCount != 0 {
		t.Fatalf("harvest errors = %d", errCount)
	}
	e.wantSummary()
}

// forcedDuringFailure saves a summary by another route and then fails, so the
// harvester goes on to its raw fallback.
type forcedDuringFailure struct {
	*summarize.HarvestSummarizer
	e *piEnv
}

func (f forcedDuringFailure) PrepareSummary(ctx context.Context, _ string, _ harvest.SummaryMeta) (string, error) {
	if err := f.e.persister.Save(ctx, "FORCED SUMMARY", f.e.forcedSummary()); err != nil {
		return "", err
	}
	return "", context.DeadlineExceeded
}

func TestPiHarvester_RawFallbackKeepsASummaryWrittenMeanwhile(t *testing.T) {
	e := newPiEnv(t)
	e.session(e.dir, "hello")
	e.harvest(harvest.NewPiHarvester(e.db, zerolog.Nop(), e.dir).WithSummarizer(forcedDuringFailure{e.summarizer, e}))
	e.wantSummary()
}

func TestPiHarvester_RewriteRemovesTheOldExport(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queued=%v", queued), func(t *testing.T) {
			e := newPiEnv(t)
			cleanup := summarize.NewExportCleanup(e.db, e.out, zerolog.Nop())
			e.session(e.dir, "hello")
			e.harvest(harvest.NewPiHarvester(e.db, zerolog.Nop(), e.dir))
			h := harvest.NewPiHarvester(e.db, zerolog.Nop(), e.dir).WithSummarizer(e.summarizer)
			if queued {
				h.WithExportCleanup(cleanup)
			}
			e.harvest(h) // exports the stored raw document
			e.session(e.dir, "hello", "grown")
			e.harvest(h)
			if err := cleanup.Drain(context.Background()); err != nil {
				t.Fatal(err)
			}
			e.harvest(h) // exports the rewritten one
			got := e.exports()
			if len(got) != 1 || !strings.Contains(got[0], "grown") {
				t.Errorf("exports = %d %q, want only the latest", len(got), got)
			}
		})
	}
}

func TestPiHarvester_NewOwnerRemovesTheOldDocument(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queued=%v", queued), func(t *testing.T) {
			e := newPiEnv(t)
			cleanup := summarize.NewExportCleanup(e.db, e.out, zerolog.Nop())
			nested := filepath.Join(e.dir, "nested")
			if err := os.MkdirAll(nested, 0o755); err != nil {
				t.Fatal(err)
			}
			e.session(nested, "hello")
			h := harvest.NewPiHarvester(e.db, zerolog.Nop(), e.dir).WithSummarizer(e.summarizer)
			if queued {
				h.WithExportCleanup(cleanup)
			}
			e.harvest(h)
			inner := e.register(nested, "nested-app")
			e.harvest(h)
			if err := cleanup.Drain(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := e.doc(e.wsHash); err == nil {
				t.Error("the old workspace still holds the session")
			}
			if _, err := e.doc(inner); err != nil {
				t.Errorf("new owner: %v", err)
			}
			if got := e.exports(); len(got) != 1 {
				t.Errorf("exports = %d, want 1", len(got))
			}
		})
	}
}
