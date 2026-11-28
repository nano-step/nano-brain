package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/server"
	"github.com/rs/zerolog"
)

type reloadConfigResponse struct {
	Reloaded        []string `json:"reloaded"`
	Unchanged       []string `json:"unchanged"`
	RequiresRestart []string `json:"requires_restart"`
}

func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}
}

// newReloadTestServer builds a server whose startup config is loaded from a
// real (initially empty) YAML file, exactly like production: the same path is
// handed to the reload endpoint, so edits to the file drive every POST.
func newReloadTestServer(t *testing.T) (*server.Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	writeConfigFile(t, path, "")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("load initial config: %v", err)
	}
	s := server.New(cfg, path, &mockPool{}, nil, nil, nil, nil, nil, nil, zerolog.Nop(), "test-v1", 0, nil)
	return s, path
}

// postReloadConfig POSTs /api/reload-config the way the CLI does: no Origin
// or fetch-metadata headers, which the SameOrigin middleware admits.
func postReloadConfig(t *testing.T, s *server.Server) reloadConfigResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/reload-config", nil)
	req.Host = "localhost:3100"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/reload-config: status %d body %s", rec.Code, rec.Body.String())
	}
	var resp reloadConfigResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode reload response: %v", err)
	}
	return resp
}

func hasField(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

const mixedReloadYAML = `logging:
  level: "debug"
harvester:
  claudecode:
    session_dirs:
      - /tmp/cc-sessions-a
`

// Regression for issue #760: a mixed reload (reloadable + restart-required in
// one edit) applies the reloadable half, and applyReloadedConfig replaces
// fullCfg wholesale — so before the fix, a second reload diffed YAML against
// state that had already absorbed the harvester edit and the pending restart
// warning silently disappeared while the daemon kept running the startup
// harvester config.
func TestReloadConfigMixedChangeKeepsRestartPending(t *testing.T) {
	s, path := newReloadTestServer(t)

	writeConfigFile(t, path, mixedReloadYAML)

	first := postReloadConfig(t, s)
	if !hasField(first.Reloaded, "logging.level") {
		t.Errorf("first reload: expected logging.level in reloaded, got %v", first.Reloaded)
	}
	if !hasField(first.RequiresRestart, "harvester.claudecode.session_dirs") {
		t.Errorf("first reload: expected harvester.claudecode.session_dirs in requires_restart, got %v", first.RequiresRestart)
	}

	// No further file edits: the restart-required field must still be
	// reported as pending because the process has not restarted.
	second := postReloadConfig(t, s)
	if !hasField(second.RequiresRestart, "harvester.claudecode.session_dirs") {
		t.Errorf("second reload: harvester.claudecode.session_dirs must still require restart, got %v", second.RequiresRestart)
	}
	if hasField(second.Reloaded, "logging.level") {
		t.Errorf("second reload: logging.level already applied, must not reappear in reloaded, got %v", second.Reloaded)
	}
}

// Editing the file back to the startup values must clear the pending restart
// warning: nothing differs from what the process started with anymore.
func TestReloadConfigRestartWarningClearsWhenFileReverted(t *testing.T) {
	s, path := newReloadTestServer(t)

	writeConfigFile(t, path, mixedReloadYAML)
	first := postReloadConfig(t, s)
	if !hasField(first.RequiresRestart, "harvester.claudecode.session_dirs") {
		t.Fatalf("setup: expected pending restart after mixed edit, got %v", first.RequiresRestart)
	}

	writeConfigFile(t, path, "")
	reverted := postReloadConfig(t, s)
	if len(reverted.RequiresRestart) != 0 {
		t.Errorf("reverted file should clear requires_restart, got %v", reverted.RequiresRestart)
	}
	// The reloadable field flips back through the reloadable path.
	if !hasField(reverted.Reloaded, "logging.level") {
		t.Errorf("expected logging.level in reloaded after revert, got %v", reverted.Reloaded)
	}

	// And it stays clear on subsequent reloads.
	after := postReloadConfig(t, s)
	if len(after.RequiresRestart) != 0 {
		t.Errorf("requires_restart must stay empty once reconciled, got %v", after.RequiresRestart)
	}
}

// A pure reloadable change must never produce a restart warning — not on the
// applying reload, not on any later one.
func TestReloadConfigPureReloadableNeverWarnsRestart(t *testing.T) {
	s, path := newReloadTestServer(t)

	writeConfigFile(t, path, `logging:
  level: "debug"
`)

	first := postReloadConfig(t, s)
	if len(first.RequiresRestart) != 0 {
		t.Errorf("first reload: expected no requires_restart, got %v", first.RequiresRestart)
	}
	if !hasField(first.Reloaded, "logging.level") {
		t.Errorf("first reload: expected logging.level in reloaded, got %v", first.Reloaded)
	}

	second := postReloadConfig(t, s)
	if len(second.RequiresRestart) != 0 {
		t.Errorf("second reload: expected no requires_restart, got %v", second.RequiresRestart)
	}
	if len(second.Reloaded) != 0 {
		t.Errorf("second reload: expected nothing left to reload, got %v", second.Reloaded)
	}
}
