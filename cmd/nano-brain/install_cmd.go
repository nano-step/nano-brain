package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/nano-brain/nano-brain/skills"
	"gopkg.in/yaml.v3"
)

// setupPlan is everything install or uninstall found. Nothing changes until
// the steps are applied.
type setupPlan struct {
	notes    []string
	steps    []setupStep
	problems []string
}

type setupStep struct {
	text  string
	apply func() error
}

func (p *setupPlan) note(format string, a ...any) {
	p.notes = append(p.notes, fmt.Sprintf(format, a...))
}

func (p *setupPlan) problem(format string, a ...any) {
	p.problems = append(p.problems, fmt.Sprintf(format, a...))
}

func (p *setupPlan) step(apply func() error, format string, a ...any) {
	p.steps = append(p.steps, setupStep{fmt.Sprintf(format, a...), apply})
}

func runInstallCmd(args []string) {
	os.Exit(runAgentSetup("install", args, os.Stdin, isTTY(), os.Stdout))
}

func runUninstallCmd(args []string) {
	os.Exit(runAgentSetup("uninstall", args, os.Stdin, isTTY(), os.Stdout))
}

// runAgentSetup plans install or uninstall, asks once, applies the plan and
// returns the exit code.
func runAgentSetup(command string, args []string, in io.Reader, tty bool, out io.Writer) int {
	yes := false
	for _, a := range args {
		if a != "--yes" {
			fmt.Fprintf(out, "Unknown argument: %s\nUsage: nano-brain %s [--yes]\n", a, command)
			return 1
		}
		yes = true
	}
	home := userHomeDir()
	if !filepath.IsAbs(home) {
		fmt.Fprintln(out, "Can't find your home directory. Set HOME and try again.")
		return 1
	}

	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" && !filepath.IsAbs(dir) {
		fmt.Fprintf(out, "CLAUDE_CONFIG_DIR is %q, which isn't a full path. Set it to one, or unset it, and try again.\n", dir)
		return 1
	}
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			fmt.Fprintf(out, "CODEX_HOME is %q, which isn't a folder. Create it, or unset CODEX_HOME, and try again.\n", dir)
			return 1
		}
	}

	var p setupPlan
	if command == "install" {
		if !planInstall(&p, home) {
			fmt.Fprintln(out, "No agents found. Looked for claude and codex on PATH, and for ~/.pi/agent and ~/.omp/agent.")
			return 1
		}
	} else {
		planUninstall(&p, home)
		fmt.Fprintln(out, "The database, the nano-brain config and the server are left as they are.")
	}

	for _, n := range p.notes {
		fmt.Fprintln(out, n)
	}
	for _, problem := range p.problems {
		fmt.Fprintf(out, "Problem: %s\n", problem)
	}

	failed := p.problems
	if len(p.steps) == 0 {
		fmt.Fprintln(out, "Nothing to change.")
	} else {
		fmt.Fprintln(out, "\nPlanned changes:")
		for _, s := range p.steps {
			fmt.Fprintf(out, "  - %s\n", s.text)
		}
		if !yes {
			answered := false
			if tty {
				fmt.Fprint(out, "\nApply these changes? [y/N]: ")
				scanner := bufio.NewScanner(in)
				if answered = scanner.Scan(); answered && !isAffirmative(strings.TrimSpace(scanner.Text())) {
					fmt.Fprintln(out, "Nothing changed.")
					return 0
				}
			}
			if !answered {
				fmt.Fprintf(out, "\nNothing changed. To apply, run: nano-brain %s --yes\n", command)
				return 1
			}
		}
		for _, s := range p.steps {
			if err := s.apply(); err != nil {
				failed = append(failed, fmt.Sprintf("%s: %v", s.text, err))
				continue
			}
			fmt.Fprintf(out, "Done: %s\n", s.text)
		}
	}

	if len(failed) > 0 {
		fmt.Fprintln(out, "\nNot done:")
		for _, f := range failed {
			fmt.Fprintf(out, "  - %s\n", f)
		}
	}
	if command == "install" {
		fmt.Fprintln(out, "\nRestart your agents. Then call the skill with /nano-brain in Claude Code, $nano-brain in Codex, or /skill:nano-brain in Pi and omp.")
	}
	if len(failed) > 0 {
		return 1
	}
	return 0
}

func claudePaths(home string) (skill, config string) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "skills", "nano-brain"), filepath.Join(dir, ".claude.json")
	}
	return filepath.Join(home, ".claude", "skills", "nano-brain"), filepath.Join(home, ".claude.json")
}

