// Package mcp implements the Model Context Protocol server.
package mcp

import (
	"context"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// KeepAliveInterval is the period between MCP-level JSON-RPC pings sent to
// connected clients. Prevents proxy/load-balancer idle-connection timeouts.
const KeepAliveInterval = 30 * time.Second

// ServerInstructions is the server-wide guidance every MCP client receives in
// the initialize result (go-sdk ServerOptions.Instructions). Codex hosts,
// including the ChatGPT desktop app, read it as usage instructions; the first
// paragraph stands alone within 512 characters. AddNotice pushes it down while
// an update is pending. Tool names in the text are
// pinned by TestAgentTextNamesRegisteredTools.
const ServerInstructions = "nano-brain is memory and code intelligence for agents. Most tools need a workspace. Unless the connection binds one, call memory_workspaces_resolve with the project root as path and pass covered_by.workspace_hash if present, else workspace_hash, as workspace; with no known path, take a workspace_hash from memory_workspaces_list. If registered is false with no covered_by, it is not indexed: ask the user to run nano-brain init there. Start with memory_query; use memory_search for exact names or errors.\n\nAt the start of a session, memory_wake_up returns recent decisions and summaries. Before editing code, memory_impact shows what depends on a symbol; memory_graph, memory_trace and memory_symbols answer callers, call chains and symbol lookups. Use memory_get to read one result in full. At the end of a session, save decisions with memory_write."

// AgentsSnippet is the rule text for a project's AGENTS.md or CLAUDE.md. It
// carries no workspace hash, because those files are often committed.
const AgentsSnippet = "## nano-brain\n" +
	"\n" +
	"nano-brain is this project's memory and code index. Use it through its MCP tools.\n" +
	"\n" +
	"- Before you start a task, call `memory_query` with the topic to find past work and decisions. For an exact name or error, call `memory_search`.\n" +
	"- Most tools need a `workspace`. Unless the connection sets one, call `memory_workspaces_resolve` with the project root as `path` and pass `covered_by.workspace_hash` if present, else `workspace_hash`.\n" +
	"- Before you change a function or type, call `memory_impact` to see what depends on it.\n" +
	"- If this project's rules name another tool for questions about code, use that one for code and nano-brain for past work and decisions.\n" +
	"- When you finish, save decisions and the reasons for them with `memory_write`.\n" +
	"- If the tools aren't available, say so once and carry on without them."

// AddNotice puts the current notice before the instructions of each client that
// connects, because some clients cut the end off. It leaves them alone while
// notice returns "".
func AddNotice(server *mcpsdk.Server, notice func() string) {
	server.AddReceivingMiddleware(func(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
		return func(ctx context.Context, method string, req mcpsdk.Request) (mcpsdk.Result, error) {
			res, err := next(ctx, method, req)
			if err != nil {
				return res, err
			}
			switch r := res.(type) {
			case *mcpsdk.InitializeResult:
				if text := notice(); text != "" {
					r.Instructions = text + "\n\n" + r.Instructions
				}
			case *mcpsdk.DiscoverResult:
				if text := notice(); text != "" {
					r.Instructions = text + "\n\n" + r.Instructions
				}
			}
			return res, nil
		}
	})
}

func NewMCPServer(version string) *mcpsdk.Server {
	return mcpsdk.NewServer(
		&mcpsdk.Implementation{
			Name:    "nano-brain",
			Version: version,
		},
		&mcpsdk.ServerOptions{
			KeepAlive:    KeepAliveInterval,
			Instructions: ServerInstructions,
		},
	)
}
