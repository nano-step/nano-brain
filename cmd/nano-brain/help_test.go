package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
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
	home, cwd := t.TempDir(), t.TempDir()
	stdout, stderr, code = runCLIAgainst(t, trap.URL, home, cwd, args...)

	if n := requests.Load(); n != 0 {
		t.Errorf("%v sent %d HTTP requests", args, n)
	}
	for _, dir := range []string{home, cwd} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("%v wrote files: %v (err %v)", args, entries, err)
		}
	}
	return stdout, stderr, code
}

func runCLIAgainst(t *testing.T, serverURL, home, cwd string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	host, port, _ := strings.Cut(strings.TrimPrefix(serverURL, "http://"), ":")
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
		{"install", []string{"install", "--help"}, 0, "Usage: nano-brain install", ""},
		{"uninstall", []string{"help", "uninstall"}, 0, "Usage: nano-brain uninstall", ""},
		{"nested", []string{"help", "collection", "add"}, 0, "Usage: nano-brain collection add", ""},
		{"bench", []string{"bench", "--help"}, 0, "Usage: nano-brain bench <command>", ""},
		{"bare help", []string{"help"}, 0, rootUsage, ""},
		{"auth hash short", []string{"auth", "hash", "-h"}, 0, "nano-brain auth hash -- -h", ""},
		{"auth hash long", []string{"auth", "hash", "--help"}, 0, "nano-brain auth hash -- --help", ""},
		{"write short", []string{"write", "-h"}, 0, "nano-brain write --workspace <hash> -- -h", ""},
		{"write long", []string{"write", "--help"}, 0, "nano-brain write --workspace <hash> -- --help", ""},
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

func TestCLIHelp_AuthHashLiterals(t *testing.T) {
	tests := []struct {
		args []string
		want string // empty means the call must fail without printing a hash
	}{
		{[]string{"secret"}, "secret"},
		{[]string{"--"}, "--"},
		{[]string{"--", "-h"}, "-h"},
		{[]string{"--", "--help"}, "--help"},
		{[]string{"--", "--"}, "--"},
		{[]string{"--", "-h", "extra"}, ""},
		{[]string{"secret", "extra"}, ""},
		{[]string{"secret", "--", "-h"}, ""},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			stdout, stderr, code := runCLIIsolatedLogged(t, "http://127.0.0.1:1", append([]string{"auth", "hash"}, tc.args...)...)
			if tc.want == "" {
				if code != 1 || stdout != "" {
					t.Errorf("exit = %d, stdout = %q; want failure without output (stderr %q)", code, stdout, stderr)
				}
				return
			}
			if code != 0 {
				t.Fatalf("exit = %d, stderr: %s", code, stderr)
			}
			if err := bcrypt.CompareHashAndPassword([]byte(strings.TrimSpace(stdout)), []byte(tc.want)); err != nil {
				t.Errorf("hash does not match %q: %v (stdout %q)", tc.want, err, stdout)
			}
		})
	}
}

func TestCLIHelp_WriteLiterals(t *testing.T) {
	tests := []struct {
		args []string
		want string // empty means the call must fail without sending a request
	}{
		{[]string{"--workspace", "PLACEHOLDER_HASH", "text"}, "text"},
		{[]string{"--workspace", "PLACEHOLDER_HASH", "--", "-h"}, "-h"},
		{[]string{"--workspace", "PLACEHOLDER_HASH", "--", "--help"}, "--help"},
		{[]string{"--workspace", "PLACEHOLDER_HASH", "--", "--"}, "--"},
		{[]string{"--workspace", "PLACEHOLDER_HASH", "--", "-h", "extra"}, ""},
		{[]string{"--workspace", "PLACEHOLDER_HASH", "text", "--", "-h"}, ""},
		{[]string{"--workspace", "PLACEHOLDER_HASH", "text", "--"}, ""},
		{[]string{"--", "-h", "--workspace", "PLACEHOLDER_HASH"}, ""},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			bodies := make(chan string, 4)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				bodies <- r.Method + " " + r.URL.Path + " " + string(b)
				_, _ = io.WriteString(w, `{"id":"doc-1"}`)
			}))
			defer srv.Close()

			stdout, stderr, code := runCLIIsolatedLogged(t, srv.URL, append([]string{"write"}, tc.args...)...)
			if tc.want == "" {
				if code != 1 || len(bodies) != 0 {
					t.Errorf("exit = %d, requests = %d; want failure without requests (stdout %q)", code, len(bodies), stdout)
				}
				return
			}
			if code != 0 || len(bodies) != 1 {
				t.Fatalf("exit = %d, requests = %d\nstdout: %s\nstderr: %s", code, len(bodies), stdout, stderr)
			}
			body, ok := strings.CutPrefix(<-bodies, "POST /api/v1/write ")
			var got map[string]any
			if err := json.Unmarshal([]byte(body), &got); !ok || err != nil {
				t.Fatalf("unexpected request %q: %v", body, err)
			}
			if got["content"] != tc.want || got["workspace"] != "PLACEHOLDER_HASH" {
				t.Errorf("content = %q, workspace = %q; want %q", got["content"], got["workspace"], tc.want)
			}
		})
	}
}

// runCLIIsolatedLogged is for commands that reach their handler, which may
// write the CLI log under the temporary HOME.
func runCLIIsolatedLogged(t *testing.T, serverURL string, args ...string) (string, string, int) {
	t.Helper()
	return runCLIAgainst(t, serverURL, t.TempDir(), t.TempDir(), args...)
}
