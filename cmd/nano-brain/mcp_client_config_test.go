package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestBuildWorkspaceURL(t *testing.T) {
	got := buildWorkspaceURL("http://localhost:3100/mcp", "nano-brain")
	want := "http://localhost:3100/mcp?workspace=nano-brain"
	if got != want {
		t.Errorf("buildWorkspaceURL() = %q, want %q", got, want)
	}
}

func TestBuildWorkspaceURL_EscapesSpecialChars(t *testing.T) {
	got := buildWorkspaceURL("http://localhost:3100/mcp", "my project")
	want := "http://localhost:3100/mcp?workspace=my+project"
	if got != want {
		t.Errorf("buildWorkspaceURL() = %q, want %q (space must be escaped)", got, want)
	}
	if parsed, err := url.Parse(got); err != nil || parsed.Query().Get("workspace") != "my project" {
		t.Errorf("buildWorkspaceURL() produced an unparseable/incorrect URL: %q (err=%v)", got, err)
	}
}

// Bot-review regression: a base URL that already carries a query string
// (e.g. a custom NANO_BRAIN_MCP_URL=".../mcp?token=abc" in a VPS/team
// setup) must get an &-joined workspace param, not a malformed double-"?".
func TestBuildWorkspaceURL_PreservesExistingQueryString(t *testing.T) {
	got := buildWorkspaceURL("http://localhost:3100/mcp?token=abc", "nano-brain")
	parsed, err := url.Parse(got)
	if err != nil {
		t.Fatalf("buildWorkspaceURL produced an unparseable URL: %q (err=%v)", got, err)
	}
	if strings.Count(got, "?") != 1 {
		t.Errorf("buildWorkspaceURL() = %q, want exactly one '?' (existing query preserved, not double-appended)", got)
	}
	if parsed.Query().Get("token") != "abc" {
		t.Errorf("buildWorkspaceURL() = %q, lost the existing token= query param", got)
	}
	if parsed.Query().Get("workspace") != "nano-brain" {
		t.Errorf("buildWorkspaceURL() = %q, missing workspace= query param", got)
	}
}

func TestMergeJSONMCPEntry_CreatesNewFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".mcp.json")
	entry := map[string]any{"type": "http", "url": "http://localhost:3100/mcp?workspace=foo"}

	changed, oldURL, err := mergeJSONMCPEntry(configPath, "mcpServers", entry)
	if err != nil {
		t.Fatalf("mergeJSONMCPEntry() error = %v", err)
	}
	if !changed {
		t.Error("mergeJSONMCPEntry() changed = false, want true (new file)")
	}
	if oldURL != "" {
		t.Errorf("mergeJSONMCPEntry() oldURL = %q, want \"\" (no prior entry)", oldURL)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read written config: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal written config: %v", err)
	}
	servers, ok := raw["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("mcpServers section missing or wrong type: %#v", raw["mcpServers"])
	}
	nb, ok := servers["nano-brain"].(map[string]any)
	if !ok {
		t.Fatalf("nano-brain entry missing or wrong type: %#v", servers["nano-brain"])
	}
	if nb["type"] != "http" {
		t.Errorf("nano-brain.type = %v, want http", nb["type"])
	}
}

func TestMergeJSONMCPEntry_PreservesUnrelatedKeys(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".mcp.json")
	initial := `{
  "mcpServers": {
    "other-server": {"type": "stdio", "command": "some-cmd"}
  },
  "unrelatedTopLevelKey": "keep-me"
}`
	if err := os.WriteFile(configPath, []byte(initial), 0o644); err != nil {
		t.Fatalf("write initial config: %v", err)
	}

	entry := map[string]any{"type": "http", "url": "http://localhost:3100/mcp?workspace=foo"}
	if _, _, err := mergeJSONMCPEntry(configPath, "mcpServers", entry); err != nil {
		t.Fatalf("mergeJSONMCPEntry() error = %v", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read written config: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal written config: %v", err)
	}
	if raw["unrelatedTopLevelKey"] != "keep-me" {
		t.Errorf("unrelatedTopLevelKey = %v, want keep-me", raw["unrelatedTopLevelKey"])
	}
	servers, ok := raw["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("mcpServers section missing: %#v", raw)
	}
	other, ok := servers["other-server"].(map[string]any)
	if !ok {
		t.Fatalf("other-server entry dropped: %#v", servers)
	}
	if other["command"] != "some-cmd" {
		t.Errorf("other-server.command = %v, want some-cmd", other["command"])
	}
	if _, ok := servers["nano-brain"]; !ok {
		t.Error("nano-brain entry was not added")
	}
}

