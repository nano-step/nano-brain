# smoke:e2e for #818, install and uninstall

Date: 2027-01-01. Real Claude Code 2.1.358, Codex 0.180.0, Pi 1.4.0 and omp 19.9.1 with a temporary HOME. Test server on port 3199 with its own schema in `nanobrain_test`. No screenshots, since this is all terminal text.

After `nano-brain install --yes`, the URL it wrote for omp answers:

```
curl -s -X POST http://localhost:3199/mcp -H 'content-type: application/json' -H 'accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"0"}}}'
data: {"jsonrpc":"2.0","id":1,"result":{"capabilities":{"logging":{},"tools":{"listChanged":true}},"instructions":"nano-brain is memory and code intelligence for agents. ...
```

| Check | Result |
|---|---|
| `install` without a terminal | lists the changes, writes nothing, exit 1 |
| `install --yes` for all four agents | 6 changes done, exit 0 |
| `claude mcp list` | nano-brain: Connected |
| `install --yes` again | "Nothing to change", exit 0 |
| Pi entry with its own URL | URL and other keys kept, `exposure: direct` added |
| Comment and other server in Codex `config.toml` | kept |
| A `nano-brain` skill we didn't install | moved to the backup folder |
| Skill from `~/.agents/skills` in the prompt | listed by Codex, Pi and omp |
| `uninstall --yes` | 6 changes done, other MCP servers kept, backup kept |

In this check Codex listed every skill by name only, including its own, so its description wasn't visible there.

Full suites: unit 36 packages ok, integration no failures.
