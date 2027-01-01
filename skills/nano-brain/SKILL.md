---
name: nano-brain
description: Recall past work and check code impact with the nano-brain MCP tools. Use before starting a task, when asked what was done or decided before, before changing a function or type, to save a decision, or to set nano-brain up for a project.
metadata:
  installed-by: nano-brain install
---

# nano-brain

nano-brain is the project's memory and code index. Use it through its MCP tools.

## When to use the tools

- Before you start a task, call `memory_query` with the topic to find past work and decisions. For an exact name or error, call `memory_search`. To catch up at the start of a session, call `memory_wake_up`.
- Most tools need a `workspace`. Unless the connection sets one, call `memory_workspaces_resolve` with the project root as `path` and pass `covered_by.workspace_hash` if present, else `workspace_hash`.
- Before you change a function or type, call `memory_impact` to see what depends on it.
- If this project's rules name another tool for questions about code, use that one for code and nano-brain for past work and decisions.
- When you finish, save decisions and the reasons for them with `memory_write`.
- If the tools aren't available, say so once and carry on without them.

## Set up a project

Do this when the user asks, or when `memory_workspaces_resolve` returns `registered: false` with no `covered_by` and the user agrees.

1. Run `nano-brain status`.
2. If the server is down, ask the user to run `nano-brain init` in a terminal. It asks questions, so don't run it yourself.
3. If the server is up, run `nano-brain init --root "$PWD"` in the project root. Pass the full path: the server reads a relative one from its own directory.

## More detail

Open these only when you need them.

- [CLI and HTTP](references/cli-and-http.md): when the MCP tools aren't available, or for error recovery.
- [HTTP API](references/http-api.md): request and response shapes.
- [Code intelligence](references/code-intelligence.md): call graphs, traces, impact and symbol search.