func TestMergeJSONMCPEntry_Idempotent(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".mcp.json")
	entry := map[string]any{"type": "http", "url": "http://localhost:3100/mcp?workspace=foo"}

	if _, _, err := mergeJSONMCPEntry(configPath, "mcpServers", entry); err != nil {
		t.Fatalf("first merge error = %v", err)
	}
	firstBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read after first merge: %v", err)
	}

	changed, _, err := mergeJSONMCPEntry(configPath, "mcpServers", entry)
	if err != nil {
		t.Fatalf("second merge error = %v", err)
	}
	if changed {
		t.Error("second mergeJSONMCPEntry() changed = true, want false (idempotent)")
	}
	secondBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read after second merge: %v", err)
	}
	if string(firstBytes) != string(secondBytes) {
		t.Errorf("file bytes differ after idempotent re-run:\nfirst:  %s\nsecond: %s", firstBytes, secondBytes)
	}
}

// WR-01 regression: a pre-existing, loosely-permissioned config file keeps
// its mode unless the entry may carry a credential, in which case it is
// tightened to 0600 — os.WriteFile's mode argument is ignored when the
// target already exists.
func TestMergeJSONMCPEntry_ExistingFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file permission bits don't apply on windows")
	}
	for _, tc := range []struct {
		url  string
		want os.FileMode
	}{
		{"http://localhost:3100/mcp", 0644},
		{"http://localhost:3100/mcp?workspace=w", 0644},
		{"http://vps:3100/mcp?token=secret", 0600},
		{"http://vps:3100/mcp?%74oken=secret", 0600},
		{"http://vps:3100/mcp?%zz=secret", 0600},
		{"http://vps:3100/mcp#secret", 0600},
		{"http://vps:3100/mcp?key=secret", 0600},
		{"http://user:pass@vps:3100/mcp", 0600},
	} {
		configPath := filepath.Join(t.TempDir(), ".mcp.json")
		if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		if _, _, err := mergeJSONMCPEntry(configPath, "mcpServers", map[string]any{"type": "http", "url": tc.url}); err != nil {
			t.Fatalf("merge: %v", err)
		}
		info, err := os.Stat(configPath)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if info.Mode().Perm() != tc.want {
			t.Errorf("url %s: mode = %o, want %o (keep existing mode unless the entry may hold a credential)", tc.url, info.Mode().Perm(), tc.want)
		}
	}
}

func TestMergeJSONMCPEntry_DetectsURLChange(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".mcp.json")
	original := map[string]any{"type": "http", "url": "http://localhost:3100/mcp?workspace=old-name"}
	if _, _, err := mergeJSONMCPEntry(configPath, "mcpServers", original); err != nil {
		t.Fatalf("initial merge error = %v", err)
	}

	updated := map[string]any{"type": "http", "url": "http://localhost:3100/mcp?workspace=new-name"}
	changed, oldURL, err := mergeJSONMCPEntry(configPath, "mcpServers", updated)
	if err != nil {
		t.Fatalf("update merge error = %v", err)
	}
	if !changed {
		t.Error("mergeJSONMCPEntry() changed = false, want true (url differs)")
	}
	if oldURL != "http://localhost:3100/mcp?workspace=old-name" {
		t.Errorf("oldURL = %q, want the prior url", oldURL)
	}
}

