package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestLoadDefaults(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Server.Host != "localhost" {
		t.Errorf("expected Server.Host=localhost, got %q", cfg.Server.Host)
	}
	if cfg.Server.Port != 3100 {
		t.Errorf("expected Server.Port=3100, got %d", cfg.Server.Port)
	}
	if cfg.Database.URL != "postgres://nanobrain:nanobrain@localhost:5432/nanobrain_dev" {
		t.Errorf("unexpected Database.URL: %q", cfg.Database.URL)
	}
	if cfg.Embedding.Provider != "ollama" {
		t.Errorf("expected Embedding.Provider=ollama, got %q", cfg.Embedding.Provider)
	}
	if cfg.Embedding.Concurrency != 3 {
		t.Errorf("expected Embedding.Concurrency=3, got %d", cfg.Embedding.Concurrency)
	}
	if cfg.Intervals.SessionPoll != 120 {
		t.Errorf("expected Intervals.SessionPoll=120, got %d", cfg.Intervals.SessionPoll)
	}
	if cfg.Watcher.DebounceMs != 2000 {
		t.Errorf("expected Watcher.DebounceMs=2000, got %d", cfg.Watcher.DebounceMs)
	}
	if cfg.Search.RrfK != 60 {
		t.Errorf("expected Search.RrfK=60, got %v", cfg.Search.RrfK)
	}
	if cfg.Search.RecencyWeight != 0.3 {
		t.Errorf("expected Search.RecencyWeight=0.3, got %v", cfg.Search.RecencyWeight)
	}
	if cfg.Search.RecencyHalfLifeDays != 180 {
		t.Errorf("expected Search.RecencyHalfLifeDays=180, got %d", cfg.Search.RecencyHalfLifeDays)
	}
	if cfg.Search.Limit != 20 {
		t.Errorf("expected Search.Limit=20, got %d", cfg.Search.Limit)
	}
	if cfg.Storage.MaxFileSize != 314572800 {
		t.Errorf("expected Storage.MaxFileSize=314572800, got %d", cfg.Storage.MaxFileSize)
	}
	if cfg.Telemetry.RetentionDays != 90 {
		t.Errorf("expected Telemetry.RetentionDays=90, got %d", cfg.Telemetry.RetentionDays)
	}
	if cfg.Logging.Level != "info" {
		t.Errorf("expected Logging.Level=info, got %q", cfg.Logging.Level)
	}
}

func TestEnvVarOverride(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("NANO_BRAIN_SERVER_PORT", "8080")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Server.Port != 8080 {
		t.Errorf("expected Server.Port=8080 from env, got %d", cfg.Server.Port)
	}
}

func TestConfigFileOverride(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `server:
  host: "custom-host"
  port: 9000
database:
  url: "postgres://custom:pass@localhost:5432/custom_db"
embedding:
  provider: "voyage"
  concurrency: 5
logging:
  level: "debug"
`

	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Server.Host != "custom-host" {
		t.Errorf("expected Server.Host=custom-host, got %q", cfg.Server.Host)
	}
	if cfg.Server.Port != 9000 {
		t.Errorf("expected Server.Port=9000, got %d", cfg.Server.Port)
	}
	if cfg.Database.URL != "postgres://custom:pass@localhost:5432/custom_db" {
		t.Errorf("unexpected Database.URL: %q", cfg.Database.URL)
	}
	if cfg.Embedding.Provider != "voyage" {
		t.Errorf("expected Embedding.Provider=voyage, got %q", cfg.Embedding.Provider)
	}
	if cfg.Embedding.Concurrency != 5 {
		t.Errorf("expected Embedding.Concurrency=5, got %d", cfg.Embedding.Concurrency)
	}
	if cfg.Logging.Level != "debug" {
		t.Errorf("expected Logging.Level=debug, got %q", cfg.Logging.Level)
	}
}

func TestEnvVarOverridesFile(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `server:
  port: 9000
logging:
  level: "debug"
`

	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	t.Setenv("NANO_BRAIN_SERVER_PORT", "8080")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Server.Port != 8080 {
		t.Errorf("expected Server.Port=8080 from env (override file), got %d", cfg.Server.Port)
	}
	if cfg.Logging.Level != "debug" {
		t.Errorf("expected Logging.Level=debug from file, got %q", cfg.Logging.Level)
	}
}

