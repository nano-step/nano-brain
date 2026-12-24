package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nano-brain/nano-brain/internal/health/doctor"
)

func TestGetBaseURL_Defaults(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "")
	t.Setenv("NANO_BRAIN_PORT", "")
	orig := isContainerFn
	isContainerFn = func() bool { return false }
	t.Cleanup(func() { isContainerFn = orig })
	got := getBaseURL()
	if got != "http://localhost:3100" {
		t.Errorf("getBaseURL() = %q, want %q", got, "http://localhost:3100")
	}
}

func TestGetBaseURL_ContainerAutoDetect(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "")
	t.Setenv("NANO_BRAIN_PORT", "")
	orig := isContainerFn
	isContainerFn = func() bool { return true }
	t.Cleanup(func() { isContainerFn = orig })
	got := getBaseURL()
	if got != "http://host.docker.internal:3100" {
		t.Errorf("getBaseURL() in container = %q, want %q", got, "http://host.docker.internal:3100")
	}
}

func TestGetBaseURL_ExplicitHostBeatsContainerAutoDetect(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "explicit-host")
	t.Setenv("NANO_BRAIN_PORT", "")
	orig := isContainerFn
	isContainerFn = func() bool { return true }
	t.Cleanup(func() { isContainerFn = orig })
	got := getBaseURL()
	if got != "http://explicit-host:3100" {
		t.Errorf("getBaseURL() with explicit host in container = %q, want %q", got, "http://explicit-host:3100")
	}
}

func TestIsContainer_KubernetesEnv(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	if !isContainer() {
		t.Error("isContainer() = false with KUBERNETES_SERVICE_HOST set, want true")
	}
}

func TestGetBaseURL_EnvOverride(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "myhost")
	t.Setenv("NANO_BRAIN_PORT", "9090")
	got := getBaseURL()
	if got != "http://myhost:9090" {
		t.Errorf("getBaseURL() = %q, want %q", got, "http://myhost:9090")
	}
}

func TestGetBaseURL_PartialOverride(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "custom")
	t.Setenv("NANO_BRAIN_PORT", "")
	got := getBaseURL()
	if got != "http://custom:3100" {
		t.Errorf("getBaseURL() = %q, want %q", got, "http://custom:3100")
	}
}

func TestDoRequest_Success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}))
	defer ts.Close()

	data, _, err := doRequest("GET", ts.URL+"/test", nil)
	if err != nil {
		t.Fatalf("doRequest() error = %v", err)
	}
	if !strings.Contains(string(data), "ok") {
		t.Errorf("expected response to contain 'ok', got %q", string(data))
	}
}

func TestDoRequest_ServerError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"fail"}`))
	}))
	defer ts.Close()

	data, _, err := doRequest("GET", ts.URL+"/test", nil)
	if err == nil {
		t.Fatal("expected error for 500 response")
	}
	if !strings.Contains(err.Error(), "server returned 500") {
		t.Errorf("error = %q, want it to contain 'server returned 500'", err.Error())
	}
	if data == nil {
		t.Error("expected body data even on error")
	}
}

func TestDoRequest_ConnectionRefused(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	t.Setenv("NANO_BRAIN_NO_AUTO_START", "1")
	_, _, err := doRequest("GET", closed.URL+"/test", nil)
	if err == nil {
		t.Fatal("expected error for connection refused")
	}
	if !strings.Contains(err.Error(), "cannot connect to nano-brain server") &&
		!strings.Contains(err.Error(), "request failed") {
		t.Errorf("error = %q, expected connection error message", err.Error())
	}
}

func TestDoRequest_NotFound_ReturnsBody(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not_found"}`))
	}))
	defer ts.Close()

	data, _, err := doRequest("POST", ts.URL+"/api/v1/query", strings.NewReader(`{}`))
	if err == nil {
		t.Fatal("expected error for 404")
	}
	if !strings.Contains(err.Error(), "server returned 404") {
		t.Errorf("error = %q, want 'server returned 404'", err.Error())
	}
	if !strings.Contains(string(data), "not_found") {
		t.Errorf("body = %q, want 'not_found'", string(data))
	}
}

func TestDoRequest_SetsContentType(t *testing.T) {
	var gotCT string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	_, _, _ = doRequest("POST", ts.URL+"/test", strings.NewReader(`{"foo":"bar"}`))
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, want %q", gotCT, "application/json")
	}
}

func TestDoRequest_NoContentTypeWithoutBody(t *testing.T) {
	var gotCT string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	_, _, _ = doRequest("GET", ts.URL+"/test", nil)
	if gotCT != "" {
		t.Errorf("Content-Type = %q, want empty for nil body", gotCT)
	}
}

func TestGetBaseURL_EnvVarsFromOS(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "check")
	t.Setenv("NANO_BRAIN_PORT", "4444")

	got := getBaseURL()
	if got != "http://check:4444" {
		t.Errorf("getBaseURL() = %q, want %q", got, "http://check:4444")
	}
}