func TestWriteClaudeCodeMCPConfig_Shape(t *testing.T) {
	dir := t.TempDir()
	changed, _, configPath, err := writeClaudeCodeMCPConfig(dir, "http://localhost:3100/mcp", "my-workspace")
	if err != nil {
		t.Fatalf("writeClaudeCodeMCPConfig() error = %v", err)
	}
	if !changed {
		t.Error("writeClaudeCodeMCPConfig() changed = false, want true")
	}
	wantPath := filepath.Join(dir, ".mcp.json")
	if configPath != wantPath {
		t.Errorf("configPath = %q, want %q", configPath, wantPath)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	nb := raw["mcpServers"].(map[string]any)["nano-brain"].(map[string]any)
	if nb["type"] != "http" {
		t.Errorf("Claude Code type = %v, want http", nb["type"])
	}
	if nb["url"] != "http://localhost:3100/mcp?workspace=my-workspace" {
		t.Errorf("Claude Code url = %v, want the workspace-bound url", nb["url"])
	}
}

func TestWriteOpenCodeMCPConfig_Shape(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG", "")
	changed, _, configPath, err := writeOpenCodeMCPConfig(dir, "http://localhost:3100/mcp", "my-workspace")
	if err != nil {
		t.Fatalf("writeOpenCodeMCPConfig() error = %v", err)
	}
	if !changed {
		t.Error("writeOpenCodeMCPConfig() changed = false, want true")
	}
	wantPath := filepath.Join(dir, "opencode.json")
	if configPath != wantPath {
		t.Errorf("configPath = %q, want %q", configPath, wantPath)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	nb := raw["mcp"].(map[string]any)["nano-brain"].(map[string]any)
	if nb["type"] != "remote" {
		t.Errorf("OpenCode type = %v, want remote (NOT http) -- Pitfall 1", nb["type"])
	}
	if nb["enabled"] != true {
		t.Errorf("OpenCode enabled = %v, want true", nb["enabled"])
	}
	if nb["url"] != "http://localhost:3100/mcp?workspace=my-workspace" {
		t.Errorf("OpenCode url = %v, want the workspace-bound url", nb["url"])
	}
}

func TestMergeCodexTOMLEntry_CreatesNewFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	entry := map[string]any{"url": "http://localhost:3100/mcp?workspace=foo"}

	changed, oldURL, err := mergeCodexTOMLEntry(configPath, entry)
	if err != nil {
		t.Fatalf("mergeCodexTOMLEntry() error = %v", err)
	}
	if !changed {
		t.Error("mergeCodexTOMLEntry() changed = false, want true (new file)")
	}
	if oldURL != "" {
		t.Errorf("mergeCodexTOMLEntry() oldURL = %q, want \"\"", oldURL)
	}

	raw := map[string]any{}
	if _, err := toml.DecodeFile(configPath, &raw); err != nil {
		t.Fatalf("decode written config: %v", err)
	}
	servers, ok := raw["mcp_servers"].(map[string]any)
	if !ok {
		t.Fatalf("mcp_servers table missing: %#v", raw)
	}
	nb, ok := servers["nano-brain"].(map[string]any)
	if !ok {
		t.Fatalf("nano-brain table missing: %#v", servers)
	}
	if nb["url"] != "http://localhost:3100/mcp?workspace=foo" {
		t.Errorf("nano-brain.url = %v, want the workspace url", nb["url"])
	}
}

func TestMergeCodexTOMLEntry_RealisticRoundTrip(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	fixture, err := os.ReadFile(filepath.Join("testdata", "codex_config_multi_server.toml"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if err := os.WriteFile(configPath, fixture, 0o644); err != nil {
		t.Fatalf("write fixture copy: %v", err)
	}

	entry := map[string]any{"url": "http://localhost:3100/mcp?workspace=my-workspace"}
	changed, oldURL, err := mergeCodexTOMLEntry(configPath, entry)
	if err != nil {
		t.Fatalf("mergeCodexTOMLEntry() error = %v", err)
	}
	if !changed {
		t.Error("mergeCodexTOMLEntry() changed = false, want true")
	}
	if oldURL != "" {
		t.Errorf("oldURL = %q, want \"\" (no prior nano-brain entry)", oldURL)
	}

	raw := map[string]any{}
	if _, err := toml.DecodeFile(configPath, &raw); err != nil {
		t.Fatalf("decode written config: %v", err)
	}

	if raw["model"] != "o3" {
		t.Errorf("top-level model key dropped: got %v, want o3", raw["model"])
	}

	servers, ok := raw["mcp_servers"].(map[string]any)
	if !ok {
		t.Fatalf("mcp_servers table missing after merge: %#v", raw)
	}

	foo, ok := servers["foo"].(map[string]any)
	if !ok {
		t.Fatalf("pre-existing [mcp_servers.foo] dropped: %#v", servers)
	}
	if foo["command"] != "npx" {
		t.Errorf("foo.command = %v, want npx", foo["command"])
	}
	fooArgs, ok := foo["args"].([]any)
	if !ok || len(fooArgs) != 2 || fooArgs[0] != "-y" || fooArgs[1] != "@some/mcp-server" {
		t.Errorf("foo.args = %#v, want [-y @some/mcp-server]", foo["args"])
	}

	bar, ok := servers["bar"].(map[string]any)
	if !ok {
		t.Fatalf("pre-existing [mcp_servers.bar] dropped: %#v", servers)
	}
	if bar["url"] != "https://example.com/mcp" {
		t.Errorf("bar.url = %v, want https://example.com/mcp", bar["url"])
	}
	if bar["bearer_token_env_var"] != "BAR_TOKEN" {
		t.Errorf("bar.bearer_token_env_var = %v, want BAR_TOKEN", bar["bearer_token_env_var"])
	}

	nb, ok := servers["nano-brain"].(map[string]any)
	if !ok {
		t.Fatalf("nano-brain table not added: %#v", servers)
	}
	if nb["url"] != "http://localhost:3100/mcp?workspace=my-workspace" {
		t.Errorf("nano-brain.url = %v, want the workspace url", nb["url"])
	}
}

func TestMergeCodexTOMLEntry_Idempotent(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	entry := map[string]any{"url": "http://localhost:3100/mcp?workspace=foo"}

	if _, _, err := mergeCodexTOMLEntry(configPath, entry); err != nil {
		t.Fatalf("first merge error = %v", err)
	}
	firstBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read after first merge: %v", err)
	}

	changed, _, err := mergeCodexTOMLEntry(configPath, entry)
	if err != nil {
		t.Fatalf("second merge error = %v", err)
	}
	if changed {
		t.Error("second mergeCodexTOMLEntry() changed = true, want false (idempotent)")
	}
	secondBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read after second merge: %v", err)
	}
	if string(firstBytes) != string(secondBytes) {
		t.Errorf("file bytes differ after idempotent re-run:\nfirst:  %s\nsecond: %s", firstBytes, secondBytes)
	}
}

// WR-01 regression: same mode rule as the JSON merge, for the TOML merge
// path.
func TestMergeCodexTOMLEntry_ExistingFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file permission bits don't apply on windows")
	}
	for _, tc := range []struct {
		url  string
		want os.FileMode
	}{
		{"http://localhost:3100/mcp", 0644},
		{"http://vps:3100/mcp?token=secret", 0600},
		{"http://user:pass@vps:3100/mcp", 0600},
	} {
		configPath := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(configPath, []byte(""), 0644); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		if _, _, err := mergeCodexTOMLEntry(configPath, map[string]any{"url": tc.url}); err != nil {
			t.Fatalf("merge: %v", err)
		}
		info, err := os.Stat(configPath)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if info.Mode().Perm() != tc.want {
			t.Errorf("url %s: mode = %o, want %o (keep existing mode unless the entry may hold a credential)", tc.url, info.Mode().Perm(), tc.want)
		}
	}
}

