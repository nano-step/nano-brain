package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type agentEnv struct {
	home, project, bin, log string
}

// newAgentEnv gives a temp home and project, with only fake CLIs on PATH.
func newAgentEnv(t *testing.T) agentEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent CLIs are shell scripts")
	}
	e := agentEnv{home: t.TempDir(), project: t.TempDir(), bin: t.TempDir()}
	e.log = filepath.Join(e.bin, "calls.log")
	t.Setenv("HOME", e.home)
	t.Setenv("PATH", e.bin)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("NANO_BRAIN_MCP_URL", "")
	t.Chdir(e.project)
	return e
}

func (e agentEnv) cli(t *testing.T, name, body string) {
	t.Helper()
	script := "#!/bin/sh\necho \"" + name + " $*\" >> '" + e.log + "'\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(e.bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// allAgents installs fake claude and codex CLIs that record the server they
// were given, and the Pi and omp agent directories.
func (e agentEnv) allAgents(t *testing.T) {
	t.Helper()
	e.cli(t, "claude", `if [ "$2" = add ]; then printf '{"mcpServers":{"nano-brain":{"type":"http","url":"%s"}}}' "$8" > "$HOME/.claude.json"; fi`)
	e.cli(t, "codex", `if [ "$2" = add ]; then printf '[mcp_servers.nano-brain]\nurl = "%s"\n' "$5" > "$HOME/.codex/config.toml"; fi`)
	for _, dir := range []string{".codex", ".pi/agent", ".omp/agent"} {
		if err := os.MkdirAll(e.path(dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func (e agentEnv) path(rel string) string { return filepath.Join(e.home, rel) }

func (e agentEnv) put(t *testing.T, path, content string) {
	t.Helper()
	if !filepath.IsAbs(path) {
		path = e.path(path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e agentEnv) read(t *testing.T, path string) string {
	t.Helper()
	if !filepath.IsAbs(path) {
		path = e.path(path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (e agentEnv) calls() string {
	data, _ := os.ReadFile(e.log)
	return string(data)
}

// onlyBackup returns the one backup folder made for the agent.
func (e agentEnv) onlyBackup(t *testing.T, agent string) string {
	t.Helper()
	backups, _ := filepath.Glob(e.path(".nano-brain/backup/skills/" + agent + "-*"))
	if len(backups) != 1 {
		t.Fatalf("%s backups = %v", agent, backups)
	}
	return backups[0]
}

// snapshot lists everything under home and project with its content.
func (e agentEnv) snapshot(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, root := range []string{e.home, e.project} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			b.WriteString(path)
			if d.Type()&fs.ModeSymlink != 0 {
				dest, err := os.Readlink(path)
				b.WriteString(" -> " + dest)
				if err != nil {
					return err
				}
			} else if !d.IsDir() {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				b.WriteString(" " + string(data))
			}
			b.WriteString("\n")
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return b.String()
}

func setup(t *testing.T, command string, args []string, input string, tty bool) (string, int) {
	t.Helper()
	var out strings.Builder
	code := runAgentSetup(command, args, strings.NewReader(input), tty, &out)
	return out.String(), code
}

func mustSetup(t *testing.T, command string) string {
	t.Helper()
	out, code := setup(t, command, []string{"--yes"}, "", false)
	if code != 0 {
		t.Fatalf("%s exit = %d\n%s", command, code, out)
	}
	return out
}

func wantContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

const (
	claudeSkillFile = ".claude/skills/nano-brain/SKILL.md"
	sharedSkillFile = ".agents/skills/nano-brain/SKILL.md"
)

func TestInstall_FreshForEveryAgent(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)

	out := mustSetup(t, "install")

	url := resolveMCPURL("/.dockerenv")
	for _, file := range []string{claudeSkillFile, sharedSkillFile} {
		wantContains(t, e.read(t, file), "name: nano-brain", "installed-by: nano-brain install")
		e.read(t, filepath.Join(filepath.Dir(file), "references", "cli-and-http.md"))
	}
	wantContains(t, e.calls(),
		"claude mcp add --scope user --transport http nano-brain "+url,
		"codex mcp add nano-brain --url "+url)
	wantContains(t, e.read(t, ".pi/agent/mcp.json"), url, `"exposure": "direct"`)
	omp := e.read(t, ".omp/agent/mcp.json")
	wantContains(t, omp, url)
	if strings.Contains(omp, "exposure") {
		t.Errorf("omp entry has exposure: %s", omp)
	}
	wantContains(t, out, "/nano-brain in Claude Code", "$nano-brain in Codex", "/skill:nano-brain in Pi and omp")

	before, calls := e.snapshot(t), e.calls()
	out, code := setup(t, "install", nil, "", false)
	if code != 0 {
		t.Errorf("second run exit = %d\n%s", code, out)
	}
	wantContains(t, out, "Nothing to change.", "up to date")
	if e.snapshot(t) != before || e.calls() != calls {
		t.Errorf("second run changed something:\n%s\n%s", out, e.calls())
	}
}

func TestInstall_KeepsExistingServers(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	const url = "http://example.test:9000/mcp"
	configs := []string{".claude.json", ".pi/agent/mcp.json", ".omp/agent/mcp.json", ".codex/config.toml"}
	e.put(t, ".claude.json", `{"mcpServers":{"nano-brain":{"url":"`+url+`"}}}`)
	e.put(t, ".codex/config.toml", "[mcp_servers.nano-brain]\nurl = \""+url+"\"\n")
	e.put(t, ".pi/agent/mcp.json", `{"theme":"dark","mcpServers":{"other":{"command":"x"},"nano-brain":{"url":"`+url+`","headers":{"X":"y"}}}}`)
	e.put(t, ".omp/agent/mcp.json", `{"mcpServers":{"nano-brain":{"url":"`+url+`"}}}`)

	out := mustSetup(t, "install")

	wantContains(t, out, "Keeping it", url)
	if e.calls() != "" {
		t.Errorf("CLI was called: %s", e.calls())
	}
	for _, config := range configs {
		got := e.read(t, config)
		wantContains(t, got, url)
		if strings.Contains(got, ":3100") {
			t.Errorf("%s got a new url: %s", config, got)
		}
	}
	wantContains(t, e.read(t, ".pi/agent/mcp.json"),
		`"exposure": "direct"`, `"theme": "dark"`, `"other"`, `"headers"`)
}

func TestInstall_HidesCredentialsInURL(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	e.put(t, ".claude.json", `{"mcpServers":{"nano-brain":{"url":"http://host/mcp?token=s3cret"}}}`)
	t.Setenv("NANO_BRAIN_MCP_URL", "http://user:pw0rd@host/mcp")
	e.cli(t, "codex", `echo "bad url $5"; exit 1`)

	out, _ := setup(t, "install", []string{"--yes"}, "", false)

	if strings.Contains(out, "s3cret") || strings.Contains(out, "pw0rd") {
		t.Errorf("output shows a credential:\n%s", out)
	}
}

func TestInstall_BacksUpForeignSkill(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	e.put(t, claudeSkillFile, "---\nname: nano-brain\n---\nmine\n")

	out := mustSetup(t, "install")

	backups, _ := filepath.Glob(e.path(".nano-brain/backup/skills/claude-*"))
	if len(backups) != 1 {
		t.Fatalf("backups = %v\n%s", backups, out)
	}
	wantContains(t, out, "wasn't installed by nano-brain", backups[0])
	wantContains(t, e.read(t, filepath.Join(backups[0], "SKILL.md")), "mine")
	wantContains(t, e.read(t, claudeSkillFile), "installed-by: nano-brain install")
}

func TestInstall_DoesNotWriteThroughSymlink(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	elsewhere := t.TempDir()
	// It carries our marker, so only the link itself makes it foreign.
	const theirs = "---\nname: nano-brain\nmetadata:\n  installed-by: nano-brain install\n---\ntheirs\n"
	e.put(t, filepath.Join(elsewhere, "SKILL.md"), theirs)
	target := e.path(".claude/skills/nano-brain")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, target); err != nil {
		t.Fatal(err)
	}

	mustSetup(t, "install")

	if got := e.read(t, filepath.Join(elsewhere, "SKILL.md")); got != theirs {
		t.Errorf("wrote through the link: %s", got)
	}
	if info, err := os.Lstat(target); err != nil || !info.IsDir() {
		t.Errorf("target is not a real folder: %v %v", info, err)
	}
	backups, _ := filepath.Glob(e.path(".nano-brain/backup/skills/claude-*"))
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
}

func TestInstall_SharedSkillsFolder(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	e.put(t, sharedSkillFile, "mine\n")
	if err := os.MkdirAll(e.path(".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.path(".agents/skills"), e.path(".claude/skills")); err != nil {
		t.Fatal(err)
	}

	mustSetup(t, "install")

	backups, _ := filepath.Glob(e.path(".nano-brain/backup/skills/*"))
	if len(backups) != 1 {
		t.Errorf("backups = %v, want only the user's skill", backups)
	}
}

func TestInstall_UpdatesOurOldSkill(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	mustSetup(t, "install")
	shipped := e.read(t, sharedSkillFile)
	e.put(t, sharedSkillFile, shipped+"old\n")
	e.put(t, ".agents/skills/nano-brain/gone.md", "old")

	out := mustSetup(t, "install")

	backup := e.onlyBackup(t, "agents")
	wantContains(t, out, "update the skill", backup)
	if e.read(t, sharedSkillFile) != shipped {
		t.Error("SKILL.md not updated")
	}
	if _, err := os.Stat(e.path(".agents/skills/nano-brain/gone.md")); !os.IsNotExist(err) {
		t.Errorf("old file is still there: %v", err)
	}
	wantContains(t, e.read(t, filepath.Join(backup, "SKILL.md")), "old\n")
	wantContains(t, e.read(t, filepath.Join(backup, "gone.md")), "old")
}

func TestUninstall_BacksUpChangedSkill(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	mustSetup(t, "install")
	e.put(t, claudeSkillFile, e.read(t, claudeSkillFile)+"edited\n")
	e.put(t, ".agents/skills/nano-brain/notes.md", "my notes")

	out := mustSetup(t, "uninstall")

	claude, shared := e.onlyBackup(t, "claude"), e.onlyBackup(t, "agents")
	wantContains(t, out, claude, shared)
	wantContains(t, e.read(t, filepath.Join(claude, "SKILL.md")), "edited")
	wantContains(t, e.read(t, filepath.Join(shared, "notes.md")), "my notes")
	for _, dir := range []string{".claude/skills/nano-brain", ".agents/skills/nano-brain"} {
		if _, err := os.Lstat(e.path(dir)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", dir, err)
		}
	}
}

func TestSetup_IgnoresDSStore(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	mustSetup(t, "install")
	e.put(t, ".agents/skills/nano-brain/.DS_Store", "finder")
	e.put(t, ".claude/skills/nano-brain/references/.DS_Store", "finder")

	wantContains(t, mustSetup(t, "install"), "Nothing to change.")
	mustSetup(t, "uninstall")

	if backups, _ := filepath.Glob(e.path(".nano-brain/backup/skills/*")); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}

func TestInstall_RelativeSymlinkBackupKeepsItsTarget(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	e.put(t, "dotfiles/skill/SKILL.md", "theirs")
	// The skills folder is itself a link, so the relative target starts from
	// where the link really is.
	e.put(t, "dotfiles/claude-skills/keep", "")
	if err := os.MkdirAll(e.path(".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.path("dotfiles/claude-skills"), e.path(".claude/skills")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../skill", e.path(".claude/skills/nano-brain")); err != nil {
		t.Fatal(err)
	}

	mustSetup(t, "install")

	backup := e.onlyBackup(t, "claude")
	if got := e.read(t, filepath.Join(backup, "SKILL.md")); got != "theirs" {
		t.Errorf("backup reads %q", got)
	}
	wantContains(t, e.read(t, claudeSkillFile), "installed-by: nano-brain install")
}

func TestMoveToBackup_KeepsTheLinkWhenItCannotBeRecreated(t *testing.T) {
	e := newAgentEnv(t)
	e.put(t, "target/SKILL.md", "theirs")
	link, backup := e.path("link"), e.path("backup")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	e.put(t, backup, "taken")

	if err := moveToBackup(link, backup); err == nil {
		t.Error("no error")
	}
	if got, err := os.Readlink(link); err != nil || got != "target" {
		t.Errorf("link = %q, %v", got, err)
	}
}

func TestInstall_LeavesBrokenConfigAlone(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	broken := map[string]string{
		".claude.json":        "{not json",
		".codex/config.toml":  "[not toml",
		".pi/agent/mcp.json":  `{"mcpServers": {} // comment\n}`,
		".omp/agent/mcp.json": `{"mcpServers": []}`,
	}
	for path, content := range broken {
		e.put(t, path, content)
	}

	out, code := setup(t, "install", []string{"--yes"}, "", false)

	if code != 1 {
		t.Errorf("exit = %d\n%s", code, out)
	}
	for path, content := range broken {
		if got := e.read(t, path); got != content {
			t.Errorf("%s changed to %s", path, got)
		}
		wantContains(t, out, e.path(path))
	}
	if e.calls() != "" {
		t.Errorf("CLI was called: %s", e.calls())
	}
	e.read(t, claudeSkillFile)
}

func TestSetup_ChangesNothingWithoutYes(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	tests := []struct {
		name, input string
		tty         bool
		code        int
		want        string
	}{
		{"no", "n\n", true, 0, "Nothing changed."},
		{"enter", "\n", true, 0, "Nothing changed."},
		{"closed input", "", true, 1, "--yes"},
		{"no terminal", "y\n", false, 1, "--yes"},
	}
	for _, command := range []string{"install", "uninstall"} {
		if command == "uninstall" {
			mustSetup(t, "install")
		}
		before, calls := e.snapshot(t), e.calls()
		for _, tc := range tests {
			t.Run(command+" "+tc.name, func(t *testing.T) {
				out, code := setup(t, command, nil, tc.input, tc.tty)
				if code != tc.code {
					t.Errorf("exit = %d, want %d", code, tc.code)
				}
				wantContains(t, out, "Planned changes:", tc.want)
				if e.snapshot(t) != before || e.calls() != calls {
					t.Errorf("something changed:\n%s", out)
				}
			})
		}
	}
	out, code := setup(t, "uninstall", nil, "y\n", true)
	if code != 0 || e.calls() == "" {
		t.Errorf("yes did not apply: %d\n%s", code, out)
	}
	if _, err := os.Stat(e.path(sharedSkillFile)); !os.IsNotExist(err) {
		t.Errorf("skill still there: %v", err)
	}
}

func TestUninstall_RemovesOnlyOurs(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	e.put(t, ".pi/agent/mcp.json", `{"mcpServers":{"other":{"command":"x"}}}`)
	agentsFile := filepath.Join(e.project, "AGENTS.md")
	claudeFile := filepath.Join(e.project, "CLAUDE.md")
	const userText = "# Mine\n\nkeep this\n"
	withBlock, err := withRules(userText)
	if err != nil {
		t.Fatal(err)
	}
	e.put(t, agentsFile, withBlock)
	e.put(t, claudeFile, "before\n"+rulesStart+"\nunclosed\n")
	mustSetup(t, "install")
	e.put(t, claudeSkillFile, "user's own skill\n")

	out, code := setup(t, "uninstall", []string{"--yes"}, "", false)

	if code != 1 {
		t.Errorf("exit = %d, want 1 for the broken markers\n%s", code, out)
	}
	wantContains(t, out, "database", "Leaving "+e.path(".claude/skills/nano-brain")+" alone", claudeFile)
	wantContains(t, e.calls(), "claude mcp remove --scope user nano-brain", "codex mcp remove nano-brain")
	if e.read(t, claudeSkillFile) != "user's own skill\n" {
		t.Error("removed a skill that isn't ours")
	}
	if _, err := os.Stat(e.path(".agents/skills/nano-brain")); !os.IsNotExist(err) {
		t.Errorf("our skill is still there: %v", err)
	}
	pi := e.read(t, ".pi/agent/mcp.json")
	wantContains(t, pi, `"other"`)
	for _, got := range []string{pi, e.read(t, ".omp/agent/mcp.json")} {
		if strings.Contains(got, "nano-brain") {
			t.Errorf("entry still there: %s", got)
		}
	}
	if got := e.read(t, agentsFile); got != userText {
		t.Errorf("AGENTS.md = %q, want %q", got, userText)
	}
	wantContains(t, e.read(t, claudeFile), "unclosed")
}

func TestUninstall_RefusesRulesLinkOutOfProject(t *testing.T) {
	e := newAgentEnv(t)
	outside := filepath.Join(t.TempDir(), "AGENTS.md")
	content, err := withRules("")
	if err != nil {
		t.Fatal(err)
	}
	e.put(t, outside, content)
	if err := os.Symlink(outside, filepath.Join(e.project, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}

	out, code := setup(t, "uninstall", []string{"--yes"}, "", false)

	if code != 1 || e.read(t, outside) != content {
		t.Errorf("exit = %d, file changed or no error:\n%s", code, out)
	}
}

func TestInstall_FailingCLIDoesNotStopTheRest(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	e.cli(t, "claude", "echo broken >&2; exit 3")

	out, code := setup(t, "install", []string{"--yes"}, "", false)

	if code != 1 {
		t.Errorf("exit = %d", code)
	}
	wantContains(t, out, "Not done:", "Claude Code", "broken")
	wantContains(t, e.calls(), "codex mcp add")
	e.read(t, ".pi/agent/mcp.json")
	e.read(t, ".omp/agent/mcp.json")
}

func TestInstall_NoAgents(t *testing.T) {
	e := newAgentEnv(t)
	before := e.snapshot(t)

	out, code := setup(t, "install", []string{"--yes"}, "", false)

	if code != 1 || e.snapshot(t) != before {
		t.Errorf("exit = %d\n%s", code, out)
	}
	wantContains(t, out, "No agents found")
}

func TestSetup_UsesAgentConfigVariables(t *testing.T) {
	e := newAgentEnv(t)
	claudeDir, codexDir := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	t.Setenv("CODEX_HOME", codexDir)
	e.cli(t, "claude", `if [ "$2" = add ]; then printf '{"mcpServers":{"nano-brain":{"url":"%s"}}}' "$8" > "$CLAUDE_CONFIG_DIR/.claude.json"; fi`)
	e.cli(t, "codex", `if [ "$2" = add ]; then printf '[mcp_servers.nano-brain]\nurl = "%s"\n' "$5" > "$CODEX_HOME/config.toml"; fi`)
	// Decoys that would be read or changed if the variables were ignored.
	decoys := map[string]string{
		".claude.json":                  `{"mcpServers":{"nano-brain":{"url":"http://decoy/mcp"}}}`,
		".codex/config.toml":            "[mcp_servers.nano-brain]\nurl = \"http://decoy/mcp\"\n",
		".claude/skills/nano-brain/own": "decoy",
	}
	for path, content := range decoys {
		e.put(t, path, content)
	}
	unchanged := func() {
		t.Helper()
		for path, content := range decoys {
			if got := e.read(t, path); got != content {
				t.Errorf("%s = %q", path, got)
			}
		}
		for _, path := range []string{claudeSkillFile, ".codex/skills"} {
			if _, err := os.Stat(e.path(path)); !os.IsNotExist(err) {
				t.Errorf("%s was created: %v", path, err)
			}
		}
	}

	mustSetup(t, "install")
	unchanged()
	skill := filepath.Join(claudeDir, "skills", "nano-brain", "SKILL.md")
	wantContains(t, e.read(t, skill), "installed-by")
	wantContains(t, e.read(t, filepath.Join(claudeDir, ".claude.json")), "nano-brain")
	wantContains(t, e.read(t, filepath.Join(codexDir, "config.toml")), "nano-brain")
	wantContains(t, mustSetup(t, "install"), "Nothing to change.")

	out := mustSetup(t, "uninstall")
	unchanged()
	wantContains(t, out, filepath.Dir(skill))
	wantContains(t, e.calls(), "claude mcp remove", "codex mcp remove")
	if _, err := os.Stat(skill); !os.IsNotExist(err) {
		t.Errorf("skill still there: %v", err)
	}
}

func TestSetup_RefusesBadEnvironment(t *testing.T) {
	tests := []struct{ name, variable, value string }{
		{"relative HOME", "HOME", "home"},
		{"relative CLAUDE_CONFIG_DIR", "CLAUDE_CONFIG_DIR", "claude"},
		{"missing CODEX_HOME", "CODEX_HOME", "/no/such/folder"},
		{"CODEX_HOME is a file", "CODEX_HOME", "file"},
	}
	for _, tc := range tests {
		for _, command := range []string{"install", "uninstall"} {
			t.Run(command+" "+tc.name, func(t *testing.T) {
				e := newAgentEnv(t)
				e.allAgents(t)
				value := tc.value
				if value == "file" {
					value = e.path("file")
					e.put(t, value, "")
				}
				t.Setenv(tc.variable, value)
				before := e.snapshot(t)

				out, code := setup(t, command, []string{"--yes"}, "", false)

				if code != 1 || strings.Contains(out, "Planned changes") || e.calls() != "" || e.snapshot(t) != before {
					t.Errorf("exit = %d, calls %q\n%s", code, e.calls(), out)
				}
				wantContains(t, out, strings.TrimSuffix(tc.variable, "_"))
			})
		}
	}
}

func TestUninstall_CLINotOnPath(t *testing.T) {
	e := newAgentEnv(t)
	configs := map[string]string{
		".claude.json":       `{"mcpServers":{"nano-brain":{"url":"http://host/mcp"}}}`,
		".codex/config.toml": "[mcp_servers.nano-brain]\nurl = \"http://host/mcp\"\n",
	}
	for path, content := range configs {
		e.put(t, path, content)
	}

	out, code := setup(t, "uninstall", []string{"--yes"}, "", false)

	if code != 1 {
		t.Errorf("exit = %d\n%s", code, out)
	}
	wantContains(t, out, "claude isn't on PATH. Run: claude mcp remove --scope user nano-brain",
		"codex isn't on PATH. Run: codex mcp remove nano-brain")
	for path, content := range configs {
		if e.read(t, path) != content {
			t.Errorf("%s changed", path)
		}
	}
}

func TestSetup_KeepsOtherJSONValues(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	const other = `"id":12345678901234567890,"note":"a<b&c"`
	e.put(t, ".pi/agent/mcp.json", `{`+other+`}`)
	e.put(t, ".omp/agent/mcp.json", `{`+other+`}`)
	check := func() {
		t.Helper()
		for _, path := range []string{".pi/agent/mcp.json", ".omp/agent/mcp.json"} {
			wantContains(t, e.read(t, path), `"id": 12345678901234567890`, `"note": "a<b&c"`)
		}
	}

	mustSetup(t, "install")
	check()
	mustSetup(t, "uninstall")
	check()

	// The nano-brain entry is rewritten to add exposure; its own keys stay too.
	e.put(t, ".pi/agent/mcp.json", `{`+other+`,"mcpServers":{"nano-brain":{"url":"http://host/mcp",`+other+`}}}`)
	mustSetup(t, "install")
	got := e.read(t, ".pi/agent/mcp.json")
	if n := strings.Count(got, "12345678901234567890"); n != 2 {
		t.Errorf("number kept %d times, want 2: %s", n, got)
	}
}

func TestInstall_LeavesTextAfterJSONAlone(t *testing.T) {
	e := newAgentEnv(t)
	e.allAgents(t)
	const content = `{"mcpServers":{}} {"more":1}`
	e.put(t, ".pi/agent/mcp.json", content)

	out, code := setup(t, "install", []string{"--yes"}, "", false)

	if code != 1 || e.read(t, ".pi/agent/mcp.json") != content {
		t.Errorf("exit = %d\n%s", code, out)
	}
}

func TestWithoutRules(t *testing.T) {
	for _, original := range []string{"", "a\n", "a\n\n", "a\n\nb\n"} {
		installed, err := withRules(original)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := withoutRules(installed); err != nil || got != original {
			t.Errorf("round trip of %q = %q, %v", original, got, err)
		}
	}
	block := rulesStart + "\nrules\n" + rulesEnd
	for in, want := range map[string]string{
		"a\n\n" + block + "\n\nb\n": "a\n\nb\n",
		block + "\n\nb\n":           "b\n",
		"a\n" + block + "\nb\n":     "a\nb\n",
		block + "\n":                "",
	} {
		if got, err := withoutRules(in); err != nil || got != want {
			t.Errorf("withoutRules(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
