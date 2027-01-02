package config

import (
	"os"
	"path/filepath"
	"testing"
)

func validDefaults() *Config {
	return getDefaults()
}

func writeYAML(t *testing.T, dir, content string) string {
	t.Helper()
	p := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write yaml: %v", err)
	}
	return p
}

func TestReloadNoChanges(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, "")

	_, result, err := Reload(path, current, current)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Reloaded) != 0 {
		t.Errorf("expected 0 reloaded, got %v", result.Reloaded)
	}
	if len(result.RequiresRestart) != 0 {
		t.Errorf("expected 0 requires_restart, got %v", result.RequiresRestart)
	}
	if len(result.Unchanged) == 0 {
		t.Error("expected non-empty unchanged list")
	}
}

func TestReloadReloadableChange(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, `search:
  rrf_k: 80
  recency_weight: 0.3
  recency_half_life_days: 180
  limit: 20
`)

	newCfg, result, err := Reload(path, current, current)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if newCfg.Search.RrfK != 80 {
		t.Errorf("expected new RrfK=80, got %v", newCfg.Search.RrfK)
	}
	found := false
	for _, s := range result.Reloaded {
		if s == "search.rrf_k" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected search.rrf_k in reloaded, got %v", result.Reloaded)
	}
	if len(result.RequiresRestart) != 0 {
		t.Errorf("expected 0 requires_restart, got %v", result.RequiresRestart)
	}
}

func TestReloadNonReloadableChange(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, `server:
  host: "0.0.0.0"
  port: 3100
`)

	_, result, err := Reload(path, current, current)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	found := false
	for _, s := range result.RequiresRestart {
		if s == "server.host" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected server.host in requires_restart, got %v", result.RequiresRestart)
	}
}

func TestReloadInvalidYAML(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, `server:
  port: -1
`)

	_, _, err := Reload(path, current, current)
	if err == nil {
		t.Fatal("expected error for invalid config, got nil")
	}
}

func TestReloadMixedChanges(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, `server:
  host: "0.0.0.0"
  port: 3100
search:
  rrf_k: 100
  recency_weight: 0.5
  recency_half_life_days: 180
  limit: 20
logging:
  level: "debug"
`)

	_, result, err := Reload(path, current, current)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	restartSet := make(map[string]bool)
	for _, s := range result.RequiresRestart {
		restartSet[s] = true
	}
	reloadedSet := make(map[string]bool)
	for _, s := range result.Reloaded {
		reloadedSet[s] = true
	}

	if !restartSet["server.host"] {
		t.Errorf("server.host should require restart")
	}
	if !reloadedSet["search.rrf_k"] {
		t.Errorf("search.rrf_k should be reloaded")
	}
	if !reloadedSet["search.recency_weight"] {
		t.Errorf("search.recency_weight should be reloaded")
	}
	if !reloadedSet["logging.level"] {
		t.Errorf("logging.level should be reloaded")
	}
}

func TestReloadPhantomFieldsRequireRestart(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, `embedding:
  concurrency: 10
  provider: "ollama"
  url: "http://localhost:11434"
  model: "nomic-embed-text"
storage:
  max_file_size: 500000000
watcher:
  debounce_ms: 5000
  reindex_interval: 600
intervals:
  session_poll: 60
`)

	_, result, err := Reload(path, current, current)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	restartSet := make(map[string]bool)
	for _, s := range result.RequiresRestart {
		restartSet[s] = true
	}
	reloadedSet := make(map[string]bool)
	for _, s := range result.Reloaded {
		reloadedSet[s] = true
	}

	for _, field := range []string{
		"embedding.concurrency",
		"storage.max_file_size",
		"watcher.debounce_ms",
		"watcher.reindex_interval",
		"intervals.session_poll",
	} {
		if !restartSet[field] {
			t.Errorf("%s should require restart, reloaded=%v restart=%v", field, result.Reloaded, result.RequiresRestart)
		}
		if reloadedSet[field] {
			t.Errorf("%s should NOT be in reloaded", field)
		}
	}
}

func TestReloadInvalidLoggingLevel(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, `logging:
  level: "banana"
`)

	_, _, err := Reload(path, current, current)
	if err == nil {
		t.Fatal("expected error for invalid logging.level, got nil")
	}
}

func TestReloadFileNotFound(t *testing.T) {
	current := validDefaults()
	path := "/nonexistent/path/config.yml"

	_, result, err := Reload(path, current, current)
	if err != nil {
		t.Fatalf("file-not-found should not error (defaults used): %v", err)
	}
	if len(result.Reloaded) != 0 {
		t.Errorf("expected no reloaded changes for missing file, got %v", result.Reloaded)
	}
}

