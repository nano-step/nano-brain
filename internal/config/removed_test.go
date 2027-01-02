package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// changedRemovedKeys sets every removed key to something other than its old default.
const changedRemovedKeys = `embedding:
  dimension: 1024
harvester:
  claudecode:
    ticket_patterns: ["X-1"]
  git:
    enabled: true
watcher:
  chunk_overlap: 0
storage:
  max_size: 500
search:
  bm25_language: simple
  pagerank_enabled: true
  pagerank_weight: 0.5
  pagerank_edge_threshold: 5
  entity_boost_enabled: true
  entity_boost_factor: 0.9
code_summarization:
  concurrency: 9
  max_output_tokens: 100
  fallback_model: other-model
intelligence:
  enabled: true
  provider_url: http://llm.invalid
  api_key: SENTINEL-SECRET
  model: other-model
  max_tokens: 1
  concurrency: 1
  consolidation_age: 1
`

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRemovedKeyWarnings_ChangedValues(t *testing.T) {
	path := writeConfig(t, changedRemovedKeys)
	if _, err := Load(path); err != nil {
		t.Fatalf("Load() must still accept removed keys: %v", err)
	}

	warnings := RemovedKeyWarnings(path)
	if len(warnings) != len(removedKeys) {
		t.Fatalf("got %d warnings, want %d: %v", len(warnings), len(removedKeys), warnings)
	}
	all := strings.Join(warnings, "\n")
	for _, key := range removedKeys {
		if strings.Count(all, "config key "+key.path+" ") != 1 {
			t.Errorf("want exactly one warning for %s in %q", key.path, all)
		}
	}
	for _, value := range []string{"SENTINEL-SECRET", "llm.invalid", "other-model"} {
		if strings.Contains(all, value) {
			t.Errorf("warnings must not contain configured values, found %q", value)
		}
	}
}

func TestRemovedKeyWarnings_OldGeneratedFile(t *testing.T) {
	path := filepath.Join("testdata", "config_before_820.yml")
	if _, err := Load(path); err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if got := RemovedKeyWarnings(path); len(got) != 0 {
		t.Errorf("unchanged old file must not warn: %v", got)
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := writeConfig(t, strings.Replace(string(body), "chunk_overlap: 600", "chunk_overlap: 200", 1))
	want := []string{"config key watcher.chunk_overlap no longer does anything and can be removed"}
	if got := RemovedKeyWarnings(changed); !slices.Equal(got, want) {
		t.Errorf("RemovedKeyWarnings() = %v, want %v", got, want)
	}
}

func TestRemovedKeyWarnings_EmptyValuesAndMissingFile(t *testing.T) {
	path := writeConfig(t, "harvester:\n  claudecode:\n    ticket_patterns: []\nintelligence:\n  model: \"\"\n  api_key:\n")
	for _, p := range []string{path, "", filepath.Join(t.TempDir(), "missing.yml")} {
		if got := RemovedKeyWarnings(p); len(got) != 0 {
			t.Errorf("RemovedKeyWarnings(%q) = %v, want none", p, got)
		}
	}
}

func TestNewConfigTemplateHasNoRemovedKeys(t *testing.T) {
	path := writeConfig(t, RenderConfig(RenderOpts{EmbeddingBlock: "embedding:\n  provider: \"\"\n"}))
	k := koanf.New(".")
	if err := k.Load(file.Provider(path), yaml.Parser()); err != nil {
		t.Fatal(err)
	}
	for _, key := range removedKeys {
		if k.Exists(key.path) {
			t.Errorf("template still writes removed key %s", key.path)
		}
	}
}

func TestDatabaseURLPrecedence(t *testing.T) {
	path := writeConfig(t, "database:\n  url: postgres://file/db\n")
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"file only", nil, "postgres://file/db"},
		{"DATABASE_URL beats the file", map[string]string{"DATABASE_URL": "postgres://generic/db"}, "postgres://generic/db"},
		{"NANO_BRAIN_DATABASE_URL beats the file", map[string]string{"NANO_BRAIN_DATABASE_URL": "postgres://own/db"}, "postgres://own/db"},
		{"NANO_BRAIN_DATABASE_URL beats DATABASE_URL", map[string]string{
			"DATABASE_URL":            "postgres://generic/db",
			"NANO_BRAIN_DATABASE_URL": "postgres://own/db",
		}, "postgres://own/db"},
		{"empty NANO_BRAIN_DATABASE_URL leaves the fallback", map[string]string{
			"DATABASE_URL":            "postgres://generic/db",
			"NANO_BRAIN_DATABASE_URL": "",
		}, "postgres://generic/db"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range []string{"DATABASE_URL", "NANO_BRAIN_DATABASE_URL"} {
				t.Setenv(name, "")
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Database.URL != tt.want {
				t.Errorf("Database.URL = %q, want %q", cfg.Database.URL, tt.want)
			}
		})
	}
}
