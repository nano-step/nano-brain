## Context

go-sdk v1.7.0 `mcp.ServerOptions` has an `Instructions string` that the SDK returns in the initialize result. `internal/mcp/server.go` builds the server with only `KeepAlive`. OpenAI's docs say Codex hosts (including the ChatGPT desktop app) read `instructions` as server-wide guidance and the first 512 characters should stand alone. `promptAndWriteCodex` (`cmd/nano-brain/mcp_client_config.go:332`) writes the shared config.

## Decisions

1. **Instructions text is a package constant.** `internal/mcp/server.go` gets `const ServerInstructions` and passes it as `ServerOptions.Instructions`. Exact text (the first paragraph is under 512 characters; the test enforces it):

```
nano-brain is memory and code intelligence for agents. Most tools need a workspace. Unless the connection binds one, call memory_workspaces_resolve with the project root as path and pass covered_by.workspace_hash if present, else workspace_hash, as workspace; with no known path, take a workspace_hash from memory_workspaces_list. If registered is false with no covered_by, it is not indexed: ask the user to run nano-brain init there. Start with memory_query; use memory_search for exact names or errors.

At the start of a session, memory_wake_up returns recent decisions and summaries. Before editing code, memory_impact shows what depends on a symbol; memory_graph, memory_trace and memory_symbols answer callers, call chains and symbol lookups. Use memory_get to read one result in full. At the end of a session, save decisions with memory_write.
```

   Facts it relies on, checked in code: `memory_workspaces_resolve` takes `path` and returns `use`, `registered` and, for an unregistered path inside a registered root, `covered_by.use` (`internal/mcp/tools.go:2463-2537`); the instructions send `workspace_hash` rather than `use`, because workspace names come from directory basenames and are not unique, so a name can resolve to another project with the same name (PR #804 review); it requires a path, so a model with no project root (ChatGPT chat mode) is pointed at `memory_workspaces_list`, which takes no arguments (red-team r1); tools accept `workspace` as a name or hash and it is optional when the URL has `?workspace=`.
   - Rejected: generating the text from the tool list. Harder to keep the 512-character contract.
2. **Wizard wording.** One unexported constant `codexClientLabel = "Codex CLI / ChatGPT desktop app"`, used in the user-facing strings of `promptAndWriteCodex` that name the client (prompt, skipped, already-has-entry, error, unchanged, configured). Strings about the config mechanism, such as the scope question and the trust note, keep saying Codex. Code comments, function names and the config logic stay as they are.
3. **Docs.** In `docs/SETUP_AGENT.md`, line 44's client list says "Codex CLI / ChatGPT desktop app", and a new `### ChatGPT desktop app` section in the per-client appendix, before "Other MCP clients", explains: the shared `~/.codex/config.toml` (so answering yes to the Codex prompt covers the app); manual setup in the app (Settings, MCP servers, Add server, name `nano-brain`, Streamable HTTP, URL `http://localhost:3100/mcp`, Save, Restart; `/mcp` in the composer lists connected servers); the global URL has no workspace binding, so the model resolves one per call; ChatGPT on the web is not supported because OpenAI's cloud would have to reach the server over public HTTPS with OAuth.

## Risks / Trade-offs

- Every client now gets about 850 characters of instructions per session. Small next to tool descriptions.
- The text names tools; renaming a tool means updating it. A unit test checks every `memory_*` name in the text is a registered tool.

## Migration / Rollback

None. Revert to roll back.

## Test Strategy

- `internal/mcp/server_test.go`, `TestServerInstructions`: connect an in-memory client to `NewMCPServer` (go-sdk `NewInMemoryTransports`) and check the initialize result's `Instructions` equals `ServerInstructions`; the first paragraph (text before the first blank line) is at most 512 characters and mentions `memory_workspaces_resolve`, `memory_workspaces_list`, `covered_by` and `nano-brain init`. Use the existing in-memory client helper in `internal/mcp/tools_test.go` (`setupTestClient`, `NewAdapter` with nil deps) and `session.InitializeResult()`.
- `TestServerInstructionsNameRegisteredTools`: every `memory_[a-z_]+` token in `ServerInstructions` is a tool registered by `RegisterTools` (use the in-memory client's `ListTools`, or whatever the existing registration test helper offers).
- `cmd/nano-brain/mcp_client_config_test.go`: a new test captures stdout (existing tests don't) while driving `promptAndWriteCodex` with a scanner answering `n`, and asserts the prompt contains "ChatGPT desktop app".
- Manual: fresh ChatGPT desktop thread with only the global config, ask a question about this repo; the transcript in `~/.codex/sessions` shows `memory_workspaces_resolve` then `memory_query` with a workspace the user didn't supply.
