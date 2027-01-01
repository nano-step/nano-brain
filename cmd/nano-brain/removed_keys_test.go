package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemovedConfigKeysAreReported(t *testing.T) {
	dir := t.TempDir()
	const deadDB = "postgres://nobody:nothing@127.0.0.1:1/none?connect_timeout=1"
	env := map[string]string{
		"HOME":                              dir,
		"DATABASE_URL":                      deadDB,
		"NANO_BRAIN_DATABASE_URL":           deadDB,
		"NANO_BRAIN_SERVER_PORT":            "3199",
		"NANO_BRAIN_ALLOW_DUPLICATE_SERVER": "1",
		"NANO_BRAIN_EMBEDDING_PROVIDER":     "",
	}
	run := func(t *testing.T, body string, args ...string) (string, int) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		env["NANO_BRAIN_CONFIG"] = path
		stdout, stderr, code := invokeCLI(t, env, args...)
		out := stdout + stderr
		if strings.Contains(out, "SENTINEL-SECRET") {
			t.Errorf("removed key value leaked: %s", out)
		}
		return out, code
	}
	const changed = "intelligence:\n  api_key: SENTINEL-SECRET\n"
	const warning = "config key intelligence.api_key no longer does anything"

	t.Run("config check lists it without changing the exit code", func(t *testing.T) {
		_, cleanCode := run(t, "", "config", "check", "--json")
		out, code := run(t, changed, "config", "check", "--json")
		if !strings.Contains(out, warning) {
			t.Errorf("config check output lacks %q: %s", warning, out)
		}
		if code != cleanCode {
			t.Errorf("exit code = %d, want %d as without the key", code, cleanCode)
		}
	})

	t.Run("server start warns once", func(t *testing.T) {
		out, _ := run(t, changed)
		if got := strings.Count(out, warning); got != 1 {
			t.Errorf("warning printed %d times, want 1: %s", got, out)
		}
	})
}