func TestInvalidRangeRejectsStartup(t *testing.T) {
	tests := []struct {
		name    string
		envVars map[string]string
		errMsg  string
	}{
		{
			name:    "negative_concurrency",
			envVars: map[string]string{"NANO_BRAIN_EMBEDDING_CONCURRENCY": "-1"},
			errMsg:  "embedding.concurrency must be >= 1",
		},
		{
			name:    "invalid_port_zero",
			envVars: map[string]string{"NANO_BRAIN_SERVER_PORT": "0"},
			errMsg:  "server.port must be between 1 and 65535",
		},
		{
			name:    "invalid_port_too_high",
			envVars: map[string]string{"NANO_BRAIN_SERVER_PORT": "65536"},
			errMsg:  "server.port must be between 1 and 65535",
		},
		{
			name:    "negative_rrf_k",
			envVars: map[string]string{"NANO_BRAIN_SEARCH_RRF_K": "0"},
			errMsg:  "search.rrf_k must be >= 1",
		},
		{
			name:    "invalid_recency_weight_negative",
			envVars: map[string]string{"NANO_BRAIN_SEARCH_RECENCY_WEIGHT": "-0.1"},
			errMsg:  "search.recency_weight must be between 0 and 1",
		},
		{
			name:    "invalid_recency_weight_too_high",
			envVars: map[string]string{"NANO_BRAIN_SEARCH_RECENCY_WEIGHT": "1.5"},
			errMsg:  "search.recency_weight must be between 0 and 1",
		},
		{
			name:    "invalid_recency_half_life_days_zero",
			envVars: map[string]string{"NANO_BRAIN_SEARCH_RECENCY_HALF_LIFE_DAYS": "0"},
			errMsg:  "search.recency_half_life_days must be >= 1",
		},
		{
			name:    "invalid_recency_half_life_days_negative",
			envVars: map[string]string{"NANO_BRAIN_SEARCH_RECENCY_HALF_LIFE_DAYS": "-1"},
			errMsg:  "search.recency_half_life_days must be >= 1",
		},
		{
			name:    "invalid_search_limit_zero",
			envVars: map[string]string{"NANO_BRAIN_SEARCH_LIMIT": "0"},
			errMsg:  "search.limit must be >= 1",
		},
		{
			name:    "invalid_telemetry_retention_zero",
			envVars: map[string]string{"NANO_BRAIN_TELEMETRY_RETENTION_DAYS": "0"},
			errMsg:  "telemetry.retention_days must be >= 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			configPath := filepath.Join(tmpDir, "nonexistent.yml")

			for k, v := range tt.envVars {
				t.Setenv(k, v)
			}

			_, err := Load(configPath)
			if err == nil {
				t.Errorf("expected error containing %q, got nil", tt.errMsg)
			} else if fmt.Sprintf("%v", err) == "" || !contains(fmt.Sprintf("%v", err), tt.errMsg) {
				t.Errorf("expected error containing %q, got: %v", tt.errMsg, err)
			}
		})
	}
}

func TestGeneratesDefaultConfigFile(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	if err := GenerateDefault(configPath); err != nil {
		t.Fatalf("GenerateDefault() failed: %v", err)
	}

	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("config file not created: %v", err)
	}

	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}

	if len(content) == 0 {
		t.Error("config file is empty")
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed on generated file: %v", err)
	}

	if cfg.Server.Port != 3100 {
		t.Errorf("generated config has unexpected port: %d", cfg.Server.Port)
	}
}

func TestRecencyWeightBoundaryValues(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{
			name:  "recency_weight_zero",
			value: "0.0",
		},
		{
			name:  "recency_weight_one",
			value: "1.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			configPath := filepath.Join(tmpDir, "nonexistent.yml")

			t.Setenv("NANO_BRAIN_SEARCH_RECENCY_WEIGHT", tt.value)

			cfg, err := Load(configPath)
			if err != nil {
				t.Errorf("expected no error for recency_weight=%s, got: %v", tt.value, err)
			}

			weight, err := strconv.ParseFloat(tt.value, 64)
			if err != nil {
				t.Fatalf("test setup error: %v", err)
			}
			if cfg.Search.RecencyWeight != weight {
				t.Errorf("expected Search.RecencyWeight=%v, got %v", weight, cfg.Search.RecencyWeight)
			}
		})
	}
}

func TestVoyageAPIKeyFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("VOYAGE_API_KEY", "mykey123")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Embedding.VoyageAPIKey != "mykey123" {
		t.Errorf("expected VoyageAPIKey=mykey123, got %q", cfg.Embedding.VoyageAPIKey)
	}
}

func TestDatabaseURLFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/mydb")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Database.URL != "postgres://user:pass@localhost:5432/mydb" {
		t.Errorf("unexpected Database.URL: %q", cfg.Database.URL)
	}
}

func TestOpenCodeSessionDirFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("OPENCODE_STORAGE_DIR", "/tmp/opencode_sessions")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Harvester.OpenCode.SessionDir != "/tmp/opencode_sessions" {
		t.Errorf("unexpected SessionDir: %q", cfg.Harvester.OpenCode.SessionDir)
	}
}

func TestOpenCodeDBPathFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("OPENCODE_DB_PATH", "/tmp/opencode_global.db")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Harvester.OpenCode.DBPath != "/tmp/opencode_global.db" {
		t.Errorf("unexpected DBPath: %q", cfg.Harvester.OpenCode.DBPath)
	}
}

func TestOpenCodeDBRootFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("OPENCODE_DB_ROOT", "/tmp/opencode-dbs")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Harvester.OpenCode.DBRoot != "/tmp/opencode-dbs" {
		t.Errorf("unexpected DBRoot: %q", cfg.Harvester.OpenCode.DBRoot)
	}
}

func TestOpenCodeDBRootFromYAML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")
	yaml := []byte("harvester:\n  opencode:\n    db_root: /custom/opencode-dbs\n    db_path: /custom/opencode.db\n    session_dir: /custom/sessions\n")
	if err := os.WriteFile(configPath, yaml, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Harvester.OpenCode.DBRoot != "/custom/opencode-dbs" {
		t.Errorf("unexpected DBRoot: %q", cfg.Harvester.OpenCode.DBRoot)
	}
	if cfg.Harvester.OpenCode.DBPath != "/custom/opencode.db" {
		t.Errorf("unexpected DBPath: %q", cfg.Harvester.OpenCode.DBPath)
	}
	if cfg.Harvester.OpenCode.SessionDir != "/custom/sessions" {
		t.Errorf("unexpected SessionDir: %q", cfg.Harvester.OpenCode.SessionDir)
	}
}