// sharedSkillPath is the one copy that Codex, Pi and omp all read.
func sharedSkillPath(home string) string {
	return filepath.Join(home, ".agents", "skills", "nano-brain")
}

var piAgents = []struct{ label, dir string }{{"Pi", ".pi"}, {"omp", ".omp"}}

// planInstall reports false when no agent is installed.
func planInstall(p *setupPlan, home string) bool {
	_, claudeErr := exec.LookPath("claude")
	_, codexErr := exec.LookPath("codex")
	var found []int
	for i, agent := range piAgents {
		if info, err := os.Stat(filepath.Join(home, agent.dir, "agent")); err == nil && info.IsDir() {
			found = append(found, i)
		}
	}
	if claudeErr != nil && codexErr != nil && len(found) == 0 {
		return false
	}

	url := resolveMCPURL("/.dockerenv")
	backup := skillBackups(home)

	claudeSkill, claudeConfig := claudePaths(home)
	if claudeErr == nil {
		planSkill(p, claudeSkill, backup("claude"))
	}
	if codexErr == nil || len(found) > 0 {
		planSkill(p, sharedSkillPath(home), backup("agents"))
	}

	if claudeErr == nil {
		entry, err := jsonMCPEntry(claudeConfig)
		planCLIServer(p, "Claude Code", claudeConfig, entry, err, url,
			"claude", "mcp", "add", "--scope", "user", "--transport", "http", "nano-brain", url)
	}
	if codexErr == nil {
		config := detectCodexConfigPath()
		entry, err := codexMCPEntry(config)
		planCLIServer(p, "Codex", config, entry, err, url, "codex", "mcp", "add", "nano-brain", "--url", url)
	}
	for _, i := range found {
		agent := piAgents[i]
		planPiServer(p, agent.label, filepath.Join(home, agent.dir, "agent", "mcp.json"), url)
	}
	return true
}

// skillBackups names this run's backup folders, outside every skills folder so
// that no agent loads them.
func skillBackups(home string) func(agent string) string {
	stamp := time.Now().Format("20060102-150405.000000000")
	return func(agent string) string {
		return filepath.Join(home, ".nano-brain", "backup", "skills", agent+"-"+stamp)
	}
}

// planCLIServer adds the server through the agent's own CLI, which owns its
// config file. An entry that is already there stays as it is.
func planCLIServer(p *setupPlan, label, config string, entry map[string]any, err error, url, name string, args ...string) {
	switch {
	case err != nil:
		p.problem("%s: skipped the MCP server, can't read %s: %v", label, config, err)
	case entry != nil:
		p.note("%s: already has a nano-brain MCP server (%s). Keeping it.", label, shownURL(entry))
	default:
		p.step(func() error {
			err := runAgentCLI(name, args...)
			if err != nil && stringHasSecret(url) {
				return errors.New(strings.ReplaceAll(err.Error(), url, "<url>"))
			}
			return err
		}, "%s: add the nano-brain MCP server (%s) with `%s mcp add`", label, shownURL(map[string]any{"url": url}), name)
	}
}

// planPiServer edits mcp.json itself: Pi and omp have no command for it.
func planPiServer(p *setupPlan, label, config, url string) {
	// Without direct exposure Pi's model has to search for the tools first.
	direct := label == "Pi"
	entry, err := jsonMCPEntry(config)
	switch {
	case err != nil:
		p.problem("%s: skipped the MCP server, can't read %s: %v", label, config, err)
		return
	case entry == nil:
		entry = map[string]any{"type": "http", "url": url}
		if direct {
			entry["exposure"] = "direct"
		}
		p.step(func() error {
			_, _, err := mergeJSONMCPEntry(config, "mcpServers", entry)
			return err
		}, "%s: add the nano-brain MCP server (%s) to %s", label, shownURL(entry), config)
		return
	}
	p.note("%s: already has a nano-brain MCP server (%s). Keeping it.", label, shownURL(entry))
	if direct && entry["exposure"] == nil {
		entry["exposure"] = "direct"
		p.step(func() error {
			_, _, err := mergeJSONMCPEntry(config, "mcpServers", entry)
			return err
		}, "%s: add \"exposure\": \"direct\" to the entry in %s", label, config)
	}
}

// jsonMCPEntry returns the nano-brain entry under mcpServers, or nil when there
// is none. It fails on anything that a rewrite could damage.
func jsonMCPEntry(config string) (map[string]any, error) {
	data, err := os.ReadFile(config)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(data) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := decodeJSONObject(data)
	if err != nil {
		return nil, err
	}
	return nestedEntry(raw, "mcpServers")
}

