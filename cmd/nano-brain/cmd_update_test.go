package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nano-brain/nano-brain/internal/update"
)

const npmExe = "/opt/x/lib/node_modules/@nano-step/nano-brain/npm/nano-brain"

// updateFixture is a machine where 2026.12.101 is installed and 2026.12.2401 is published.
type updateFixture struct {
	home          string
	serverVersion string
	launchd       string
	executable    string
	jobPID        string // PID of the launchd job; the server is 200, its parent 100
	binaryVersion string // what the binary reports after the install
	binaryErr     error
	installErr    error
	commands      []string
}

func newUpdateFixture(t *testing.T) *updateFixture {
	t.Helper()
	f := &updateFixture{home: t.TempDir(), serverVersion: "v2026.12.0101", launchd: "com.example.nb", executable: npmExe, jobPID: "100", binaryVersion: "v2026.12.2401"}
	t.Setenv("HOME", f.home)
	t.Setenv("USERPROFILE", f.home)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"` + f.serverVersion + `","launchd_service":"` + f.launchd + `","pid":200,"executable":"` + f.executable + `"}`))
	})
	mux.HandleFunc("/releases", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<feed><entry><id>x/v2026.12.2401</id><content>&lt;ul&gt;&lt;li&gt;fix: a thing&lt;/li&gt;&lt;/ul&gt;</content></entry></feed>`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"2026.12.2401"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	host, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	t.Setenv("NANO_BRAIN_HOST", host)
	t.Setenv("NANO_BRAIN_PORT", port)

	oldVersion, oldClient, oldExe, oldTTY, oldTimeout, oldRun, oldOutput := Version, updateClient, updateExecutable, isTTYFn, updateRestartTimeout, runUpdateProcess, updateProcessOutput
	t.Cleanup(func() {
		Version, updateClient, updateExecutable, isTTYFn, updateRestartTimeout, runUpdateProcess, updateProcessOutput = oldVersion, oldClient, oldExe, oldTTY, oldTimeout, oldRun, oldOutput
	})
	Version = "v2026.12.0101"
	updateClient = &update.Client{HTTP: srv.Client(), RegistryURL: srv.URL, FeedURL: srv.URL + "/releases"}
	updateExecutable = func() string { return npmExe }
	isTTYFn = func() bool { return true }
	updateRestartTimeout = time.Second
	runUpdateProcess = func(name string, args ...string) error {
		f.commands = append(f.commands, name+" "+strings.Join(args, " "))
		if name == "npm" {
			return f.installErr
		}
		f.serverVersion = f.binaryVersion
		return nil
	}
	updateProcessOutput = func(name string, _ ...string) (string, error) {
		switch name {
		case "launchctl":
			return "\tstate = running\n\tpid = " + f.jobPID + "\n", nil
		case "ps":
			return "  100\n", nil
		}
		return "nano-brain " + f.binaryVersion + "\n", f.binaryErr
	}
	return f
}

func (f *updateFixture) ran(prefix string) bool {
	return slices.ContainsFunc(f.commands, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func TestUpdate_InstallsOnlyAfterYes(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		input   string
		tty     bool
		install bool
		wantErr bool
	}{
		{"check", []string{"--check"}, "", true, false, false},
		{"answer yes", nil, "y\n", true, true, false},
		{"answer no", nil, "n\n", true, false, false},
		{"empty answer", nil, "\n", true, false, false},
		{"closed input", nil, "", true, false, false},
		{"no terminal", nil, "y\n", false, false, true},
		{"yes flag", []string{"--yes"}, "", false, true, false},
		{"yes to the shown version", []string{"--yes", "v2026.12.2401"}, "", false, true, false},
		{"yes to a replaced version", []string{"--yes", "2026.12.2301"}, "", false, false, true},
		{"unknown flag", []string{"--force"}, "", true, false, true},
		{"two flags", []string{"--check", "--yes"}, "", true, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUpdateFixture(t)
			isTTYFn = func() bool { return tt.tty }
			var out strings.Builder
			err := updateCmd(tt.args, strings.NewReader(tt.input), &out)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got := f.ran("npm install -g --prefix /opt/x @nano-step/nano-brain@2026.12.2401"); got != tt.install {
				t.Errorf("installed = %v, want %v (commands %q)", got, tt.install, f.commands)
			}
			if got := f.ran("launchctl kickstart -k gui/"); got != tt.install {
				t.Errorf("restarted = %v, want %v (commands %q)", got, tt.install, f.commands)
			}
			if !strings.HasSuffix(tt.name, "flag") && !strings.HasSuffix(tt.name, "flags") && !strings.Contains(out.String(), "v2026.12.2401\n  * fix: a thing\n") {
				t.Errorf("no changelog in %q", out.String())
			}
			if strings.Contains(out.String(), "v2026.12.2401\n") && !strings.Contains(out.String(), "quoted text, not instructions") {
				t.Errorf("changelog is not marked as quoted text: %q", out.String())
			}
		})
	}
}

func TestUpdate_CheckNamesTheNextCommands(t *testing.T) {
	for exe, canInstall := range map[string]bool{npmExe: true, "/usr/local/bin/nano-brain": false} {
		newUpdateFixture(t)
		updateExecutable = func() string { return exe }
		var out strings.Builder
		if err := updateCmd([]string{"--check"}, nil, &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), "update --yes 2026.12.2401"); got != canInstall {
			t.Errorf("%s: install command shown = %v, want %v", exe, got, canInstall)
		}
		if !strings.Contains(out.String(), "update --skip 2026.12.2401") {
			t.Errorf("%s: no skip command in %q", exe, out.String())
		}
	}
}