func TestInitCmdBuildsCorrectBody(t *testing.T) {
	var capturedBody map[string]interface{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"workspace_hash": "hash123",
			"root_path":      "/test/path",
			"agents_snippet": "",
		})
	}))
	defer ts.Close()

	t.Setenv("NANO_BRAIN_HOST", strings.TrimPrefix(strings.TrimPrefix(ts.URL, "http://"), ":"))
	parts := strings.Split(strings.TrimPrefix(ts.URL, "http://"), ":")
	if len(parts) > 1 {
		t.Setenv("NANO_BRAIN_PORT", parts[1])
	}

	resp, _, err := doRequest("POST", ts.URL+"/api/v1/init",
		bytes.NewReader([]byte(`{"root_path":"/test/path","workspace":"myhash"}`)))
	if err != nil {
		t.Fatalf("doRequest failed: %v", err)
	}

	var result map[string]string
	_ = json.Unmarshal(resp, &result)
	if result["workspace_hash"] != "hash123" {
		t.Errorf("response workspace_hash = %s, want hash123", result["workspace_hash"])
	}
}

func TestWriteCmdWithTagsBuildsCorrectBody(t *testing.T) {
	var capturedBody map[string]interface{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "doc123"})
	}))
	defer ts.Close()

	writeBody := map[string]interface{}{
		"content":   "test content",
		"workspace": "ws123",
		"tags":      []string{"tag1", "tag2"},
	}
	data, _ := json.Marshal(writeBody)

	resp, _, err := doRequest("POST", ts.URL+"/api/v1/write", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("doRequest failed: %v", err)
	}

	if !strings.Contains(string(resp), "doc123") {
		t.Errorf("response = %s, want to contain doc123", string(resp))
	}
}

func TestStubCmdHandles404(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not_found"}`))
	}))
	defer ts.Close()

	_, _, err := doRequest("POST", ts.URL+"/api/v1/query",
		bytes.NewReader([]byte(`{"query":"test","workspace":"ws123"}`)))
	if err == nil {
		t.Fatal("expected error for 404")
	}
	if !strings.Contains(err.Error(), "server returned 404") {
		t.Errorf("error = %s, want to contain 'server returned 404'", err.Error())
	}
}