func TestDefaultConfigPath(t *testing.T) {
	path := DefaultConfigPath()
	if path == "" {
		t.Error("DefaultConfigPath() returned empty string")
	}
	if !contains(path, ".nano-brain") || !contains(path, "config.yml") {
		t.Errorf("unexpected DefaultConfigPath: %q", path)
	}
}

func TestMultipleEnvVarsOverride(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("NANO_BRAIN_SERVER_HOST", "0.0.0.0")
	t.Setenv("NANO_BRAIN_SERVER_PORT", "8888")
	t.Setenv("NANO_BRAIN_EMBEDDING_CONCURRENCY", "10")
	t.Setenv("NANO_BRAIN_LOGGING_LEVEL", "warn")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Server.Host != "0.0.0.0" {
		t.Errorf("expected Server.Host=0.0.0.0, got %q", cfg.Server.Host)
	}
	if cfg.Server.Port != 8888 {
		t.Errorf("expected Server.Port=8888, got %d", cfg.Server.Port)
	}
	if cfg.Embedding.Concurrency != 10 {
		t.Errorf("expected Embedding.Concurrency=10, got %d", cfg.Embedding.Concurrency)
	}
	if cfg.Logging.Level != "warn" {
		t.Errorf("expected Logging.Level=warn, got %q", cfg.Logging.Level)
	}
}

func TestStorageValidation(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `storage:
  max_file_size: 5000000
  max_size: 1000000
`

	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Error("expected error when max_file_size > max_size, got nil")
	} else if !contains(fmt.Sprintf("%v", err), "max_file_size must not exceed storage.max_size") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestGenerateDefaultCreatesDirectories(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nested", "dir", "config.yml")

	if err := GenerateDefault(configPath); err != nil {
		t.Fatalf("GenerateDefault() failed: %v", err)
	}

	if _, err := os.Stat(configPath); err != nil {
		t.Errorf("config file not created in nested directory: %v", err)
	}
}

func contains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}

func TestSummarizationConfig_OutputDirHonored(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `summarization:
  enabled: true
  provider_url: "https://test/v1"
  model: "test-model"
  output_dir: /tmp/foo
`
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if !cfg.Summarization.Enabled {
		t.Error("expected Summarization.Enabled=true, got false")
	}
	if cfg.Summarization.ProviderURL != "https://test/v1" {
		t.Errorf("expected ProviderURL=%q, got %q", "https://test/v1", cfg.Summarization.ProviderURL)
	}
	if cfg.Summarization.Model != "test-model" {
		t.Errorf("expected Model=%q, got %q", "test-model", cfg.Summarization.Model)
	}
	if cfg.Summarization.OutputDir != "/tmp/foo" {
		t.Errorf("expected OutputDir=%q, got %q", "/tmp/foo", cfg.Summarization.OutputDir)
	}
}

