## Why

Issue #803. Someone asked for nano-brain in the ChatGPT desktop app. It already works: the app, Codex CLI and the IDE extension share MCP config in `~/.codex/config.toml`, which `nano-brain init` writes, and on a test machine the app shows `nano-brain status=ready` and makes real `memory_*` calls. Two things are missing. The server sends no MCP `instructions`, so with the global (workspace-less) URL the model gets no guidance on picking a workspace. And neither the wizard nor the docs say the Codex entry also serves the ChatGPT desktop app, or that ChatGPT on the web can't use a local server.

## What Changes

- The MCP server returns `instructions` on initialize: how to choose a workspace, what to do when the project isn't indexed, and which tool to use first, all within the first 512 characters, followed by a short tool guide.
- The `nano-brain init` Codex prompt and its messages name both clients: "Codex CLI / ChatGPT desktop app".
- `docs/SETUP_AGENT.md` gets a ChatGPT desktop app section: the shared config file, manual setup in the app (Settings, MCP servers, Add server, Streamable HTTP, `http://localhost:3100/mcp`), the workspace note for the global URL, and why ChatGPT on the web is not supported.

## Capabilities

### New Capabilities
- `mcp-client-setup`: how the init wizard and docs present MCP client setup for the Codex host clients.

### Modified Capabilities
- `mcp-server`: adds server instructions on initialize.

## Impact

- Code: `internal/mcp/server.go` (one option), `cmd/nano-brain/mcp_client_config.go` (user-facing strings only). Docs: `docs/SETUP_AGENT.md`.
- Every MCP client receives the instructions, not only ChatGPT. Clients that ignore the field are unaffected.
- No config, schema or API change. The Codex config file written by init is unchanged.

## Non-goals

- Harvesting desktop-app threads (Codex rollouts in `~/.codex/sessions`): #739 / PR #746.
- Supporting ChatGPT on the web (needs a public HTTPS URL and OAuth).
- A separate wizard prompt or config writer for the desktop app: it reads the same file.