func inList(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// Regression for issue #760: a mixed reload applies the reloadable half and
// the server replaces its current config wholesale, so the second reload
// diffs against state that has already absorbed the restart-required edit.
// Diffing restart-required fields against the startup baseline keeps the
// warning alive until the file matches startup again.
func TestReloadRestartRequiredSurvivesWholesaleApply(t *testing.T) {
	dir := t.TempDir()
	startup := validDefaults()
	path := writeYAML(t, dir, `logging:
  level: "debug"
harvester:
  claudecode:
    session_dirs:
      - /tmp/cc-sessions-a
`)

	// First reload: current == startup because nothing has been applied yet.
	appliedCfg, first, err := Reload(path, startup, startup)
	if err != nil {
		t.Fatalf("first reload: %v", err)
	}
	if !inList(first.Reloaded, "logging.level") {
		t.Errorf("first reload: expected logging.level in reloaded, got %v", first.Reloaded)
	}
	if !inList(first.RequiresRestart, "harvester.claudecode.session_dirs") {
		t.Errorf("first reload: expected harvester.claudecode.session_dirs in requires_restart, got %v", first.RequiresRestart)
	}

	// The server applies the reloadable half by replacing its current config
	// wholesale — appliedCfg now contains the new session_dirs value even
	// though the running harvester is still bound to the startup one.
	_, result2, err := Reload(path, appliedCfg, startup)
	if err != nil {
		t.Fatalf("second reload: %v", err)
	}
	if !inList(result2.RequiresRestart, "harvester.claudecode.session_dirs") {
		t.Errorf("second reload: harvester.claudecode.session_dirs must still require restart, got %v", result2.RequiresRestart)
	}
	if inList(result2.Reloaded, "logging.level") {
		t.Errorf("second reload: logging.level already applied, must not reappear in reloaded, got %v", result2.Reloaded)
	}
}

// Editing the file back to the startup values clears the pending restart
// warning because nothing actually differs from what the process runs with.
func TestReloadRestartRequiredReconcilesWhenFileReverted(t *testing.T) {
	dir := t.TempDir()
	startup := validDefaults()
	path := writeYAML(t, dir, `logging:
  level: "debug"
harvester:
  claudecode:
    session_dirs:
      - /tmp/cc-sessions-a
`)

	appliedCfg, _, err := Reload(path, startup, startup)
	if err != nil {
		t.Fatalf("first reload: %v", err)
	}

	// Revert the file to the startup content (all defaults).
	writeYAML(t, dir, "")

	_, result, err := Reload(path, appliedCfg, startup)
	if err != nil {
		t.Fatalf("revert reload: %v", err)
	}
	if len(result.RequiresRestart) != 0 {
		t.Errorf("reverted file should clear requires_restart, got %v", result.RequiresRestart)
	}
	// logging.level flips back to the startup value through the reloadable
	// path: file says info, current state still has debug applied.
	if !inList(result.Reloaded, "logging.level") {
		t.Errorf("expected logging.level in reloaded after revert, got %v", result.Reloaded)
	}
}

// A pure reloadable change must never produce a restart warning, on the
// first reload or on any subsequent one.
func TestReloadPureReloadableNeverRequiresRestart(t *testing.T) {
	dir := t.TempDir()
	startup := validDefaults()
	path := writeYAML(t, dir, `logging:
  level: "debug"
`)

	appliedCfg, first, err := Reload(path, startup, startup)
	if err != nil {
		t.Fatalf("first reload: %v", err)
	}
	if len(first.RequiresRestart) != 0 {
		t.Errorf("first reload: expected no requires_restart, got %v", first.RequiresRestart)
	}

	_, second, err := Reload(path, appliedCfg, startup)
	if err != nil {
		t.Fatalf("second reload: %v", err)
	}
	if len(second.RequiresRestart) != 0 {
		t.Errorf("second reload: expected no requires_restart, got %v", second.RequiresRestart)
	}
	if len(second.Reloaded) != 0 {
		t.Errorf("second reload: expected nothing left to reload, got %v", second.Reloaded)
	}
}

// A nil baseline falls back to single-baseline behavior (diff everything
// against current), so existing single-argument callers degrade gracefully.
func TestReloadNilBaselineFallsBackToCurrent(t *testing.T) {
	dir := t.TempDir()
	current := validDefaults()
	path := writeYAML(t, dir, `server:
  host: "0.0.0.0"
  port: 3100
`)

	_, result, err := Reload(path, current, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !inList(result.RequiresRestart, "server.host") {
		t.Errorf("expected server.host in requires_restart, got %v", result.RequiresRestart)
	}
}

func TestReloadReportsSessionHarvesterSwitches(t *testing.T) {
	path := writeYAML(t, t.TempDir(), `harvester:
  pi:
    enabled: true
  omp:
    enabled: true
  codex:
    enabled: true
`)
	startup := validDefaults()
	_, result, err := Reload(path, startup, startup)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"harvester.pi.enabled", "harvester.omp.enabled", "harvester.codex.enabled"} {
		if !inList(result.RequiresRestart, key) {
			t.Errorf("requires_restart = %v, want %s", result.RequiresRestart, key)
		}
	}
}