func TestIsNpxLaunched(t *testing.T) {
	cases := []struct {
		name        string
		execpath    string
		packageName string
		want        bool
	}{
		{"both unset", "", "", false},
		{"npm_execpath set", "/path/to/npx-cli.js", "", true},
		{"npm_package_name set", "", "@nano-step/nano-brain", true},
		{"both set", "/path/to/npx-cli.js", "@nano-step/nano-brain", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("npm_execpath", tc.execpath)
			t.Setenv("npm_package_name", tc.packageName)
			if got := isNpxLaunched(); got != tc.want {
				t.Errorf("isNpxLaunched() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSuggestStartCommand(t *testing.T) {
	cases := []struct {
		name        string
		execpath    string
		packageName string
		want        string
	}{
		{"binary", "", "", "nano-brain serve -d"},
		{"npx via execpath", "/path/to/npx-cli.js", "", "npx @nano-step/nano-brain@latest serve -d"},
		{"npx via package_name", "", "@nano-step/nano-brain", "npx @nano-step/nano-brain@latest serve -d"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("npm_execpath", tc.execpath)
			t.Setenv("npm_package_name", tc.packageName)
			if got := suggestStartCommand(); got != tc.want {
				t.Errorf("suggestStartCommand() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFormatConnectError_Structure(t *testing.T) {
	t.Setenv("npm_execpath", "")
	t.Setenv("npm_package_name", "")

	got := formatConnectError("localhost", 3100)
	lines := strings.Split(got, "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d: %q", len(lines), got)
	}
	if lines[0] != "Error: cannot connect to nano-brain server at localhost:3100" {
		t.Errorf("line 1 = %q", lines[0])
	}
	if lines[1] != "The server does not appear to be running." {
		t.Errorf("line 2 = %q", lines[1])
	}
	if lines[2] != "Run this to start it: nano-brain serve -d" {
		t.Errorf("line 3 = %q", lines[2])
	}
}

func TestFormatConnectError_CustomHostPort(t *testing.T) {
	t.Setenv("npm_execpath", "")
	t.Setenv("npm_package_name", "")

	got := formatConnectError("my-host", 9999)
	if !strings.Contains(got, "my-host:9999") {
		t.Errorf("expected host:port in output, got %q", got)
	}
}

func TestFormatConnectError_NpxSuggestion(t *testing.T) {
	t.Setenv("npm_execpath", "/path/to/npx-cli.js")

	got := formatConnectError("localhost", 3100)
	if !strings.Contains(got, "npx @nano-step/nano-brain@latest serve -d") {
		t.Errorf("expected npx suggestion, got %q", got)
	}
}

func TestIsTTY_NonTTYStdin(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()

	origStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = origStdin }()

	if isTTY() {
		t.Error("isTTY() = true when stdin is a pipe, want false")
	}
}

func TestIsTTY_NonTTYStderr(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()

	origStderr := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = origStderr }()

	if isTTY() {
		t.Error("isTTY() = true when stderr is a pipe, want false")
	}
}

func TestIsCharDevice_NilFile(t *testing.T) {
	if isCharDevice(nil) {
		t.Error("isCharDevice(nil) = true, want false")
	}
}

func TestIsCharDevice_RegularFile(t *testing.T) {
	tmp, err := os.CreateTemp("", "nano-brain-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	if isCharDevice(tmp) {
		t.Error("isCharDevice(regular file) = true, want false")
	}
}

func pointHTTPClientAt(t *testing.T, ts *httptest.Server) {
	t.Helper()
	u := strings.TrimPrefix(ts.URL, "http://")
	parts := strings.Split(u, ":")
	t.Setenv("NANO_BRAIN_HOST", parts[0])
	if len(parts) > 1 {
		t.Setenv("NANO_BRAIN_PORT", parts[1])
	}
}

func TestWaitForServerHealthy_BecomesHealthy(t *testing.T) {
	start := time.Now()
	var hits int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if time.Since(start) < 400*time.Millisecond {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	pointHTTPClientAt(t, ts)

	if err := waitForServerHealthy(3 * time.Second); err != nil {
		t.Fatalf("waitForServerHealthy() error = %v, want nil", err)
	}
	if atomic.LoadInt32(&hits) < 2 {
		t.Errorf("expected at least 2 polls, got %d", hits)
	}
}

func TestWaitForServerHealthy_Timeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts.Close()
	pointHTTPClientAt(t, ts)

	start := time.Now()
	err := waitForServerHealthy(500 * time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !strings.Contains(err.Error(), "did not become healthy") {
		t.Errorf("error = %q, expected 'did not become healthy'", err.Error())
	}
	if elapsed < 500*time.Millisecond {
		t.Errorf("returned too early: %s", elapsed)
	}
	if elapsed > 2*time.Second {
		t.Errorf("returned too late: %s", elapsed)
	}
}

func TestWaitForServerHealthy_UnreachableHost(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "127.0.0.1")
	t.Setenv("NANO_BRAIN_PORT", "19998")

	start := time.Now()
	err := waitForServerHealthy(400 * time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if time.Since(start) < 400*time.Millisecond {
		t.Errorf("returned too early")
	}
}

func TestPromptStartServer(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"empty input (Enter)", "\n", true},
		{"capital Y", "Y\n", true},
		{"lowercase y", "y\n", true},
		{"yes-with-trailing-text", "yes\n", true},
		{"capital N", "N\n", false},
		{"lowercase n", "n\n", false},
		{"no", "no\n", false},
		{"garbage", "abort\n", false},
		{"whitespace only", "   \n", true},
		{"eof", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewBufferString(tc.input)
			writer := &bytes.Buffer{}
			got := promptStartServer(reader, writer)
			if got != tc.want {
				t.Errorf("promptStartServer(%q) = %v, want %v", tc.input, got, tc.want)
			}
			if !strings.Contains(writer.String(), "Start server now? [Y/n]:") {
				t.Errorf("expected prompt text in output, got %q", writer.String())
			}
		})
	}
}

func withRecoveryHooks(t *testing.T, isTTYReturn bool, accept bool, daemon func()) {
	t.Helper()
	origIsTTY := isTTYFn
	origReader := promptReader
	origWriter := promptWriter
	origDaemon := runServeDaemonFn

	isTTYFn = func() bool { return isTTYReturn }
	if accept {
		promptReader = bytes.NewBufferString("Y\n")
	} else {
		promptReader = bytes.NewBufferString("n\n")
	}
	promptWriter = &bytes.Buffer{}
	if daemon == nil {
		daemon = func() {}
	}
	runServeDaemonFn = func(string) { daemon() }

	t.Cleanup(func() {
		isTTYFn = origIsTTY
		promptReader = origReader
		promptWriter = origWriter
		runServeDaemonFn = origDaemon
	})
}

func TestDoRequest_ConnectionRefused_NoTTY_NoPrompt(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "127.0.0.1")
	t.Setenv("NANO_BRAIN_PORT", "19997")
	t.Setenv("NANO_BRAIN_NO_AUTO_START", "")

	daemonCalled := false
	withRecoveryHooks(t, false, true, func() { daemonCalled = true })

	_, _, err := doRequest("GET", "http://127.0.0.1:19997/test", nil)
	if err == nil {
		t.Fatal("expected connection refused error")
	}
	if daemonCalled {
		t.Error("daemon should NOT be called when TTY is false")
	}
}

func TestDoRequest_ConnectionRefused_NoAutoStartEnv(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "127.0.0.1")
	t.Setenv("NANO_BRAIN_PORT", "19996")
	t.Setenv("NANO_BRAIN_NO_AUTO_START", "1")

	daemonCalled := false
	withRecoveryHooks(t, true, true, func() { daemonCalled = true })

	_, _, err := doRequest("GET", "http://127.0.0.1:19996/test", nil)
	if err == nil {
		t.Fatal("expected connection refused error")
	}
	if daemonCalled {
		t.Error("daemon should NOT be called when NANO_BRAIN_NO_AUTO_START=1")
	}
}

func TestDoRequest_ConnectionRefused_UserDeclines(t *testing.T) {
	t.Setenv("NANO_BRAIN_HOST", "127.0.0.1")
	t.Setenv("NANO_BRAIN_PORT", "19995")
	t.Setenv("NANO_BRAIN_NO_AUTO_START", "")

	daemonCalled := false
	withRecoveryHooks(t, true, false, func() { daemonCalled = true })

	_, _, err := doRequest("GET", "http://127.0.0.1:19995/test", nil)
	if err == nil {
		t.Fatal("expected connection refused error")
	}
	if daemonCalled {
		t.Error("daemon should NOT be called when user declines")
	}
}

func TestDoRequest_ConnectionRefused_UserAcceptsTriggersRecovery(t *testing.T) {
	t.Setenv("NANO_BRAIN_NO_AUTO_START", "")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	pointHTTPClientAt(t, ts)

	bad := "http://127.0.0.1:19994/test"

	daemonCalled := false
	withRecoveryHooks(t, true, true, func() {
		daemonCalled = true
	})

	_, _, err := doRequest("GET", bad, nil)
	if err == nil {
		t.Fatal("expected retry to fail since original URL is still unreachable")
	}
	if !daemonCalled {
		t.Error("daemon should have been called after user accepted")
	}
	if !strings.Contains(err.Error(), "after auto-start") && !strings.Contains(err.Error(), "request failed") {
		t.Errorf("expected retry-stage error, got %q", err.Error())
	}
}

func TestDoRequest_RetrySucceeds_HappyPath(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"retried":true}`))
	}))
	defer ts.Close()
	pointHTTPClientAt(t, ts)

	target := ts.URL + "/api/v1/echo"

	daemonCalled := false
	withRecoveryHooks(t, true, true, func() { daemonCalled = true })

	t.Setenv("NANO_BRAIN_NO_AUTO_START", "")
	data, status, err := doRequest("GET", target, nil)
	if err != nil {
		t.Fatalf("happy path doRequest error = %v", err)
	}
	if status != http.StatusOK {
		t.Errorf("status = %d", status)
	}
	if !strings.Contains(string(data), "retried") {
		t.Errorf("body = %q", data)
	}
	if daemonCalled {
		t.Error("daemon should NOT be called when server is reachable")
	}
}

func TestDoRequest_BodyBufferedForReplay(t *testing.T) {
	var bodies []string
	var mu sync.Mutex

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer ts.Close()
	pointHTTPClientAt(t, ts)

	body := bytes.NewReader([]byte(`{"hello":"world"}`))
	_, _, err := doRequest("POST", ts.URL+"/test", body)
	if err != nil {
		t.Fatalf("happy path failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 || bodies[0] != `{"hello":"world"}` {
		t.Errorf("expected body forwarded once intact, got %v", bodies)
	}
}

// Regression test for #623: the old two-pass parser never consumed --root's
// value, so `init --root <path>` failed with "unexpected argument" in every
// syntax form. A single-pass parser must consume values exactly once.
func TestParseInitArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    initFlags
		wantErr string
	}{
		{
			name: "root with separate value",
			args: []string{"--root", "/path/to/dir"},
			want: initFlags{hasRoot: true, root: "/path/to/dir"},
		},
		{
			name: "root with all registration flags",
			args: []string{"--root", "/p", "--workspace", "myws", "--json", "--force"},
			want: initFlags{hasRoot: true, root: "/p", workspace: "myws", jsonFlag: true, forceFlag: true},
		},
		{
			name: "yes plus root",
			args: []string{"--yes", "--root", "/path/to/dir"},
			want: initFlags{hasRoot: true, hasYes: true, root: "/path/to/dir"},
		},
		{
			name: "install target",
			args: []string{"--", "claude"},
			want: initFlags{installTarget: "claude"},
		},
		{
			name: "empty args",
			args: nil,
			want: initFlags{},
		},
		{
			name:    "root missing value",
			args:    []string{"--root"},
			wantErr: "--root requires a value",
		},
		{
			name:    "workspace missing value",
			args:    []string{"--root", "/p", "--workspace"},
			wantErr: "--workspace requires a value",
		},
		{
			name:    "double dash missing target",
			args:    []string{"--"},
			wantErr: "-- requires an agent target",
		},
		{
			name:    "unknown flag",
			args:    []string{"--root=/p"},
			wantErr: "unknown flag: --root=/p",
		},
		{
			name:    "bare argument",
			args:    []string{"/path/to/dir"},
			wantErr: "unexpected argument: /path/to/dir",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseInitArgs(tt.args)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("parseInitArgs(%v) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestCLIHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_CLI_HELPER_PROCESS") != "1" {
		return
	}
	for i, a := range os.Args {
		if a == "--" {
			os.Args = append([]string{"nano-brain"}, os.Args[i+1:]...)
			main()
			os.Exit(0)
		}
	}
	os.Exit(2)
}

func invokeCLI(t *testing.T, env map[string]string, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	cmdArgs := append([]string{"-test.run=^TestCLIHelperProcess$", "--"}, args...)
	cmd := exec.Command(os.Args[0], cmdArgs...)
	baseEnv := make([]string, 0, len(os.Environ())+len(env)+4)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if _, overridden := env[k]; overridden {
			continue
		}
		baseEnv = append(baseEnv, kv)
	}
	baseEnv = append(baseEnv, "GO_WANT_CLI_HELPER_PROCESS=1")
	for k, v := range env {
		baseEnv = append(baseEnv, k+"="+v)
	}
	cmd.Env = baseEnv

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return outBuf.String(), errBuf.String(), exitErr.ExitCode()
		}
		t.Fatalf("invokeCLI(%v) failed: %v", args, err)
	}
	return outBuf.String(), errBuf.String(), 0
}

func TestStubCmdHelpSubprocessHelper(t *testing.T) {
	if os.Getenv("GO_WANT_STUB_HELP_HELPER") != "1" {
		return
	}
	var args []string
	if raw := os.Getenv("NB_TEST_STUB_ARGS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			os.Stderr.WriteString("bad NB_TEST_STUB_ARGS: " + err.Error() + "\n")
			os.Exit(99)
		}
	}
	switch os.Getenv("NB_TEST_STUB_CMD") {
	case "query":
		runQueryCmd(args)
	case "search":
		runSearchCmd(args)
	case "vsearch":
		runVSearchCmd(args)
	default:
		os.Stderr.WriteString("unknown NB_TEST_STUB_CMD\n")
		os.Exit(98)
	}
	os.Exit(0)
}

func execStubCmdInSubprocess(t *testing.T, subcmd string, args []string) (stdout, stderr string, exitCode int) {
	t.Helper()
	var serverHits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	u := strings.TrimPrefix(ts.URL, "http://")
	hostPort := strings.SplitN(u, ":", 2)

	encodedArgs, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestStubCmdHelpSubprocessHelper$")
	cmd.Env = append(os.Environ(),
		"GO_WANT_STUB_HELP_HELPER=1",
		"NB_TEST_STUB_CMD="+subcmd,
		"NB_TEST_STUB_ARGS="+string(encodedArgs),
		"NANO_BRAIN_HOST="+hostPort[0],
		"NANO_BRAIN_PORT="+hostPort[1],
		"NANO_BRAIN_NO_AUTO_START=1",
	)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	runErr := cmd.Run()
	if hits := serverHits.Load(); hits > 0 {
		t.Errorf("%s %v unexpectedly sent %d HTTP request(s) to server", subcmd, args, hits)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return outBuf.String(), errBuf.String(), exitErr.ExitCode()
		}
		t.Fatalf("subprocess run failed: %v", runErr)
	}
	return outBuf.String(), errBuf.String(), 0
}

func TestCLI_ConfigFlagWhitespaceAndThreading(t *testing.T) {
	t.Run("init --yes trims --config whitespace and writes trimmed path", func(t *testing.T) {
		h := &orchestratorHooks{}
		withOrchestratorHooks(t, h)

		dir := t.TempDir()
		t.Chdir(dir)
		cfgPath := filepath.Join(dir, "custom-init.yml")
		t.Setenv("NANO_BRAIN_CONFIG", "")

		var doctorArg string
		runDoctorChecksFn = func(p string) []doctor.Check {
			h.doctorCalls++
			doctorArg = p
			return []doctor.Check{{Name: "PostgreSQL", Status: "ok", Detail: "127.0.0.1:5432"}}
		}

		_, _ = captureOutput(t, func() {
			runNonInteractiveInit("  " + cfgPath + "  ")
		})

		if _, err := os.Stat(cfgPath); err != nil {
			t.Fatalf("expected config written at trimmed path %q: %v", cfgPath, err)
		}
		if doctorArg != cfgPath {
			t.Errorf("doctor received configPath = %q, want trimmed %q", doctorArg, cfgPath)
		}
	})

	t.Run("status threads --config with surrounding whitespace to HTTP client", func(t *testing.T) {
		envSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"from-env"}`))
		}))
		defer envSrv.Close()

		flagSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"from-flag"}`))
		}))
		defer flagSrv.Close()

		envHostPort := strings.Split(strings.TrimPrefix(envSrv.URL, "http://"), ":")
		flagHostPort := strings.Split(strings.TrimPrefix(flagSrv.URL, "http://"), ":")

		dir := t.TempDir()
		envCfg := filepath.Join(dir, "env.yml")
		flagCfg := filepath.Join(dir, "flag.yml")
		if err := os.WriteFile(envCfg, []byte(fmt.Sprintf("server:\n  host: %s\n  port: %s\n", envHostPort[0], envHostPort[1])), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(flagCfg, []byte(fmt.Sprintf("server:\n  host: %s\n  port: %s\n", flagHostPort[0], flagHostPort[1])), 0o600); err != nil {
			t.Fatal(err)
		}

		stdout, stderr, code := invokeCLI(t, map[string]string{
			"HOME":                     dir,
			"NANO_BRAIN_CONFIG":        envCfg,
			"NANO_BRAIN_HOST":          "",
			"NANO_BRAIN_PORT":          "",
			"NANO_BRAIN_NO_AUTO_START": "1",
		}, "--config", "  "+flagCfg+"  ", "status", "--json")

		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, stderr)
		}
		if !strings.Contains(stdout, `"from-flag"`) {
			t.Errorf("status did not use --config (trimmed): stdout = %q, stderr = %q", stdout, stderr)
		}
	})

	t.Run("logs threads --config with surrounding whitespace", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "custom.log")
		if err := os.WriteFile(logPath, []byte("hello-from-custom-log-233\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(dir, "logs-cfg.yml")
		if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf("logging:\n  file: %q\n", logPath)), 0o600); err != nil {
			t.Fatal(err)
		}

		stdout, stderr, code := invokeCLI(t, map[string]string{
			"HOME":              dir,
			"NANO_BRAIN_CONFIG": "",
		}, "--config", "  "+cfgPath+"  ", "logs", "-n", "5")

		if code != 0 {
			t.Fatalf("logs exit code = %d, stderr = %q", code, stderr)
		}
		if !strings.Contains(stdout, "hello-from-custom-log-233") {
			t.Errorf("logs stdout = %q, want custom log line", stdout)
		}
	})
}

func TestRecoverFromConnectionRefused_PassesRawCLIConfigPath(t *testing.T) {
	setupHealthyTarget := func(t *testing.T) {
		t.Helper()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(ts.Close)
		pointHTTPClientAt(t, ts)
	}

	withCLIConfigState := func(t *testing.T, val string) {
		t.Helper()
		origFlag := cliConfigPath
		cliConfigPath = val
		resetClientConfigWarnState()
		t.Cleanup(func() {
			cliConfigPath = origFlag
			resetClientConfigWarnState()
		})
	}

	t.Run("zero-config auto-start passes empty path and emits zero --config warning", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("NANO_BRAIN_CONFIG", "")
		t.Setenv("NANO_BRAIN_NO_AUTO_START", "")
		setupHealthyTarget(t)
		withCLIConfigState(t, "")
		withRecoveryHooks(t, true, true, nil)

		gotPath := "<uncalled>"
		runServeDaemonFn = func(cfgPath string) {
			gotPath = cfgPath
			_ = resolveConfigPathOnce(cfgPath)
		}

		_, stderr := captureOutput(t, func() {
			if !recoverFromConnectionRefused("127.0.0.1", 19991) {
				t.Error("recoverFromConnectionRefused() = false, want true")
			}
		})

		if gotPath != "" {
			t.Errorf("runServeDaemonFn received %q, want empty string", gotPath)
		}
		if strings.Contains(stderr, "WARNING:") || strings.Contains(stderr, "--config") {
			t.Errorf("unexpected config warning on zero-config auto-start: %q", stderr)
		}
	})

	t.Run("missing NANO_BRAIN_CONFIG on auto-start attributes warning to env not --config", func(t *testing.T) {
		dir := t.TempDir()
		missing := filepath.Join(dir, "missing-env.yml")
		t.Setenv("HOME", dir)
		t.Setenv("NANO_BRAIN_CONFIG", missing)
		t.Setenv("NANO_BRAIN_NO_AUTO_START", "")
		setupHealthyTarget(t)
		withCLIConfigState(t, "")
		withRecoveryHooks(t, true, true, nil)

		gotPath := "<uncalled>"
		runServeDaemonFn = func(cfgPath string) {
			gotPath = cfgPath
			_ = resolveConfigPathOnce(cfgPath)
		}

		_, stderr := captureOutput(t, func() {
			_ = recoverFromConnectionRefused("127.0.0.1", 19991)
		})

		if gotPath != "" {
			t.Errorf("runServeDaemonFn received %q, want empty string", gotPath)
		}
		if strings.Count(stderr, "WARNING:") != 1 {
			t.Errorf("expected 1 WARNING on stderr, got %d: %q", strings.Count(stderr, "WARNING:"), stderr)
		}
		if !strings.Contains(stderr, "NANO_BRAIN_CONFIG env") || strings.Contains(stderr, "--config flag") {
			t.Errorf("stderr misattributed source: %q", stderr)
		}
	})

	t.Run("explicit --config passes raw cliConfigPath", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "explicit.yml")
		if err := os.WriteFile(cfgPath, []byte("server:\n  port: 3199\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rawFlag := "  " + cfgPath + "  "
		t.Setenv("NANO_BRAIN_CONFIG", "")
		t.Setenv("NANO_BRAIN_NO_AUTO_START", "")
		setupHealthyTarget(t)
		withCLIConfigState(t, rawFlag)
		withRecoveryHooks(t, true, true, nil)

		var gotPath string
		runServeDaemonFn = func(p string) {
			gotPath = p
			_ = resolveConfigPathOnce(p)
		}

		_, stderr := captureOutput(t, func() {
			_ = recoverFromConnectionRefused("127.0.0.1", 19991)
		})

		if gotPath != rawFlag {
			t.Errorf("runServeDaemonFn received %q, want raw %q", gotPath, rawFlag)
		}
		if strings.Contains(stderr, "WARNING:") {
			t.Errorf("unexpected WARNING for valid --config: %q", stderr)
		}
	})
}

func TestClientCmd_MissingExplicitConfigWarnsOnce(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","version":"test"}`))
	}))
	defer ts.Close()
	hostPort := strings.Split(strings.TrimPrefix(ts.URL, "http://"), ":")

	t.Run("status --json with missing NANO_BRAIN_CONFIG warns once on stderr", func(t *testing.T) {
		dir := t.TempDir()
		missing := filepath.Join(dir, "missing-client-env.yml")

		stdout, stderr, code := invokeCLI(t, map[string]string{
			"HOME":                     dir,
			"NANO_BRAIN_CONFIG":        missing,
			"NANO_BRAIN_HOST":          hostPort[0],
			"NANO_BRAIN_PORT":          hostPort[1],
			"NANO_BRAIN_NO_AUTO_START": "1",
		}, "status", "--json")

		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, stderr)
		}
		if got := strings.Count(stderr, "WARNING:"); got != 1 {
			t.Errorf("WARNING count = %d, want 1; stderr = %q", got, stderr)
		}
		if !strings.Contains(stderr, "NANO_BRAIN_CONFIG env") || !strings.Contains(stderr, missing) {
			t.Errorf("stderr = %q, want NANO_BRAIN_CONFIG env and %q", stderr, missing)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
			t.Fatalf("stdout is not valid JSON (%q): %v", stdout, err)
		}
		if parsed["status"] != "ok" {
			t.Errorf("parsed status = %v, want ok", parsed["status"])
		}
	})

	t.Run("status --json with missing --config warns once on stderr", func(t *testing.T) {
		dir := t.TempDir()
		missing := filepath.Join(dir, "missing-client-flag.yml")

		stdout, stderr, code := invokeCLI(t, map[string]string{
			"HOME":                     dir,
			"NANO_BRAIN_CONFIG":        "",
			"NANO_BRAIN_HOST":          hostPort[0],
			"NANO_BRAIN_PORT":          hostPort[1],
			"NANO_BRAIN_NO_AUTO_START": "1",
		}, "--config", missing, "status", "--json")

		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, stderr)
		}
		if got := strings.Count(stderr, "WARNING:"); got != 1 {
			t.Errorf("WARNING count = %d, want 1; stderr = %q", got, stderr)
		}
		if !strings.Contains(stderr, "--config flag") || !strings.Contains(stderr, missing) {
			t.Errorf("stderr = %q, want --config flag and %q", stderr, missing)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
			t.Fatalf("stdout is not valid JSON (%q): %v", stdout, err)
		}
	})
}