func codexMCPEntry(config string) (map[string]any, error) {
	var raw map[string]any
	if _, err := toml.DecodeFile(config, &raw); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return nestedEntry(raw, "mcp_servers")
}

func nestedEntry(raw map[string]any, section string) (map[string]any, error) {
	servers, ok := raw[section].(map[string]any)
	if !ok {
		if raw[section] != nil {
			return nil, fmt.Errorf("%q is not a table of servers", section)
		}
		return nil, nil
	}
	entry, ok := servers["nano-brain"].(map[string]any)
	if !ok && servers["nano-brain"] != nil {
		return nil, errors.New("the nano-brain entry is not a table")
	}
	return entry, nil
}

// shownURL is the entry's URL as it is safe to print.
func shownURL(entry map[string]any) string {
	url, _ := entry["url"].(string)
	switch {
	case url == "":
		return "no url"
	case stringHasSecret(url):
		return "url not shown, it may hold a credential"
	}
	return url
}

func runAgentCLI(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s failed: %w: %s", name, err, bytes.TrimSpace(out))
	}
	return nil
}

type skillState int

const (
	skillMissing skillState = iota
	skillCurrent
	skillStale
	skillForeign // anything install didn't write, including a symlink
)

func inspectSkill(target string) (skillState, error) {
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return skillMissing, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return skillForeign, nil
	}
	manifest := filepath.Join(target, "SKILL.md")
	if info, err := os.Lstat(manifest); err != nil || !info.Mode().IsRegular() {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
		return skillForeign, nil
	}
	data, err := os.ReadFile(manifest)
	if err != nil {
		return 0, err
	}
	if !hasInstallMarker(data) {
		return skillForeign, nil
	}

	shipped := shippedSkill()
	want := 0
	err = fs.WalkDir(shipped, ".", func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			want++
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	same := 0
	err = filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// Finder adds these on its own.
		if d.Name() == ".DS_Store" && d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(target, path)
		if err != nil {
			return err
		}
		expected, err := fs.ReadFile(shipped, filepath.ToSlash(rel))
		if err != nil || !d.Type().IsRegular() {
			same = -1
			return fs.SkipAll
		}
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, expected) {
			same = -1
			return fs.SkipAll
		}
		same++
		return nil
	})
	if err != nil {
		return 0, err
	}
	if same == want {
		return skillCurrent, nil
	}
	return skillStale, nil
}

func hasInstallMarker(manifest []byte) bool {
	parts := strings.SplitN(string(manifest), "---", 3)
	if len(parts) != 3 || parts[0] != "" {
		return false
	}
	var front struct {
		Metadata map[string]any `yaml:"metadata"`
	}
	return yaml.Unmarshal([]byte(parts[1]), &front) == nil && front.Metadata["installed-by"] == "nano-brain install"
}

func shippedSkill() fs.FS {
	sub, err := fs.Sub(skills.FS, "nano-brain")
	if err != nil {
		panic(err) // the path is a constant
	}
	return sub
}

func planSkill(p *setupPlan, target, backup string) {
	state, err := inspectSkill(target)
	apply := func() error { return installSkill(target, backup) }
	switch {
	case err != nil:
		p.problem("skipped the skill in %s: %v", target, err)
	case state == skillCurrent:
		p.note("Skill in %s is up to date.", target)
	case state == skillMissing:
		p.step(apply, "write the skill to %s", target)
	case state == skillStale:
		p.step(apply, "update the skill in %s: move the copy that differs to %s, then write ours", target, backup)
	default:
		p.step(apply, "%s wasn't installed by nano-brain: move it to %s, then write the skill", target, backup)
	}
}

// installSkill looks again before it writes: two targets can be the same
// folder when a skills directory is a symlink.
func installSkill(target, backup string) error {
	state, err := inspectSkill(target)
	if err != nil {
		return err
	}
	switch state {
	case skillCurrent:
		return nil
	case skillStale, skillForeign:
		if err := moveToBackup(target, backup); err != nil {
			return err
		}
	}
	return os.CopyFS(target, shippedSkill())
}

// removeSkill deletes our skill only when it is exactly what we ship. Anything
// changed or added in it is kept in the backup.
func removeSkill(target, backup string) error {
	state, err := inspectSkill(target)
	if err != nil {
		return err
	}
	switch state {
	case skillCurrent:
		return os.RemoveAll(target)
	case skillStale:
		return moveToBackup(target, backup)
	}
	return nil
}

