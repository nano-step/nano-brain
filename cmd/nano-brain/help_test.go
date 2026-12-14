package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestCLIHelpHelper runs main() when re-executed by runCLIIsolated.
func TestCLIHelpHelper(t *testing.T) {
	if os.Getenv("NB_CLI_HELPER") != "1" {
		return
	}
	for i, a := range os.Args {
		if a == "--" {
			os.Args = append([]string{"nano-brain"}, os.Args[i+1:]...)
			break
		}
	}
	main()
	os.Exit(0)
}

// runCLIIsolated runs the CLI with an empty HOME, cwd and PATH and a trap
// server, so a regression that reaches a handler cannot touch real services.
func runCLIIsolated(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var requests atomic.Int32
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	defer trap.Close()
	host, port, _ := strings.Cut(strings.TrimPrefix(trap.URL, "http://"), ":")
	home, cwd := t.TempDir(), t.TempDir()
	const deadDB = "postgres://x:x@127.0.0.1:1/x?sslmode=disable"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestCLIHelpHelper$", "--"}, args...)...)
	cmd.Dir = cwd
	cmd.Env = []string{
		"NB_CLI_HELPER=1", "GORACE=atexit_sleep_ms=0", "HOME=" + home, "PATH=" + t.TempDir(),
		"NANO_BRAIN_HOST=" + host, "NANO_BRAIN_PORT=" + port,
		"DATABASE_URL=" + deadDB, "NANO_BRAIN_DATABASE_URL=" + deadDB,
	}
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	_ = cmd.Run()

	if n := requests.Load(); n != 0 {
		t.Errorf("%v sent %d HTTP requests", args, n)
	}
	for _, dir := range []string{home, cwd} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("%v wrote files: %v (err %v)", args, entries, err)
		}
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

func TestCLIHelp_Subprocess(t *testing.T) {
	const initUsage = "Usage: nano-brain init"
	const rootUsage = "Usage: nano-brain [command]"
	tests := []struct {
		name       string
		args       []string
		code       int
		wantStdout string
		wantStderr string
	}{
		{"init long", []string{"init", "--help"}, 0, initUsage, ""},
		{"init short", []string{"init", "-h"}, 0, initUsage, ""},
		{"init help command", []string{"help", "init"}, 0, initUsage, ""},
		{"init after agent", []string{"init", "--", "opencode", "--help"}, 0, initUsage, ""},
		{"init after global flag", []string{"--config", "missing.yml", "init", "--yes", "-h"}, 0, initUsage, ""},
		{"nested", []string{"help", "collection", "add"}, 0, "Usage: nano-brain collection add", ""},
		{"bench", []string{"bench", "--help"}, 0, "Usage: nano-brain bench <command>", ""},
		{"bare help", []string{"help"}, 0, rootUsage, ""},
		{"root flag keeps stderr", []string{"--help"}, 0, "", rootUsage},
		{"unknown command", []string{"nope", "--help"}, 1, "", "Unknown command: nope"},
		{"unknown topic", []string{"help", "nope"}, 1, "", "Unknown help topic: nope"},
		{"unknown subcommand", []string{"collection", "nope", "--help"}, 1, "", "Unknown help topic: collection nope"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runCLIIsolated(t, tc.args...)
			if code != tc.code {
				t.Errorf("exit = %d, want %d\nstdout: %s\nstderr: %s", code, tc.code, stdout, stderr)
			}
			if !strings.Contains(stdout, tc.wantStdout) || (tc.wantStdout == "" && stdout != "") {
				t.Errorf("stdout = %q, want %q", stdout, tc.wantStdout)
			}
			if !strings.Contains(stderr, tc.wantStderr) || (tc.wantStderr == "" && stderr != "") {
				t.Errorf("stderr = %q, want %q", stderr, tc.wantStderr)
			}
		})
	}
}