func TestResolveClientConfigPath_ResetAndCount2Idempotent(t *testing.T) {
	const fixedMissing = "/tmp/nano-brain-233-fixed-nonexistent-config.yml"
	if _, err := os.Stat(fixedMissing); err == nil {
		t.Skipf("%s unexpectedly exists on host", fixedMissing)
	}

	origFlag := cliConfigPath
	cliConfigPath = ""
	resetClientConfigWarnState()
	t.Cleanup(func() {
		cliConfigPath = origFlag
		resetClientConfigWarnState()
	})

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("NANO_BRAIN_CONFIG", fixedMissing)

	// 1st probe emits warning; 2nd probe in same state is deduplicated.
	_, err1 := captureOutput(t, func() { _ = resolveClientConfigPath() })
	if strings.Count(err1, "WARNING:") != 1 {
		t.Fatalf("first probe stderr = %q, want 1 WARNING", err1)
	}
	_, err2 := captureOutput(t, func() { _ = resolveClientConfigPath() })
	if err2 != "" {
		t.Fatalf("second probe stderr = %q, want empty (deduplicated)", err2)
	}

	// Clearing NANO_BRAIN_CONFIG yields warn == "" and resets lastClientConfigWarn.
	t.Setenv("NANO_BRAIN_CONFIG", "")
	_, errClean := captureOutput(t, func() { _ = resolveClientConfigPath() })
	if errClean != "" {
		t.Fatalf("clean probe stderr = %q, want empty", errClean)
	}

	// Re-pointing at the same fixed missing path warns again because state reset.
	t.Setenv("NANO_BRAIN_CONFIG", fixedMissing)
	_, err3 := captureOutput(t, func() { _ = resolveClientConfigPath() })
	if strings.Count(err3, "WARNING:") != 1 {
		t.Fatalf("post-reset probe stderr = %q, want 1 WARNING", err3)
	}
}

