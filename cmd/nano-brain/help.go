package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

type helpTopic struct {
	print      func()
	group      bool   // first positional argument names a subcommand
	valueFlags string // flags whose next argument is a value, never a help request
}

func isHelpFlag(a string) bool { return a == "-h" || a == "--help" }

// resolveHelp reports whether args (global flags already parsed) ask for help,
// and for which topic. An unknown topic is returned as is so the caller can fail.
func resolveHelp(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	if args[0] == "help" {
		return strings.Join(slices.DeleteFunc(slices.Clone(args[1:]), isHelpFlag), " "), true
	}
	topic := args[0]
	spec, known := helpTopics[topic]
	if !known {
		return "", false
	}
	wanted := false
	for i := 1; i < len(args); i++ {
		a := args[i]
		if isHelpFlag(a) {
			wanted = true
		} else if slices.Contains(strings.Fields(spec.valueFlags), a) {
			i++
		} else if a == "--" {
			break
		} else if spec.group && !strings.HasPrefix(a, "-") {
			topic += " " + a
			spec = helpTopics[topic]
		}
	}
	return topic, wanted
}

func helpText(s string) func() {
	return func() { fmt.Println(s) }
}

var helpTopics map[string]helpTopic

// Assigned in init() because printUsage and friends would otherwise form an
// initialization cycle with resolveHelp.
func init() {
	root := helpTopic{print: func() { printUsage(os.Stdout) }}
	stub := func(endpoint string) helpTopic {
		return helpTopic{
			print:      func() { printStubUsage(os.Stdout, endpoint) },
			valueFlags: "--workspace --scope --tags --created-after --created-before --updated-after --updated-before",
		}
	}
	workspacesList := helpTopic{print: helpText(`Usage: nano-brain workspaces list [--json]

List registered workspaces. Alias: ls.`)}
	workspacesRemove := helpTopic{
		print:      func() { printWorkspaceRemoveUsage(os.Stdout) },
		valueFlags: "--workspace --workspace-path",
	}
	docker := func(sub, what string) helpTopic {
		return helpTopic{print: helpText("Usage: nano-brain docker " + sub + " [--json]\n\n" + what)}
	}

	helpTopics = map[string]helpTopic{
		"":     root,
		"help": root,
		"serve": {print: helpText(`Usage: nano-brain serve [-d] [--unsafe-no-auth] [--serve-only]

Start the server.

Flags:
  -d, --detach       Run in the background
  --unsafe-no-auth   Allow binding to non-loopback without auth
  --serve-only       Disable embed queue, watcher and harvester`)},
		"stop":    {print: helpText("Usage: nano-brain stop\n\nStop the background server.")},
		"restart": {print: helpText("Usage: nano-brain restart\n\nStop the background server and start it again in the background.")},
		"init": {valueFlags: "--root --workspace --", print: helpText(`Usage: nano-brain init [--root <path> [--workspace <name>] [--force] [--json]]
       nano-brain init --yes
       nano-brain init -- <agent>

Without flags, runs the interactive setup wizard.

Flags:
  --yes                Write config non-interactively
  --root <path>        Register a workspace (needs a running server)
  --workspace <name>   Workspace name to register with --root
  --force              Reset the workspace before registering it
  --json               Output raw JSON response
  -- <agent>           Install the agent bootstrap in the current directory (opencode)`)},
		"install": {print: helpText(`Usage: nano-brain install [--yes]

Add the nano-brain skill and MCP server for the agents on this machine (Claude
Code, Codex, Pi, omp). Shows the changes and asks first.

Flags:
  --yes   Apply without asking`)},
		"uninstall": {print: helpText(`Usage: nano-brain uninstall [--yes]

Remove the nano-brain skill and MCP server from your agents, and the rules block
from AGENTS.md and CLAUDE.md in the current directory. Shows the changes and asks
first. A skill you changed is moved to ~/.nano-brain/backup/skills instead of
deleted. The database, the nano-brain config and the server are left as they are.

Flags:
  --yes   Apply without asking`)},
		"doctor": {print: helpText(`Usage: nano-brain doctor [--json] [--online]

Check prerequisites (PostgreSQL, pgvector, embedding provider).

Flags:
  --online   Also check the running server and MCP endpoint
  --json     Output JSON`)},
		"status":  {print: helpText("Usage: nano-brain status [--json]\n\nShow server status.")},
		"version": {print: helpText("Usage: nano-brain version [--json] [--which]\n\nShow the version; --which also shows the binary path and source.")},
		"update":  {valueFlags: "--yes --skip", print: helpText(updateUsage)},
		"query":   stub("query"),
		"search":  stub("search"),
		"vsearch": stub("vsearch"),
		"write": {valueFlags: "--tags --collection --workspace", print: helpText(`Usage: nano-brain write "<content>" --workspace <hash> [--tags tag1,tag2] [--collection name] [--json]

Write a document. Put content that looks like a flag after --, as the last argument:
  nano-brain write --workspace <hash> -- -h
  nano-brain write --workspace <hash> -- --help`)},
		"harvest": {print: helpText("Usage: nano-brain harvest [--json]\n\nTrigger session harvesting.")},
		"reindex": {valueFlags: "--root --workspace", print: helpText(`Usage: nano-brain reindex --root <path> [--workspace <hash>] [--force-wipe] [--json]

Queue a collection reindex. --force-wipe deletes indexed data first.`)},
		"logs": {valueFlags: "-n", print: helpText(`Usage: nano-brain logs [-n <count>] [-f|--follow] [--json]

View the log file (default: last 50 lines).`)},
		"mcp-url": {print: helpText("Usage: nano-brain mcp-url\n\nPrint the resolved MCP server URL.")},
		"db:migrate": {valueFlags: "--from-v1 --workspace", print: helpText(`Usage: nano-brain db:migrate [--from-v1 <path> [--workspace <name>]] [--json]

Run database migrations, or import a V1 SQLite database with --from-v1.`)},
		"context": {valueFlags: "--workspace", print: helpText(`Usage: nano-brain context <symbol> --workspace <hash> [--json]

Show a symbol definition and its call sites.`)},
		"code-impact": {valueFlags: "--workspace --depth", print: helpText(`Usage: nano-brain code-impact <symbol> --workspace <hash> [--depth N] [--json]

  --depth N    Max depth for impact traversal (default 2, clamped to [1,3] by server)`)},
		"detect-changes": {valueFlags: "--workspace", print: helpText(`Usage: nano-brain detect-changes --workspace <hash> [--staged|--all] [--json]

List changed symbols since the last commit (default: --staged).`)},
		"reset-embeddings": {valueFlags: "--workspace --workspace-path", print: helpText(`Usage: nano-brain reset-embeddings (--workspace=<hash> | --workspace-path=<path>) [--dry-run]

Clear embeddings to force re-embedding.`)},
		"backfill-summaries":        {print: printBackfillSummariesUsage},
		"cleanup-stale-raw":         {print: printCleanupStaleRawUsage},
		"cleanup-orphan-storage":    {print: printCleanupOrphanStorageUsage},
		"cleanup-orphan-workspaces": {print: printCleanupOrphanWorkspacesUsage},
		"prune-missing":             {print: printPruneMissingUsage, valueFlags: "--workspace"},
		"wake-up":                   {print: printWakeUpUsage, valueFlags: "--workspace --workspace-path --limit"},
		"get":                       {print: printGetUsage, valueFlags: "--workspace --workspace-path"},
		"tags":                      {print: printTagsUsage, valueFlags: "--workspace --workspace-path"},
		"multi-get":                 {print: printMultiGetUsage, valueFlags: "--workspace --workspace-path --paths --ids"},

		"workspaces": {group: true, print: helpText(`Usage: nano-brain workspaces [list|ls|current|remove] [flags]

Run 'nano-brain help workspaces <subcommand>' for flags.`)},
		"workspaces list": workspacesList,
		"workspaces ls":   workspacesList,
		"workspaces current": {print: helpText(`Usage: nano-brain workspaces current [--path=<path>] [--export] [--json] [--check]

Print the workspace hash for a directory (default: current).

Flags:
  --path=<path>   Directory to resolve
  --export        Print as a shell export statement
  --json          Output raw JSON response
  --check         Exit 2 if the workspace is not registered`)},
		"workspaces remove": workspacesRemove,
		"workspaces rm":     workspacesRemove,

		"collection": {group: true, print: helpText(`Usage: nano-brain collection <add|remove|list|rename> [flags]

Run 'nano-brain help collection <subcommand>' for flags.`)},
		"collection add": {valueFlags: "--name --path --workspace --glob", print: helpText(
			"Usage: nano-brain collection add --name <name> --path <path> --workspace <hash> [--glob <pattern>]")},
		"collection remove": {valueFlags: "--name --workspace", print: helpText(
			"Usage: nano-brain collection remove --name <name> --workspace <hash>")},
		"collection list": {valueFlags: "--workspace", print: helpText(
			"Usage: nano-brain collection list --workspace <hash>")},
		"collection rename": {valueFlags: "--old --new --workspace", print: helpText(
			"Usage: nano-brain collection rename --old <old> --new <new> --workspace <hash>")},

		"config":       {group: true, print: helpText("Usage: nano-brain config <show|check> [--json]")},
		"config show":  {print: helpText("Usage: nano-brain config show [--json]\n\nShow the current configuration.")},
		"config check": {print: helpText("Usage: nano-brain config check [--json]\n\nValidate the configuration.")},

		"docker":        {group: true, print: helpText("Usage: nano-brain docker <start|stop|status> [--json]\n\nManage Docker Compose.")},
		"docker start":  docker("start", "Start the Docker Compose stack."),
		"docker stop":   docker("stop", "Stop the Docker Compose stack."),
		"docker status": docker("status", "Show Docker Compose status."),

		"auth": {group: true, print: helpText("Usage: nano-brain auth <hash|token>\n\nManage auth credentials.")},
		"auth hash": {print: helpText(`Usage: nano-brain auth hash [--] <password>

Print the bcrypt hash of a password. Put a password that looks like a flag after --:
  nano-brain auth hash -- -h
  nano-brain auth hash -- --help`)},
		"auth token": {print: helpText("Usage: nano-brain auth token\n\nGenerate a random API token.")},

		"bench": {group: true, print: func() { printBenchHelp(os.Stdout) }},
		"bench generate": {valueFlags: "--scale --workspace --output", print: helpText(`Usage: nano-brain bench generate --scale=N --workspace=HASH [--output=FILE] [--json]

Generate a benchmark dataset from workspace documents.

Flags:
  --scale=N         Number of query-answer pairs to generate (required)
  --workspace=HASH  Workspace hash to sample from (required)
  --output=FILE     Output file path (default: stdout)
  --json            Machine-readable JSON output`)},
		"bench run": {valueFlags: "--dataset --save", print: helpText(`Usage: nano-brain bench run --dataset=FILE [--save=FILE] [--json]

Execute the search benchmark and measure quality and latency.

Flags:
  --dataset=FILE    Path to generated dataset JSON (required)
  --save=FILE       Save results to JSON file
  --json            Machine-readable JSON output`)},
		"bench compare": {print: helpText(`Usage: nano-brain bench compare <new.json> <baseline.json> [--json]

Compare two benchmark result files for regression detection.`)},
		"bench stress": {valueFlags: "--concurrency --docs-per-writer --workspace", print: helpText(`Usage: nano-brain bench stress --concurrency=N --workspace=HASH [--docs-per-writer=M] [--json]

Concurrent write stress test.

Flags:
  --concurrency=N      Number of concurrent writers (required)
  --workspace=HASH     Workspace hash (required)
  --docs-per-writer=M  Documents per writer (default: 10)
  --json               Machine-readable JSON output`)},
		"bench eval": {
			print:      func() { printBenchEvalHelp(os.Stdout) },
			valueFlags: "--url --transport --suite --profiles --workspace --dataset --var --replay-logs --replay-limit --save --markdown --compare",
		},
	}
}