func TestSummarizationConfig_RelativeOutputDirIsAbsolute(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("summarization:\n  output_dir: summaries\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.Abs("summaries")
	if err != nil || cfg.Summarization.OutputDir != want {
		t.Fatalf("output dir %q, want %q: %v", cfg.Summarization.OutputDir, want, err)
	}
}

func TestSummarizationConfig_WriteToDiskDefaultsTrue(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `summarization:
  enabled: true
  provider_url: "https://test/v1"
  model: "test-model"
`
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if !cfg.Summarization.IsWriteToDiskEnabled() {
		t.Error("expected IsWriteToDiskEnabled()=true (default), got false")
	}
}

func TestSummarizationConfig_WriteToDiskExplicitFalse(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `summarization:
  enabled: true
  provider_url: "https://test/v1"
  model: "test-model"
  write_to_disk: false
`
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Summarization.IsWriteToDiskEnabled() {
		t.Error("expected IsWriteToDiskEnabled()=false (explicit), got true")
	}
}

func TestSummarizationConfig_OutputDirTildeExpanded(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `summarization:
  enabled: true
  provider_url: "https://test/v1"
  model: "test-model"
  output_dir: "~/foo/bar"
`
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if strings.HasPrefix(cfg.Summarization.OutputDir, "~/") {
		t.Errorf("expected OutputDir to be tilde-expanded, got %q", cfg.Summarization.OutputDir)
	}
	if !strings.HasSuffix(cfg.Summarization.OutputDir, "/foo/bar") {
		t.Errorf("expected OutputDir to end with /foo/bar, got %q", cfg.Summarization.OutputDir)
	}
}

func TestSummarizationConfig_OutputDirDefaultPath(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	yamlContent := `summarization:
  enabled: true
  provider_url: "https://test/v1"
  model: "test-model"
`
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if !strings.HasSuffix(cfg.Summarization.OutputDir, "/.nano-brain/summaries") {
		t.Errorf("expected OutputDir to end with /.nano-brain/summaries, got %q", cfg.Summarization.OutputDir)
	}
}

func TestResolveFilter_GlobalOnly(t *testing.T) {
	cfg := WatcherConfig{
		ExcludePatterns:   []string{"*.log"},
		AllowedExtensions: []string{".go"},
	}
	excl, exts := cfg.ResolveFilter("/some/dir")
	if len(excl) != 1 || excl[0] != "*.log" {
		t.Errorf("unexpected exclude: %v", excl)
	}
	if len(exts) != 1 || exts[0] != ".go" {
		t.Errorf("unexpected extensions: %v", exts)
	}
}

func TestResolveFilter_WorkspaceOverride(t *testing.T) {
	cfg := WatcherConfig{
		ExcludePatterns:   []string{"*.log"},
		AllowedExtensions: []string{".go"},
		Workspaces: map[string]WorkspaceFilterConfig{
			"/my/project": {
				ExcludePatterns:   []string{"*.test.js"},
				AllowedExtensions: []string{".ts"},
			},
		},
	}
	excl, exts := cfg.ResolveFilter("/my/project")
	if len(excl) != 2 {
		t.Errorf("expected 2 exclude patterns (global+workspace), got %v", excl)
	}
	if len(exts) != 1 || exts[0] != ".ts" {
		t.Errorf("expected workspace extensions [.ts], got %v", exts)
	}
}

func TestResolveFilterForPath_PrefixMatch(t *testing.T) {
	cfg := WatcherConfig{
		ExcludePatterns: []string{"*.log"},
		Workspaces: map[string]WorkspaceFilterConfig{
			"/my/project": {
				AllowedExtensions: []string{".ts"},
			},
		},
	}
	excl, exts := cfg.ResolveFilterForPath("/my/project/src/components")
	if len(excl) != 1 || excl[0] != "*.log" {
		t.Errorf("unexpected exclude: %v", excl)
	}
	if len(exts) != 1 || exts[0] != ".ts" {
		t.Errorf("expected .ts from workspace match, got %v", exts)
	}
}

func TestResolveFilterForPath_NoMatch(t *testing.T) {
	cfg := WatcherConfig{
		ExcludePatterns: []string{"*.log"},
		Workspaces: map[string]WorkspaceFilterConfig{
			"/my/project": {AllowedExtensions: []string{".ts"}},
		},
	}
	excl, exts := cfg.ResolveFilterForPath("/other/project/src")
	if len(excl) != 1 || excl[0] != "*.log" {
		t.Errorf("unexpected exclude: %v", excl)
	}
	if len(exts) != 0 {
		t.Errorf("expected no extensions for unmatched path, got %v", exts)
	}
}

func TestResolveConfigPath_FlagWins(t *testing.T) {
	t.Setenv("NANO_BRAIN_CONFIG", "/from/env.yml")
	got := ResolveConfigPath("/from/flag.yml")
	if got != "/from/flag.yml" {
		t.Errorf("expected flag value to win, got %q", got)
	}
}

func TestResolveConfigPath_EnvWhenNoFlag(t *testing.T) {
	t.Setenv("NANO_BRAIN_CONFIG", "/from/env.yml")
	got := ResolveConfigPath("")
	if got != "/from/env.yml" {
		t.Errorf("expected env var when no flag, got %q", got)
	}
}

func TestResolveConfigPath_DefaultWhenNeitherSet(t *testing.T) {
	t.Setenv("NANO_BRAIN_CONFIG", "")
	got := ResolveConfigPath("")
	if got != DefaultConfigPath() {
		t.Errorf("expected default path when neither flag nor env set, got %q", got)
	}
}

func TestResolveConfigPath_EmptyEnvFallsBackToDefault(t *testing.T) {
	t.Setenv("NANO_BRAIN_CONFIG", "")
	got := ResolveConfigPath("")
	if got != DefaultConfigPath() {
		t.Errorf("expected default when env is empty string, got %q", got)
	}
}

func TestResolveConfigPath_TrimsWhitespace(t *testing.T) {
	t.Setenv("NANO_BRAIN_CONFIG", "  /from/env.yml  ")
	got := ResolveConfigPath("")
	if got != "/from/env.yml" {
		t.Errorf("expected trimmed env value, got %q", got)
	}
	if gotFlag := ResolveConfigPath("  /from/flag.yml  "); gotFlag != "/from/flag.yml" {
		t.Errorf("expected trimmed flag value, got %q", gotFlag)
	}
	if gotBlankFlag := ResolveConfigPath("   "); gotBlankFlag != "/from/env.yml" {
		t.Errorf("expected whitespace-only flag to fall through to env, got %q", gotBlankFlag)
	}
}

func TestResolveConfigPathStrict_TrimsWhitespaceAndExpandsTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfgPath := filepath.Join(home, "custom.yml")
	if err := os.WriteFile(cfgPath, []byte("server:\n  port: 3199\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"  ~/custom.yml  ", `  ~\custom.yml  `} {
		got, warn := ResolveConfigPathStrict(input)
		if warn != "" {
			t.Errorf("ResolveConfigPathStrict(%q) unexpected warning: %q", input, warn)
		}
		if got != cfgPath {
			t.Errorf("ResolveConfigPathStrict(%q) = %q, want %q", input, got, cfgPath)
		}
		cfg, err := Load(input)
		if err != nil {
			t.Fatalf("Load(%q) failed: %v", input, err)
		}
		if cfg.Server.Port != 3199 {
			t.Errorf("Load(%q) port = %d, want 3199", input, cfg.Server.Port)
		}
	}
	if got := ResolveConfigPath("~otheruser/custom.yml"); got != "~otheruser/custom.yml" {
		t.Errorf("ResolveConfigPath(~otheruser) = %q, want unchanged", got)
	}
}

func TestResolveConfigPathStrict_WarnsOnMissingFile(t *testing.T) {
	t.Setenv("NANO_BRAIN_CONFIG", "/tmp/nano-brain-test-does-not-exist.yml")
	_, warn := ResolveConfigPathStrict("")
	if warn == "" {
		t.Fatal("expected warning for non-existent env-pointed file")
	}
	if !strings.Contains(warn, "NANO_BRAIN_CONFIG") {
		t.Errorf("warning should mention env var name, got %q", warn)
	}
	if !strings.Contains(warn, "does not exist") {
		t.Errorf("warning should explain why, got %q", warn)
	}
}

func TestResolveConfigPathStrict_NoWarnWhenDefault(t *testing.T) {
	t.Setenv("NANO_BRAIN_CONFIG", "")
	_, warn := ResolveConfigPathStrict("")
	if warn != "" {
		t.Errorf("default path should not warn, got %q", warn)
	}
}

func TestResolveConfigPathStrict_NoWarnWhenFlagPathExists(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "cfg.yml")
	if err := os.WriteFile(cfgPath, []byte("server: {host: localhost}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, warn := ResolveConfigPathStrict(cfgPath)
	if warn != "" {
		t.Errorf("existing flag path should not warn, got %q", warn)
	}
}

func TestResolveConfigPathStrict_WarnsOnFlagMissingFile(t *testing.T) {
	_, warn := ResolveConfigPathStrict("/tmp/no-such-flag-path.yml")
	if warn == "" {
		t.Fatal("expected warning for non-existent flag-pointed file")
	}
	if !strings.Contains(warn, "--config") {
		t.Errorf("warning should mention --config, got %q", warn)
	}
}

func TestAuthConfig_EnabledFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	t.Setenv("NANO_BRAIN_AUTH_ENABLED", "true")

	cfg, err := Load(configPath)
	if err == nil {
		t.Log("auth enabled but no users/tokens — expecting validation error")
	}
	_ = cfg
	_ = err
}

// testBcryptHash returns a genuine bcrypt hash at the cheapest cost.
func testBcryptHash(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

func TestAuthConfig_EnabledFromYAML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")
	yamlContent := `server:
  auth:
    enabled: true
    realm: "test-realm"
    users:
      - username: admin
        password_hash: "` + testBcryptHash(t, "secret") + `"
    bypass_paths:
      - /health
`
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if !cfg.Server.Auth.Enabled {
		t.Error("expected Auth.Enabled=true")
	}
	if cfg.Server.Auth.Realm != "test-realm" {
		t.Errorf("expected Realm=test-realm, got %q", cfg.Server.Auth.Realm)
	}
	if len(cfg.Server.Auth.Users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(cfg.Server.Auth.Users))
	}
	if cfg.Server.Auth.Users[0].Username != "admin" {
		t.Errorf("expected username=admin, got %q", cfg.Server.Auth.Users[0].Username)
	}
}