func assertAllStubFlagsDocumented(t *testing.T, subcmd, text string) {
	t.Helper()
	requiredTokens := []string{
		"Usage: nano-brain " + subcmd,
		"--workspace",
		"--scope",
		"--tags",
		"--created-after",
		"--created-before",
		"--updated-after",
		"--updated-before",
		"--json",
	}
	for _, tok := range requiredTokens {
		if !strings.Contains(text, tok) {
			t.Errorf("%s help/usage missing %q in:\n%s", subcmd, tok, text)
		}
	}
}

// Regression test for #236: query, search, and vsearch must support --help/-h
// and document --tags alongside all other supported stub flags.
func TestStubCmd_HelpFlag(t *testing.T) {
	cases := []struct {
		subcmd string
		args   []string
	}{
		{"query", []string{"--help"}},
		{"query", []string{"-h"}},
		{"query", []string{"-h", "--scope=all"}},
		{"search", []string{"--help"}},
		{"search", []string{"-h"}},
		{"vsearch", []string{"--help"}},
		{"vsearch", []string{"-h"}},
	}
	for _, tc := range cases {
		name := tc.subcmd + "_" + strings.Join(tc.args, "_")
		t.Run(name, func(t *testing.T) {
			stdout, stderr, code := execStubCmdInSubprocess(t, tc.subcmd, tc.args)
			if code != 0 {
				t.Errorf("exit code = %d, want 0 (stderr=%q)", code, stderr)
			}
			if stderr != "" {
				t.Errorf("expected empty stderr on help, got %q", stderr)
			}
			assertAllStubFlagsDocumented(t, tc.subcmd, stdout)
		})
	}
}