func TestMergeCodexTOMLEntry_DetectsURLChange(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	original := map[string]any{"url": "http://localhost:3100/mcp?workspace=old-name"}
	if _, _, err := mergeCodexTOMLEntry(configPath, original); err != nil {
		t.Fatalf("initial merge error = %v", err)
	}

	updated := map[string]any{"url": "http://localhost:3100/mcp?workspace=new-name"}
	changed, oldURL, err := mergeCodexTOMLEntry(configPath, updated)
	if err != nil {
		t.Fatalf("update merge error = %v", err)
	}
	if !changed {
		t.Error("mergeCodexTOMLEntry() changed = false, want true (url differs)")
	}
	if oldURL != "http://localhost:3100/mcp?workspace=old-name" {
		t.Errorf("oldURL = %q, want the prior url", oldURL)
	}
}

func codexEntryURL(t *testing.T, configPath string) (url string, hasType bool) {
	t.Helper()
	raw := map[string]any{}
	if _, err := toml.DecodeFile(configPath, &raw); err != nil {
		t.Fatalf("decode written config: %v", err)
	}
	servers := raw["mcp_servers"].(map[string]any)
	nb := servers["nano-brain"].(map[string]any)
	u, _ := nb["url"].(string)
	_, hasType = nb["type"]
	return u, hasType
}

func TestWriteCodexMCPConfigTo_ProjectScopedBindsWorkspace(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".codex", "config.toml")

	changed, _, err := writeCodexMCPConfigTo(configPath, "http://localhost:3100/mcp?workspace=my-workspace")
	if err != nil {
		t.Fatalf("writeCodexMCPConfigTo() error = %v", err)
	}
	if !changed {
		t.Error("writeCodexMCPConfigTo() changed = false, want true")
	}
	url, hasType := codexEntryURL(t, configPath)
	if url != "http://localhost:3100/mcp?workspace=my-workspace" {
		t.Errorf("Codex url = %q, want the workspace-bound url", url)
	}
	if hasType {
		t.Error("Codex entry should not have an explicit type key (transport inferred from url presence)")
	}
}

func TestWriteCodexMCPConfigTo_GlobalHasNoWorkspaceBinding(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")

	// Global scope writes the bare base URL — no ?workspace= — so a second
	// project's init cannot override this project's binding (there is none).
	changed, _, err := writeCodexMCPConfigTo(configPath, "http://localhost:3100/mcp")
	if err != nil {
		t.Fatalf("writeCodexMCPConfigTo() error = %v", err)
	}
	if !changed {
		t.Error("writeCodexMCPConfigTo() changed = false, want true")
	}
	url, _ := codexEntryURL(t, configPath)
	if url != "http://localhost:3100/mcp" {
		t.Errorf("global Codex url = %q, want the bare url with no ?workspace=", url)
	}
	if strings.Contains(url, "workspace=") {
		t.Errorf("global Codex url %q must not carry a ?workspace= binding", url)
	}
}