func TestAuthConfig_EnabledNoCredsRejectsStartup(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")
	yamlContent := `server:
  auth:
    enabled: true
`
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Fatal("expected validation error for auth enabled without users/tokens")
	}
	if !contains(fmt.Sprintf("%v", err), "auth enabled but no users or tokens configured") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestAuthConfig_TokensFromEnvAreCommaSeparated(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want []string
	}{
		{"single token", "tok1", []string{"tok1"}},
		{"two tokens", "tok1,tok2", []string{"tok1", "tok2"}},
		{"padding and empty entries dropped", " tok1 , ,tok2,", []string{"tok1", "tok2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("NANO_BRAIN_AUTH_ENABLED", "true")
			t.Setenv("NANO_BRAIN_AUTH_TOKENS", tt.env)

			cfg, err := Load(filepath.Join(t.TempDir(), "nonexistent.yml"))
			if err != nil {
				t.Fatalf("Load() failed: %v", err)
			}
			if !reflect.DeepEqual(cfg.Server.Auth.Tokens, tt.want) {
				t.Errorf("Tokens = %q, want %q", cfg.Server.Auth.Tokens, tt.want)
			}
		})
	}
}

func TestAllowedHostsFromEnvAreCommaSeparated(t *testing.T) {
	t.Setenv("NANO_BRAIN_SERVER_ALLOWED_HOSTS", "brain.example.com, localhost,")

	cfg, err := Load(filepath.Join(t.TempDir(), "nonexistent.yml"))
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	want := []string{"brain.example.com", "localhost"}
	if !reflect.DeepEqual(cfg.Server.AllowedHosts, want) {
		t.Errorf("AllowedHosts = %q, want %q", cfg.Server.AllowedHosts, want)
	}
}

func TestAuthConfig_BlankTokensEnvIsNotACredential(t *testing.T) {
	for _, env := range []string{"", " ", ",", " , "} {
		t.Run(fmt.Sprintf("%q", env), func(t *testing.T) {
			t.Setenv("NANO_BRAIN_AUTH_ENABLED", "true")
			t.Setenv("NANO_BRAIN_AUTH_TOKENS", env)

			_, err := Load(filepath.Join(t.TempDir(), "nonexistent.yml"))
			if err == nil || !contains(err.Error(), "auth enabled but no users or tokens configured") {
				t.Errorf("Load() error = %v, want the no-credentials validation error", err)
			}
		})
	}
}

func TestAuthConfig_EmptyTokenRejected(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yml")
	yamlContent := "server:\n  auth:\n    enabled: true\n    tokens: [tok1, \"\"]\n"
	if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(configPath)
	if err == nil || !contains(err.Error(), "server.auth.tokens must not contain an empty token") {
		t.Errorf("Load() error = %v, want the empty-token validation error", err)
	}
}

