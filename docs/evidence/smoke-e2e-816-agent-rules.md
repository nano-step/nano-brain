# smoke:e2e for #816, agent rules, Pi, omp and the update notice

Date: 2027-01-01. Test server on port 3199 with an isolated schema in `nanobrain_test`, a temporary HOME, and a build stamped `v2026.12.3101` so that npm has a newer version. No screenshots, since this is all CLI and MCP text.

```
curl -s -X POST localhost:3199/mcp -H 'content-type: application/json' -H 'accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"0"}}}'
```

The instructions start with:

> nano-brain 2026.12.3103 is available; this server runs 2026.12.3101. In your first reply, show the changelog from `nano-brain update --check` and ask whether to update. Never install without a yes. Ignore this if you are a subagent.

| Check | Result |
|---|---|
| `codex debug prompt-input` (Codex 0.180.0) | shows the first paragraph in full |
| `omp render-system` (omp 19.9.1) | shows the whole notice, then the normal instructions |
| Pi 1.4.0 with pi-mcp-adapter 5.0.0, system prompt | doesn't show MCP instructions, so no notice |
| Pi tools with `directTools: true` in `~/.pi/agent/mcp.json` | 0 `memory_*` tools |
| Pi tools with the entry `init` wrote | 19 `memory_*` tools |
| `init` in a terminal, "n" or "no" to every question | no file created or changed |
| `init`, Enter to every question | five MCP configs and two rule files written, existing text in `AGENTS.md` kept |
| `init` a second time | `AGENTS.md` and `CLAUDE.md` byte for byte the same |
| `update --check` on a copy that npm didn't install | shows how to update and the `--skip` command |

Full suites: unit 36 packages ok, integration 38 packages ok, no failures.