// Regression test for #236: empty-arg / missing-arg usage output for query,
// search, and vsearch must also document --tags and all other supported flags.
func TestStubCmd_EmptyArgsUsage(t *testing.T) {
	for _, subcmd := range []string{"query", "search", "vsearch"} {
		t.Run(subcmd, func(t *testing.T) {
			stdout, stderr, code := execStubCmdInSubprocess(t, subcmd, nil)
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if stdout != "" {
				t.Errorf("expected empty stdout on usage error, got %q", stdout)
			}
			assertAllStubFlagsDocumented(t, subcmd, stderr)
		})
	}
}

// Regression test for #236: top-level `nano-brain help` (printUsage) lists
// flags inline for query, search, and vsearch and must include --tags on each.
func TestPrintUsage_SearchCommandsDocumentTags(t *testing.T) {
	var buf bytes.Buffer
	printUsage(&buf)
	lines := strings.Split(buf.String(), "\n")

	for _, subcmd := range []string{"query", "search", "vsearch"} {
		found := false
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, subcmd+" ") {
				found = true
				for _, flagName := range []string{"--workspace", "--scope", "--tags"} {
					if !strings.Contains(trimmed, flagName) {
						t.Errorf("printUsage() %s line missing %q: %q", subcmd, flagName, trimmed)
					}
				}
			}
		}
		if !found {
			t.Errorf("printUsage() missing command summary line for %q", subcmd)
		}
	}
}

func TestParseStubFlags_HelpAndDashQuery(t *testing.T) {
	for _, flagArg := range []string{"--help", "-h"} {
		f, errMsg := parseStubFlags([]string{flagArg})
		if errMsg != "" {
			t.Fatalf("parseStubFlags(%q) unexpected error: %q", flagArg, errMsg)
		}
		if !f.help {
			t.Errorf("parseStubFlags(%q) help = false, want true", flagArg)
		}
	}

	// Single-dash search terms other than -h must remain valid query strings.
	f, errMsg := parseStubFlags([]string{"-race", "--workspace", "ws1"})
	if errMsg != "" {
		t.Fatalf("parseStubFlags(-race) unexpected error: %q", errMsg)
	}
	if f.help {
		t.Error("parseStubFlags(-race) help = true, want false")
	}
	if f.query != "-race" {
		t.Errorf("parseStubFlags(-race) query = %q, want %q", f.query, "-race")
	}
}