func moveToBackup(target, backup string) error {
	if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
		return err
	}
	link, err := os.Readlink(target)
	if err != nil || filepath.IsAbs(link) {
		return os.Rename(target, backup)
	}
	// A relative link would point somewhere else from the backup folder.
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return err
	}
	// Not filepath.Join: cleaning ".." by name goes wrong behind a linked folder.
	if err := os.Symlink(parent+string(filepath.Separator)+link, backup); err != nil {
		return err
	}
	return os.Remove(target)
}

func planUninstall(p *setupPlan, home string) {
	claudeSkill, claudeConfig := claudePaths(home)
	backup := skillBackups(home)
	planSkillRemoval(p, claudeSkill, backup("claude"))
	planSkillRemoval(p, sharedSkillPath(home), backup("agents"))

	entry, err := jsonMCPEntry(claudeConfig)
	planCLIRemoval(p, "Claude Code", claudeConfig, entry, err, "claude", "mcp", "remove", "--scope", "user", "nano-brain")
	codexConfig := detectCodexConfigPath()
	entry, err = codexMCPEntry(codexConfig)
	planCLIRemoval(p, "Codex", codexConfig, entry, err, "codex", "mcp", "remove", "nano-brain")
	for _, agent := range piAgents {
		config := filepath.Join(home, agent.dir, "agent", "mcp.json")
		entry, err := jsonMCPEntry(config)
		switch {
		case err != nil:
			p.problem("%s: skipped the MCP server, can't read %s: %v", agent.label, config, err)
		case entry != nil:
			p.step(func() error { return removeJSONMCPEntry(config) }, "%s: remove the nano-brain MCP server from %s", agent.label, config)
		}
	}

	planRulesRemoval(p)
}

func planSkillRemoval(p *setupPlan, target, backup string) {
	state, err := inspectSkill(target)
	apply := func() error { return removeSkill(target, backup) }
	switch {
	case err != nil:
		p.problem("skipped the skill in %s: %v", target, err)
	case state == skillForeign:
		p.note("Leaving %s alone: nano-brain didn't install it.", target)
	case state == skillStale:
		p.step(apply, "%s differs from what nano-brain ships: move it to %s", target, backup)
	case state == skillCurrent:
		p.step(apply, "remove the skill in %s", target)
	}
}

func planCLIRemoval(p *setupPlan, label, config string, entry map[string]any, err error, name string, args ...string) {
	if err != nil {
		p.problem("%s: skipped the MCP server, can't read %s: %v", label, config, err)
		return
	}
	if entry == nil {
		return
	}
	command := name + " " + strings.Join(args, " ")
	if _, err := exec.LookPath(name); err != nil {
		p.problem("%s: %s has a nano-brain MCP server, but %s isn't on PATH. Run: %s", label, config, name, command)
		return
	}
	p.step(func() error { return runAgentCLI(name, args...) }, "%s: remove the nano-brain MCP server with `%s`", label, command)
}

func removeJSONMCPEntry(config string) error {
	data, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	out, err := editJSON(data, func(raw map[string]any) {
		if servers, ok := raw["mcpServers"].(map[string]any); ok {
			delete(servers, "nano-brain")
		}
	})
	if err != nil {
		return err
	}
	return writeMCPConfigFile(config, out, nil)
}

// planRulesRemoval takes the rules block out of the agent files in the current
// directory, with the same limits as writing it.
func planRulesRemoval(p *setupPlan) {
	dir, err := os.Getwd()
	if err != nil {
		p.problem("skipped the rules block: %v", err)
		return
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		path := filepath.Join(dir, name)
		content, updated, err := readWithoutRules(dir, name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			p.problem("skipped %s: %v", path, err)
		case content != updated:
			p.step(func() error { return removeRules(dir, name) }, "remove the nano-brain rules from %s", path)
		}
	}
}

func readWithoutRules(dir, name string) (content, updated string, err error) {
	// A root refuses links that leave the project.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", "", err
	}
	defer root.Close()
	data, err := root.ReadFile(name)
	if err != nil {
		return "", "", err
	}
	updated, err = withoutRules(string(data))
	return string(data), updated, err
}

func removeRules(dir, name string) error {
	content, updated, err := readWithoutRules(dir, name)
	if err != nil || content == updated {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.WriteFile(name, []byte(updated), 0o644)
}