func TestPromptAndWriteCodex_GlobalVsProject(t *testing.T) {
	baseURL := "http://localhost:3100/mcp"

	t.Run("global scope writes ~/.codex with no workspace binding", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CODEX_HOME", home)
		projectRoot := t.TempDir()

		// "Y" configure, "g" global scope.
		scanner := bufio.NewScanner(bytes.NewBufferString("Y\ng\n"))
		promptAndWriteCodex(scanner, baseURL, "proj-a", projectRoot)

		url, _ := codexEntryURL(t, filepath.Join(home, "config.toml"))
		if url != baseURL {
			t.Errorf("global url = %q, want bare %q", url, baseURL)
		}
		if _, err := os.Stat(filepath.Join(projectRoot, ".codex", "config.toml")); err == nil {
			t.Error("global scope must not write a project-local .codex/config.toml")
		}
	})

	t.Run("project scope writes <project>/.codex bound to workspace", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CODEX_HOME", home)
		projectRoot := t.TempDir()

		// "Y" configure, "p" project scope.
		scanner := bufio.NewScanner(bytes.NewBufferString("Y\np\n"))
		promptAndWriteCodex(scanner, baseURL, "proj-a", projectRoot)

		url, _ := codexEntryURL(t, filepath.Join(projectRoot, ".codex", "config.toml"))
		if url != baseURL+"?workspace=proj-a" {
			t.Errorf("project url = %q, want workspace-bound", url)
		}
		if _, err := os.Stat(filepath.Join(home, "config.toml")); err == nil {
			t.Error("project scope must not write the global ~/.codex/config.toml")
		}
	})

	t.Run("decline configure writes nothing", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CODEX_HOME", home)
		projectRoot := t.TempDir()

		scanner := bufio.NewScanner(bytes.NewBufferString("n\n"))
		promptAndWriteCodex(scanner, baseURL, "proj-a", projectRoot)

		if _, err := os.Stat(filepath.Join(home, "config.toml")); err == nil {
			t.Error("declining Codex config must not write any file")
		}
	})
}

func TestShouldPromptMCPConfig(t *testing.T) {
	tests := []struct {
		name     string
		jsonFlag bool
		tty      bool
		want     bool
	}{
		{"tty and not json", false, true, true},
		{"json flag suppresses even on tty", true, true, false},
		{"non-tty suppresses even without json", false, false, false},
		{"json and non-tty both suppress", true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldPromptMCPConfig(tt.jsonFlag, tt.tty)
			if got != tt.want {
				t.Errorf("shouldPromptMCPConfig(%v, %v) = %v, want %v", tt.jsonFlag, tt.tty, got, tt.want)
			}
		})
	}
}