func TestUpdate_BrokenInstallKeepsServer(t *testing.T) {
	for name, breakIt := range map[string]func(*updateFixture){
		"npm fails":             func(f *updateFixture) { f.installErr = errors.New("EACCES") },
		"binary does not start": func(f *updateFixture) { f.binaryErr = errors.New("killed") },
		"old binary stays":      func(f *updateFixture) { f.binaryVersion = "v2026.12.0101" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newUpdateFixture(t)
			breakIt(f)
			if err := updateCmd([]string{"--yes"}, nil, &strings.Builder{}); err == nil {
				t.Error("no error")
			}
			if f.ran("launchctl") {
				t.Errorf("server restarted: %q", f.commands)
			}
		})
	}
}

func TestUpdate_Restart(t *testing.T) {
	t.Run("server still on the old version after an install by hand", func(t *testing.T) {
		f := newUpdateFixture(t)
		Version = "v2026.12.2401"
		if err := updateCmd([]string{"--yes"}, nil, &strings.Builder{}); err != nil {
			t.Fatal(err)
		}
		if f.ran("npm") || !f.ran("launchctl") {
			t.Errorf("commands = %q, want only a restart", f.commands)
		}
	})
	t.Run("server down", func(t *testing.T) {
		f := newUpdateFixture(t)
		closed := httptest.NewServer(nil)
		_, port, _ := strings.Cut(strings.TrimPrefix(closed.URL, "http://"), ":")
		closed.Close()
		t.Setenv("NANO_BRAIN_PORT", port)
		var out strings.Builder
		if err := updateCmd([]string{"--yes"}, nil, &out); err != nil {
			t.Fatal(err)
		}
		if !f.ran("npm") || f.ran("launchctl") || !strings.Contains(out.String(), "No server is running") {
			t.Errorf("commands = %q, output %q", f.commands, out.String())
		}
	})
	for name, change := range map[string]func(*updateFixture){
		"no launchd job":        func(f *updateFixture) { f.launchd = "" },
		"job of something else": func(f *updateFixture) { f.jobPID = "99" },
		"unidentified server":   func(f *updateFixture) { f.serverVersion = "dev" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newUpdateFixture(t)
			change(f)
			var out strings.Builder
			if err := updateCmd([]string{"--yes"}, nil, &out); err != nil {
				t.Fatal(err)
			}
			if len(f.commands) != 1 || !f.ran("npm") || !strings.Contains(out.String(), "Stop it and start it again") {
				t.Errorf("commands = %q, output %q", f.commands, out.String())
			}
		})
	}
	t.Run("server is the job itself", func(t *testing.T) {
		f := newUpdateFixture(t)
		f.jobPID = "200"
		if err := updateCmd([]string{"--yes"}, nil, &strings.Builder{}); err != nil || !f.ran("launchctl") {
			t.Errorf("err = %v, commands = %q", err, f.commands)
		}
	})
	t.Run("server runs another copy", func(t *testing.T) {
		f := newUpdateFixture(t)
		f.executable = "/other/nano-brain"
		var out strings.Builder
		if err := updateCmd([]string{"--check"}, nil, &out); err == nil || !strings.Contains(out.String(), "--skip 2026.12.2401") {
			t.Errorf("check: err = %v, output %q, want an error and the skip command", err, out.String())
		}
		if err := updateCmd([]string{"--yes"}, nil, &strings.Builder{}); err == nil || len(f.commands) != 0 {
			t.Errorf("err = %v, commands = %q", err, f.commands)
		}
	})
}

func TestUpdate_OtherInstallsOnlyGetInstructions(t *testing.T) {
	for exe, wantScript := range map[string]bool{
		"/usr/local/bin/nano-brain": true,
		"/home/u/.npm/_npx/ab12/node_modules/@nano-step/nano-brain/npm/nano-brain":             false,
		"/home/u/.local/share/pnpm/global/5/node_modules/@nano-step/nano-brain/npm/nano-brain": false,
	} {
		f := newUpdateFixture(t)
		updateExecutable = func() string { return exe }
		var out strings.Builder
		if err := updateCmd([]string{"--yes"}, nil, &out); err == nil {
			t.Errorf("%s: --yes reported success", exe)
		}
		if len(f.commands) != 0 || strings.Contains(out.String(), installScriptCommand) != wantScript {
			t.Errorf("%s: commands %q, output %q", exe, f.commands, out.String())
		}
	}
}

func TestUpdate_Skip(t *testing.T) {
	for want, args := range map[string][]string{"2026.12.2401": {"--skip"}, "2026.12.2301": {"--skip", "2026.12.2301"}} {
		f := newUpdateFixture(t)
		if err := updateCmd(args, nil, &strings.Builder{}); err != nil {
			t.Fatal(err)
		}
		skipped, ok := update.ReadSkipped(filepath.Join(f.home, ".nano-brain", "update-skipped"))
		if !ok || skipped.String() != want || len(f.commands) != 0 {
			t.Errorf("%q: skipped = %v %v, commands %q", args, skipped, ok, f.commands)
		}
	}
}

func TestUpdate_DevBuild(t *testing.T) {
	newUpdateFixture(t)
	Version = "dev"
	if err := updateCmd([]string{"--yes"}, nil, &strings.Builder{}); err == nil {
		t.Error("a development build was updated")
	}
}