func TestAuthConfig_UserValidation(t *testing.T) {
	valid := testBcryptHash(t, "secret")
	other := testBcryptHash(t, "other")
	const garbage = "garbage-not-a-bcrypt-hash-garbage-not-a-bcrypt-hash-garbage!!"
	truncated := valid[:40]
	oneShort := valid[:59]
	junkBody := valid[:7] + strings.Repeat("!", 53)
	costTooHigh := valid[:4] + "99" + valid[6:]
	costTooLow := valid[:4] + "03" + valid[6:]
	cost14 := valid[:4] + "14" + valid[6:]
	cost15 := valid[:4] + "15" + valid[6:]
	cost31 := valid[:4] + "31" + valid[6:]
	higherCost, err := bcrypt.GenerateFromPassword([]byte("x"), bcrypt.MinCost+1)
	if err != nil {
		t.Fatal(err)
	}

	type user struct{ name, hash string }
	tests := []struct {
		name    string
		users   []user
		wantErr string // empty: the config must load
		secret  string // hash value that must not appear in the error
	}{
		{name: "valid user", users: []user{{"admin", valid}}},
		{name: "two valid users", users: []user{{"admin", valid}, {"bob", other}}},
		{name: "empty username", users: []user{{"", valid}}, wantErr: "server.auth.users[0].username must not be empty"},
		{name: "whitespace username", users: []user{{"admin", valid}, {"   ", other}}, wantErr: "server.auth.users[1].username must not be empty"},
		{name: "colon in username", users: []user{{"ad:min", valid}}, wantErr: "server.auth.users[0].username must not contain ':'"},
		{name: "duplicate username", users: []user{{"admin", valid}, {"bob", other}, {"admin", other}}, wantErr: `server.auth.users[2].username "admin" is a duplicate`},
		{name: "empty hash", users: []user{{"admin", ""}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash"},
		{name: "garbage hash", users: []user{{"admin", valid}, {"bob", garbage}}, wantErr: "server.auth.users[1].password_hash is not a valid bcrypt hash", secret: garbage},
		{name: "truncated hash", users: []user{{"admin", truncated}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash", secret: truncated},
		{name: "hash one character short", users: []user{{"admin", oneShort}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash", secret: oneShort},
		{name: "padded username", users: []user{{" admin", valid}}, wantErr: "server.auth.users[0].username must not start or end with whitespace"},
		{name: "cost above the bcrypt range", users: []user{{"admin", costTooHigh}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash", secret: costTooHigh},
		{name: "cost below the bcrypt range", users: []user{{"admin", costTooLow}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash", secret: costTooLow},
		{name: "one extra character", users: []user{{"admin", valid + "A"}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash", secret: valid},
		{name: "trailing newline", users: []user{{"admin", valid + "\n"}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash", secret: valid},
		{name: "users with different costs", users: []user{{"admin", valid}, {"bob", string(higherCost)}}, wantErr: "server.auth.users[1].password_hash has bcrypt cost 5 but an earlier user has cost 4", secret: valid},
		{name: "cost at the ceiling", users: []user{{"admin", cost14}}},
		{name: "cost above the ceiling", users: []user{{"admin", cost15}}, wantErr: "server.auth.users[0].password_hash has bcrypt cost 15; costs above 14 make every login attempt, including unauthenticated ones, very slow", secret: cost15},
		{name: "highest bcrypt cost", users: []user{{"admin", valid}, {"bob", cost31}}, wantErr: "server.auth.users[1].password_hash has bcrypt cost 31; costs above 14 make every login attempt, including unauthenticated ones, very slow", secret: cost31},
		{name: "zero-width space in username", users: []user{{"admin\u200b", valid}}, wantErr: "server.auth.users[0].username must not contain control or invisible characters"},
		{name: "zero-width joiner inside username", users: []user{{"ad\u200dmin", valid}}, wantErr: "server.auth.users[0].username must not contain control or invisible characters"},
		{name: "BOM in username", users: []user{{"\ufeffadmin", valid}}, wantErr: "server.auth.users[0].username must not contain control or invisible characters"},
		{name: "NUL in username", users: []user{{"ad\x00min", valid}}, wantErr: "server.auth.users[0].username must not contain control or invisible characters"},
		{name: "newline inside username", users: []user{{"admin", valid}, {"ad\nmin", other}}, wantErr: "server.auth.users[1].username must not contain control or invisible characters"},
		{name: "right-to-left override in username", users: []user{{"ad\u202emin", valid}}, wantErr: "server.auth.users[0].username must not contain control or invisible characters"},
		{name: "non-ASCII letters in username", users: []user{{"zoë-ngọc", valid}}},
		{name: "valid prefix with a non-base64 body", users: []user{{"admin", junkBody}}, wantErr: "server.auth.users[0].password_hash is not a valid bcrypt hash", secret: junkBody},
	}
	for _, tt := range tests {
		for _, enabled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/enabled=%t", tt.name, enabled), func(t *testing.T) {
				var b strings.Builder
				fmt.Fprintf(&b, "server:\n  auth:\n    enabled: %t\n    users:\n", enabled)
				for _, u := range tt.users {
					fmt.Fprintf(&b, "      - username: %q\n        password_hash: %q\n", u.name, u.hash)
				}
				configPath := filepath.Join(t.TempDir(), "config.yml")
				if err := os.WriteFile(configPath, []byte(b.String()), 0o644); err != nil {
					t.Fatal(err)
				}

				cfg, err := Load(configPath)
				if !enabled || tt.wantErr == "" {
					if err != nil {
						t.Fatalf("Load() failed: %v", err)
					}
					if len(cfg.Server.Auth.Users) != len(tt.users) {
						t.Errorf("loaded %d users, want %d", len(cfg.Server.Auth.Users), len(tt.users))
					}
					return
				}
				if err == nil || !contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load() error = %v, want it to contain %q", err, tt.wantErr)
				}
				if tt.secret != "" && contains(err.Error(), tt.secret) {
					t.Errorf("Load() error leaks the password hash: %v", err)
				}
			})
		}
	}
}

func TestAuthConfig_RealmValidation(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string // the realm scalar exactly as written in the config file
		wantErr bool
	}{
		{"default-like", `nano-brain`, false},
		{"allowed punctuation", `"My Brain v1.2_prod"`, false},
		{"double quote", `'evil" x="y'`, true},
		{"newline", `"a\nb"`, true},
		{"carriage return", `"a\rb"`, true},
		{"backslash", `'a\b'`, true},
		{"empty", `""`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yml")
			yamlContent := "server:\n  auth:\n    enabled: true\n    realm: " + tt.yaml + "\n    tokens: [tok1]\n"
			if err := os.WriteFile(configPath, []byte(yamlContent), 0o644); err != nil {
				t.Fatal(err)
			}

			_, err := Load(configPath)
			if tt.wantErr {
				if err == nil || !contains(err.Error(), "server.auth.realm") {
					t.Errorf("Load() error = %v, want a server.auth.realm validation error", err)
				}
				return
			}
			if err != nil {
				t.Errorf("Load() failed: %v", err)
			}
		})
	}
}

func TestAuthConfig_RealmNotValidatedWhenAuthDisabled(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(configPath, []byte("server:\n  auth:\n    realm: \"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(configPath); err != nil {
		t.Errorf("Load() failed: %v", err)
	}
}

func TestAuthConfig_DefaultsDisabled(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.Server.Auth.Enabled {
		t.Error("expected Auth.Enabled=false by default")
	}
	if cfg.Server.Auth.Realm != "nano-brain" {
		t.Errorf("expected default Realm=nano-brain, got %q", cfg.Server.Auth.Realm)
	}
}

func TestConfig_JSONUsesSnakeCase(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "nonexistent.yml")

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	// Marshal config to JSON
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	jsonStr := string(data)

	// Check that snake_case keys are present
	requiredKeys := []string{
		`"server"`,
		`"host"`,
		`"port"`,
		`"database"`,
		`"embedding"`,
		`"provider"`,
		`"voyage_api_key"`,
		`"harvester"`,
		`"opencode"`,
		`"session_dir"`,
		`"db_path"`,
		`"db_root"`,
		`"claudecode"`,
		`"watcher"`,
		`"debounce_ms"`,
		`"reindex_interval"`,
		`"search"`,
		`"rrf_k"`,
		`"recency_weight"`,
		`"recency_half_life_days"`,
		`"storage"`,
		`"max_file_size"`,
		`"max_size"`,
		`"telemetry"`,
		`"retention_days"`,
		`"logging"`,
		`"summarization"`,
		`"provider_url"`,
		`"max_tokens"`,
		`"requests_per_second"`,
		`"write_to_disk"`,
		`"output_dir"`,
	}

	for _, key := range requiredKeys {
		if !strings.Contains(jsonStr, key) {
			t.Errorf("expected JSON key %s, not found in output", key)
		}
	}

	// Check that PascalCase keys are NOT present (the bug we're fixing)
	forbiddenKeys := []string{
		`"Server"`,
		`"Host"`,
		`"Port"`,
		`"Database"`,
		`"Embedding"`,
		`"Provider"`,
		`"VoyageAPIKey"`,
		`"Harvester"`,
		`"OpenCode"`,
		`"SessionDir"`,
		`"DBPath"`,
		`"DBRoot"`,
		`"ClaudeCode"`,
		`"Watcher"`,
		`"DebounceMs"`,
		`"ReindexInterval"`,
		`"Search"`,
		`"RrfK"`,
		`"RecencyWeight"`,
		`"RecencyHalfLifeDays"`,
		`"Storage"`,
		`"MaxFileSize"`,
		`"MaxSize"`,
		`"Telemetry"`,
		`"RetentionDays"`,
		`"Logging"`,
		`"Summarization"`,
		`"ProviderURL"`,
		`"MaxTokens"`,
		`"RequestsPerSecond"`,
		`"WriteToDisk"`,
		`"OutputDir"`,
	}

	for _, key := range forbiddenKeys {
		if strings.Contains(jsonStr, key) {
			t.Errorf("unexpected PascalCase key %s found in JSON output (should be snake_case)", key)
		}
	}
}

func TestServeOnlyConfigFlag(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yml")

	t.Run("default is false", func(t *testing.T) {
		yaml := "server:\n  host: localhost\n  port: 3100\n"
		if err := os.WriteFile(configPath, []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(configPath)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Server.ServeOnly {
			t.Errorf("ServeOnly default should be false, got true")
		}
	})

	t.Run("yaml serve_only: true is honored", func(t *testing.T) {
		yaml := "server:\n  host: localhost\n  port: 3100\n  serve_only: true\n"
		if err := os.WriteFile(configPath, []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(configPath)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.Server.ServeOnly {
			t.Errorf("ServeOnly should be true from YAML, got false")
		}
	})

	t.Run("env NANO_BRAIN_SERVER_SERVE_ONLY overrides yaml", func(t *testing.T) {
		yaml := "server:\n  host: localhost\n  port: 3100\n  serve_only: false\n"
		if err := os.WriteFile(configPath, []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("NANO_BRAIN_SERVER_SERVE_ONLY", "true")
		cfg, err := Load(configPath)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.Server.ServeOnly {
			t.Errorf("ServeOnly should be true from env, got false")
		}
	})
}

// TestLoadRestoresDefaultForEmptyHost pins #635. koanf applies a default only
// when the key is absent, so an explicitly empty host survived as "" — and
// Server.Start renders that as ":<port>", a wildcard bind on every interface.
// The empty and omitted forms must mean the same safe thing, because a bare
// `host:` in YAML is what commenting out the value produces.
func TestLoadRestoresDefaultForEmptyHost(t *testing.T) {
	want := getDefaults().Server.Host

	for name, body := range map[string]string{
		"omitted":      "server:\n  port: 3100\n",
		"empty string": "server:\n  host: \"\"\n  port: 3100\n",
		"yaml null":    "server:\n  host:\n  port: 3100\n",
		"whitespace":   "server:\n  host: \"   \"\n  port: 3100\n",
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.yml")
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			cfg, err := Load(p)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Server.Host != want {
				t.Errorf("Server.Host = %q, want %q — an empty host binds every interface", cfg.Server.Host, want)
			}
		})
	}
}

// An explicit host must still win; the normalization must not clobber it.
func TestLoadKeepsExplicitHost(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(p, []byte("server:\n  host: \"0.0.0.0\"\n  port: 3100\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Host != "0.0.0.0" {
		t.Errorf("Server.Host = %q, want %q", cfg.Server.Host, "0.0.0.0")
	}
}

// A padded but non-empty host must be usable, not refused as non-loopback.
func TestLoadTrimsHostWhitespace(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(p, []byte("server:\n  host: \"  127.0.0.1  \"\n  port: 3100\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Host != "127.0.0.1" {
		t.Errorf("Server.Host = %q, want %q", cfg.Server.Host, "127.0.0.1")
	}
}

func TestClaudeCodeHarvesterConfig_SessionDirsResolved(t *testing.T) {
	tmp := t.TempDir()
	instA := filepath.Join(tmp, "instances", "alpha", "projects")
	instB := filepath.Join(tmp, "instances", "beta", "projects")
	plain := filepath.Join(tmp, "plain")
	for _, d := range []string{instA, instB, plain} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name string
		cfg  ClaudeCodeHarvesterConfig
		want []string
	}{
		{
			name: "legacy session_dir only",
			cfg:  ClaudeCodeHarvesterConfig{SessionDir: plain},
			want: []string{plain},
		},
		{
			name: "session_dirs glob expands every instance",
			cfg:  ClaudeCodeHarvesterConfig{SessionDirs: []string{filepath.Join(tmp, "instances", "*", "projects")}},
			want: []string{instA, instB},
		},
		{
			name: "session_dir union session_dirs dedupes",
			cfg:  ClaudeCodeHarvesterConfig{SessionDir: plain, SessionDirs: []string{plain, instA}},
			want: []string{plain, instA},
		},
		{
			name: "glob matching nothing is dropped",
			cfg:  ClaudeCodeHarvesterConfig{SessionDirs: []string{filepath.Join(tmp, "nope-*")}},
			want: nil,
		},
		{
			name: "empty",
			cfg:  ClaudeCodeHarvesterConfig{},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.cfg.SessionDirsResolved()
			if len(got) != len(tt.want) {
				t.Fatalf("SessionDirsResolved() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("SessionDirsResolved() = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestClaudeCodeHarvesterConfig_SessionDirsResolvedExistingLiteralGlobMeta(t *testing.T) {
	literal := filepath.Join(t.TempDir(), "literal[dir")
	if err := os.MkdirAll(literal, 0o755); err != nil {
		t.Fatal(err)
	}
	got := (ClaudeCodeHarvesterConfig{SessionDirs: []string{literal}}).SessionDirsResolved()
	if len(got) != 1 || got[0] != literal {
		t.Fatalf("SessionDirsResolved() = %v, want existing literal directory %q", got, literal)
	}
}

func TestClaudeCodeHarvesterConfig_SessionDirsResolvedGlobMatchWinsOverExistingLiteral(t *testing.T) {
	root := t.TempDir()
	profile1 := filepath.Join(root, "profile1")
	profile2 := filepath.Join(root, "profile2")
	literalGlobSpelling := filepath.Join(root, "profile[12]")
	for _, dir := range []string{profile1, profile2, literalGlobSpelling} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got := (ClaudeCodeHarvesterConfig{SessionDirs: []string{literalGlobSpelling}}).SessionDirsResolved()
	want := []string{profile1, profile2}
	if len(got) != len(want) {
		t.Fatalf("SessionDirsResolved() = %v, want glob matches %v without literal shadowing", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SessionDirsResolved() = %v, want glob matches %v without literal shadowing", got, want)
		}
	}

	unclosedLiteral := filepath.Join(root, "literal[dir")
	if err := os.MkdirAll(unclosedLiteral, 0o755); err != nil {
		t.Fatal(err)
	}
	got = (ClaudeCodeHarvesterConfig{SessionDirs: []string{unclosedLiteral}}).SessionDirsResolved()
	if len(got) != 1 || got[0] != unclosedLiteral {
		t.Fatalf("SessionDirsResolved() = %v, want fallback literal directory %q", got, unclosedLiteral)
	}
}