func TestPromptMCPClientConfig_DeclineAllWritesNothing(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG", "")
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)

	scanner := bufio.NewScanner(strings.NewReader("n\nn\nn\n"))
	promptMCPClientConfig(scanner, dir, "my-workspace")

	if _, err := os.Stat(filepath.Join(dir, ".mcp.json")); !os.IsNotExist(err) {
		t.Errorf(".mcp.json should not exist after declining all, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "opencode.json")); !os.IsNotExist(err) {
		t.Errorf("opencode.json should not exist after declining all, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(codexHome, "config.toml")); !os.IsNotExist(err) {
		t.Errorf("config.toml should not exist after declining all, stat err = %v", err)
	}
}

func TestPromptMCPClientConfig_SelectiveYesWritesOnlyThatClient(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG", "")
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)

	// y for Claude Code, n for OpenCode, n for Codex.
	scanner := bufio.NewScanner(strings.NewReader("y\nn\nn\n"))
	promptMCPClientConfig(scanner, dir, "my-workspace")

	if _, err := os.Stat(filepath.Join(dir, ".mcp.json")); err != nil {
		t.Errorf(".mcp.json should exist after accepting Claude Code, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "opencode.json")); !os.IsNotExist(err) {
		t.Errorf("opencode.json should not exist after declining OpenCode, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(codexHome, "config.toml")); !os.IsNotExist(err) {
		t.Errorf("config.toml should not exist after declining Codex, stat err = %v", err)
	}
}

func TestPromptMCPClientConfig_OverwriteConfirm_Declined(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	// Pre-seed .mcp.json with a nano-brain entry bound to a different workspace.
	if _, _, _, err := writeClaudeCodeMCPConfig(dir, "http://localhost:3100/mcp", "old-workspace"); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}

	// y to configure Claude Code, then n to decline the overwrite confirm; n, n for the other two clients.
	scanner := bufio.NewScanner(strings.NewReader("y\nn\nn\nn\n"))
	promptMCPClientConfig(scanner, dir, "new-workspace")

	after, err := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if err != nil {
		t.Fatalf("read config after decline: %v", err)
	}
	if string(before) != string(after) {
		t.Errorf("file changed after declining overwrite confirm:\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestPromptMCPClientConfig_OverwriteConfirm_Accepted(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	if _, _, _, err := writeClaudeCodeMCPConfig(dir, "http://localhost:3100/mcp", "old-workspace"); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	// y to configure Claude Code, y to confirm overwrite; n, n for the other two clients.
	scanner := bufio.NewScanner(strings.NewReader("y\ny\nn\nn\n"))
	promptMCPClientConfig(scanner, dir, "new-workspace")

	data, err := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if err != nil {
		t.Fatalf("read config after accept: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	nb := raw["mcpServers"].(map[string]any)["nano-brain"].(map[string]any)
	if nb["url"] != "http://localhost:3100/mcp?workspace=new-workspace" {
		t.Errorf("nano-brain.url = %v, want the new workspace url after confirmed overwrite", nb["url"])
	}
}

// CR-01 regression: a dropped/closed stdin mid-sequence must never be
// treated as an implicit "yes" — neither for the initial per-client prompt
// nor for the D-06 overwrite confirmation.
func TestPromptMCPClientConfig_StdinEOFDoesNotWriteAnything(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG", "")
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)

	// No answers at all: scanner.Scan() returns false immediately, as if
	// stdin closed before the user typed anything.
	scanner := bufio.NewScanner(strings.NewReader(""))
	promptMCPClientConfig(scanner, dir, "my-workspace")

	if _, err := os.Stat(filepath.Join(dir, ".mcp.json")); !os.IsNotExist(err) {
		t.Errorf(".mcp.json should not exist after stdin EOF, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "opencode.json")); !os.IsNotExist(err) {
		t.Errorf("opencode.json should not exist after stdin EOF, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(codexHome, "config.toml")); !os.IsNotExist(err) {
		t.Errorf("config.toml should not exist after stdin EOF, stat err = %v", err)
	}
}

// CR-01 regression: EOF arriving after the first "yes" (simulating a
// dropped session mid-sequence) must not cascade into an implicit "yes"
// for the remaining clients.
func TestPromptMCPClientConfig_StdinEOFAfterFirstAnswerStopsAtDecline(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG", "")
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)

	// One real "y" for Claude Code, then EOF — OpenCode and Codex CLI must
	// NOT be configured just because stdin ran out.
	scanner := bufio.NewScanner(strings.NewReader("y\n"))
	promptMCPClientConfig(scanner, dir, "my-workspace")

	if _, err := os.Stat(filepath.Join(dir, ".mcp.json")); err != nil {
		t.Errorf(".mcp.json should exist after explicit y, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "opencode.json")); !os.IsNotExist(err) {
		t.Errorf("opencode.json should NOT exist after stdin EOF (was implicitly accepted), stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(codexHome, "config.toml")); !os.IsNotExist(err) {
		t.Errorf("config.toml should NOT exist after stdin EOF (was implicitly accepted), stat err = %v", err)
	}
}

// CR-01 regression: EOF at the D-06 overwrite-confirmation prompt must
// decline the overwrite, not accept it.
func TestPromptMCPClientConfig_StdinEOFAtOverwriteConfirmDeclines(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	if _, _, _, err := writeClaudeCodeMCPConfig(dir, "http://localhost:3100/mcp", "old-workspace"); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}

	// y to configure Claude Code, then EOF right at the overwrite confirm.
	scanner := bufio.NewScanner(strings.NewReader("y\n"))
	promptMCPClientConfig(scanner, dir, "new-workspace")

	after, err := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if err != nil {
		t.Fatalf("read config after EOF at overwrite confirm: %v", err)
	}
	if string(before) != string(after) {
		t.Errorf("file changed after stdin EOF at overwrite confirm (should decline, not accept):\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestDetectWindsurfConfigPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")

	t.Setenv("APPDATA", filepath.Join(home, ".config")) // Windows: same devin path as XDG default
	if got := detectWindsurfConfigPaths(); len(got) != 0 {
		t.Errorf("no install: got %v, want none", got)
	}

	for _, d := range []string{".codeium/windsurf-next", ".config/devin"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		filepath.Join(home, ".codeium", "windsurf-next", "mcp_config.json"),
		filepath.Join(home, ".config", "devin", "mcp_config.json"),
	}
	if got := detectWindsurfConfigPaths(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("installed: got %v, want %v", got, want)
	}

	// Relative env overrides (XDG_CONFIG_HOME or empty HOME) must not resolve against cwd.
	t.Setenv("XDG_CONFIG_HOME", "relative-xdg")
	if got := detectWindsurfConfigPaths(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("relative XDG_CONFIG_HOME should fall back to ~/.config/devin: got %v, want %v", got, want)
	}

	// Absolute XDG_CONFIG_HOME takes precedence over ~/.config/devin.
	xdg := t.TempDir()
	if err := os.MkdirAll(filepath.Join(xdg, "devin"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)
	wantXDG := []string{
		filepath.Join(home, ".codeium", "windsurf-next", "mcp_config.json"),
		filepath.Join(xdg, "devin", "mcp_config.json"),
	}
	if got := detectWindsurfConfigPaths(); strings.Join(got, ",") != strings.Join(wantXDG, ",") {
		t.Errorf("absolute XDG_CONFIG_HOME: got %v, want %v", got, wantXDG)
	}

	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", "")
	if got := detectWindsurfConfigPaths(); len(got) != 0 {
		t.Errorf("empty HOME/USERPROFILE: got %v, want none", got)
	}
}

func TestPromptMCPClientConfig_WindsurfWritesGlobalServerURL(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("CODEX_HOME", t.TempDir())
	cfg := filepath.Join(home, ".codeium", "windsurf", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0600); err != nil {
		t.Fatal(err)
	}

	// n for Claude Code, OpenCode, Codex; y for Windsurf.
	promptMCPClientConfig(bufio.NewScanner(strings.NewReader("n\nn\nn\ny\n")), dir, "my-workspace")

	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("read windsurf config: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	servers := raw["mcpServers"].(map[string]any)
	if _, ok := servers["other"]; !ok {
		t.Errorf("unrelated server entry dropped: %s", data)
	}
	nb := servers["nano-brain"].(map[string]any)
	if want := resolveMCPURL("/.dockerenv"); nb["serverUrl"] != want {
		t.Errorf("serverUrl = %v, want bare %s (global config carries no ?workspace=)", nb["serverUrl"], want)
	}

	// Existing different serverUrl + declined overwrite leaves the file untouched.
	seeded := `{"mcpServers":{"nano-brain":{"serverUrl":"http://old:1/mcp"}}}`
	if err := os.WriteFile(cfg, []byte(seeded), 0600); err != nil {
		t.Fatal(err)
	}
	promptMCPClientConfig(bufio.NewScanner(strings.NewReader("n\nn\nn\ny\nn\n")), dir, "my-workspace")
	if after, _ := os.ReadFile(cfg); string(after) != seeded {
		t.Errorf("file changed after declining overwrite: %s", after)
	}
}

// isolateHome points every home-derived config path at a temp dir so a
// wizard test can never write the developer's real client configs.
func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", filepath.Join(home, ".config"))
}

func TestMergeJSONMCPEntry_NullRoot(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "mcp_config.json")
	if err := os.WriteFile(configPath, []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mergeJSONMCPEntry(configPath, "mcpServers", map[string]any{"serverUrl": "x"}); err != nil {
		t.Fatalf("mergeJSONMCPEntry on null root: %v", err)
	}
	if got := peekExistingJSONURL(configPath, "mcpServers"); got != "x" {
		t.Errorf("serverUrl = %q, want x", got)
	}
	changed, oldURL, err := mergeJSONMCPEntry(configPath, "mcpServers", map[string]any{"serverUrl": "y"})
	if err != nil {
		t.Fatalf("second mergeJSONMCPEntry: %v", err)
	}
	if !changed || oldURL != "x" {
		t.Errorf("second mergeJSONMCPEntry = (changed=%v, oldURL=%q), want (true, \"x\")", changed, oldURL)
	}
}

func TestMergeJSONMCPEntry_ServerURLFallback(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "mcp_config.json")
	seeded := `{"mcpServers":{"nano-brain":{"url":"http://old-url:1/mcp","serverUrl":"http://old-server:1/mcp"}}}`
	if err := os.WriteFile(configPath, []byte(seeded), 0600); err != nil {
		t.Fatal(err)
	}
	_, oldURL, err := mergeJSONMCPEntry(configPath, "mcpServers", map[string]any{"serverUrl": "http://new:1/mcp"})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if oldURL != "http://old-url:1/mcp" {
		t.Errorf("oldURL = %q, want the url field to win over serverUrl", oldURL)
	}
}

func TestEntryHasSecret(t *testing.T) {
	for _, tc := range []struct {
		entry map[string]any
		want  bool
	}{
		{map[string]any{"url": "http://localhost:3100/mcp?workspace=w"}, false},
		{map[string]any{"url": "http://vps:3100/mcp?token=secret"}, true},
		{map[string]any{"headers": map[string]any{"Authorization": "Bearer token"}}, true},
		{map[string]any{"headers": map[string]any{"X-Trace": "on"}}, true},
	} {
		if got := entryHasSecret(tc.entry); got != tc.want {
			t.Errorf("entryHasSecret(%v) = %v, want %v", tc.entry, got, tc.want)
		}
	}
}

func TestPromptMCPClientConfig_MultipleWindsurfClients(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("CODEX_HOME", t.TempDir())
	for _, d := range []string{".codeium/windsurf", ".codeium/windsurf-next"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0700); err != nil {
			t.Fatal(err)
		}
	}

	// n for Claude Code, OpenCode, Codex; y for both Windsurf clients.
	promptMCPClientConfig(bufio.NewScanner(strings.NewReader("n\nn\nn\ny\ny\n")), dir, "my-workspace")

	for _, d := range []string{".codeium/windsurf", ".codeium/windsurf-next"} {
		cfg := filepath.Join(home, d, "mcp_config.json")
		data, err := os.ReadFile(cfg)
		if err != nil {
			t.Fatalf("read %s: %v", cfg, err)
		}
		var raw map[string]any
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("unmarshal %s: %v", cfg, err)
		}
		nb, ok := raw["mcpServers"].(map[string]any)["nano-brain"].(map[string]any)
		if !ok || nb["serverUrl"] == "" {
			t.Errorf("%s: nano-brain serverUrl missing", cfg)
		}
	}
}

func TestPromptMCPClientConfig_PiAndOmp(t *testing.T) {
	isolateHome(t)
	home := os.Getenv("HOME")
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("CODEX_HOME", t.TempDir())
	entry := func(client string) map[string]any {
		t.Helper()
		return peekExistingJSONEntry(filepath.Join(home, client, "agent", "mcp.json"), "mcpServers")
	}
	run := func(answers string) {
		t.Helper()
		// n for Claude Code, OpenCode, Codex.
		promptMCPClientConfig(bufio.NewScanner(strings.NewReader("n\nn\nn\n"+answers)), t.TempDir(), "my-workspace")
	}

	run("y\ny\n")
	if _, err := os.Stat(filepath.Join(home, ".pi")); !os.IsNotExist(err) {
		t.Errorf("config written for a client that isn't installed: %v", err)
	}

	for _, client := range []string{".pi", ".omp"} {
		if err := os.MkdirAll(filepath.Join(home, client, "agent"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	run("y\ny\n")
	want := resolveMCPURL("/.dockerenv")
	if got := entry(".pi"); !mapsEqual(got, map[string]any{"type": "http", "url": want, "exposure": "direct"}) {
		t.Errorf("Pi entry = %v", got)
	}
	if got := entry(".omp"); !mapsEqual(got, map[string]any{"type": "http", "url": want}) {
		t.Errorf("omp entry = %v", got)
	}

	piConfig := filepath.Join(home, ".pi", "agent", "mcp.json")
	if err := os.WriteFile(piConfig, []byte(`{"mcpServers":{"other":{"command":"x"},"nano-brain":{"url":"http://old:1/mcp","exposure":"deferred","timeout":9}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run("y\ny\nn\n")
	if got := entry(".pi"); !mapsEqual(got, map[string]any{"type": "http", "url": want, "exposure": "deferred", "timeout": 9}) {
		t.Errorf("Pi entry after an overwrite = %v, want its other settings kept", got)
	}
	if data, _ := os.ReadFile(piConfig); !strings.Contains(string(data), `"other"`) {
		t.Errorf("unrelated server dropped: %s", data)
	}

	if err := os.WriteFile(piConfig, []byte(`{"mcpServers":{"nano-brain":{"command":"x","args":["y"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run("y\nn\nn\n")
	if got := entry(".pi"); got["command"] != "x" {
		t.Errorf("command server replaced without a yes: %v", got)
	}
	run("y\ny\nn\n")
	if got := entry(".pi"); !mapsEqual(got, map[string]any{"type": "http", "url": want, "exposure": "direct"}) {
		t.Errorf("Pi entry after replacing a command server = %v", got)
	}
}

func TestPromptAndWriteCodex_NamesChatGPTDesktopApp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	projectRoot := t.TempDir()

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()

	scanner := bufio.NewScanner(bytes.NewBufferString("n\n"))
	promptAndWriteCodex(scanner, "http://localhost:3100/mcp", "proj-a", projectRoot)

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	os.Stdout = old
	if !strings.Contains(buf.String(), "ChatGPT desktop app") {
		t.Errorf("wizard output does not name the ChatGPT desktop app:\n%s", buf.String())
	}
}
