//go:build integration

package harvest_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/rs/zerolog"
)

// The production persister must file omp and codex summaries under the same
// source path the harvester looks up.
func TestSessionHarvesters_SummaryUsesTheirSource(t *testing.T) {
	e := newPiEnv(t)
	write := func(path string, lines ...map[string]any) {
		var data []byte
		for _, l := range lines {
			raw, _ := json.Marshal(l)
			data = append(append(data, raw...), '\n')
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	text := []map[string]any{{"type": "input_text", "text": "hello"}}
	omp, codex := t.TempDir(), t.TempDir()
	write(filepath.Join(omp, "s.jsonl"),
		map[string]any{"type": "session", "id": "omp-env", "cwd": e.dir},
		map[string]any{"type": "message", "message": map[string]any{"role": "user", "content": "hello"}})
	write(filepath.Join(codex, "sessions", "s.jsonl"),
		map[string]any{"type": "session_meta", "payload": map[string]any{"id": "codex-env", "cwd": e.dir}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": text}})

	for source, h := range map[string]*harvest.SessionFileHarvester{
		"omp":   harvest.NewOmpHarvester(e.db, zerolog.Nop(), omp),
		"codex": harvest.NewCodexHarvester(e.db, zerolog.Nop(), codex),
	} {
		h.WithSummarizer(e.summarizer)
		e.harvest(h)
		path := "summary://" + source + "/" + source + "-env"
		doc, err := e.q.GetDocumentBySourcePath(context.Background(), sqlc.GetDocumentBySourcePathParams{SourcePath: path, WorkspaceHash: e.wsHash})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		var meta struct {
			Fallback bool `json:"fallback"`
		}
		if err := json.Unmarshal(doc.Metadata.RawMessage, &meta); err != nil || meta.Fallback {
			t.Errorf("%s: stored raw, want a summary (metadata %s)", path, doc.Metadata.RawMessage)
		}
	}
}
