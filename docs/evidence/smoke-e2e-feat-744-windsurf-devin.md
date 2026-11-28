# smoke:e2e — #744 Windsurf / Devin Desktop MCP config

Change type: `user-feature` · Branch: `kokorolx/feat-harvest-windsurf-devin-desktop-mcp_config.j` · Date: 2026-11-29

## Setup

Server: binary built from source with `CGO_ENABLED=0`, run on **port 3199** against **`nanobrain_test`**. Never `nanobrain_dev`, never `:3100`. Stopped afterwards by exact PID; `nanobrain-pg` untouched.

```bash
CGO_ENABLED=0 go build -o /tmp/nb-smoke-744 ./cmd/nano-brain
NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1 NANO_BRAIN_SERVER_PORT=3199 \
  DATABASE_URL="postgres://nanobrain:nanobrain@localhost:5432/nanobrain_test" \
  /tmp/nb-smoke-744 serve &
```

Database binding confirmed from the server's own log before probing:

```
{"level":"info","url":"postgres://***:***@localhost:5432/nanobrain_test","message":"database pool connected"}
{"level":"info","addr":"localhost:3199","message":"HTTP server listening"}
```

## 1. REST surface

```bash
curl -s http://localhost:3199/api/status
```

```json
{"pg_status":"healthy","migration_version":33,"version":"dev"}
```

## 2. MCP surface

```bash
curl -s -X POST http://localhost:3199/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"smoke","version":"1"}}}'
```

```
HTTP/1.1 200 OK
Content-Type: text/event-stream

event: message
data: {"jsonrpc":"2.0","id":1,"result":{"capabilities":{"logging":{},"tools":{"listChanged":true}},"protocolVersion":"2025-03-26","serverInfo":{"name":"nano-brain","version":"dev"}}}
```

`tools/list` returns the `memory_*` tools (`memory_status`, `memory_wake_up`, `memory_query`, …), so a Windsurf / Devin Desktop client pointed at this endpoint gets the same tool surface as every other client.

## 3. Wizard writes the Windsurf config

Focused run of the wizard and detection tests against a temporary `HOME`:

```bash
go test -race -short -v -run 'TestDetectWindsurfConfigPaths|TestPromptMCPClientConfig_WindsurfWritesGlobalServerURL|TestMergeJSONMCPEntry_NullRoot|TestMergeJSONMCPEntry_ExistingFileMode|TestMergeCodexTOMLEntry_ExistingFileMode' ./cmd/nano-brain
```

```
--- PASS: TestMergeJSONMCPEntry_ExistingFileMode (0.01s)
--- PASS: TestMergeCodexTOMLEntry_ExistingFileMode (0.00s)
--- PASS: TestDetectWindsurfConfigPaths (0.00s)
--- PASS: TestPromptMCPClientConfig_WindsurfWritesGlobalServerURL (0.00s)
--- PASS: TestMergeJSONMCPEntry_NullRoot (0.00s)
PASS
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	2.450s
```

The wizard prints the client path, writes `mcpServers["nano-brain"] = {"serverUrl": "http://localhost:3100/mcp"}` with **no** `?workspace=` (global config), preserves an unrelated `other` server entry, and on a declined overwrite leaves a seeded different `serverUrl` byte-identical.

## 4. File mode and secret handling

Table-driven `TestMergeJSONMCPEntry_ExistingFileMode` / `TestMergeCodexTOMLEntry_ExistingFileMode` cover a pre-existing `0644` file:

| Entry URL | Resulting mode |
|---|---|
| `http://localhost:3100/mcp` | `0644` (mode kept) |
| `http://localhost:3100/mcp?workspace=w` | `0644` (mode kept) |
| `http://vps:3100/mcp?token=secret` | `0600` |
| `http://vps:3100/mcp?%74oken=secret` | `0600` |
| `http://vps:3100/mcp?%zz=secret` | `0600` |
| `http://vps:3100/mcp#secret` | `0600` |
| `http://vps:3100/mcp?key=secret` | `0600` |
| `http://user:pass@vps:3100/mcp` | `0600` |

A new file is created `0600`; a committed `.mcp.json` no longer flips to `0600` in git (#725 item 2).

## Teardown

```bash
kill "$(cat /tmp/nb-smoke-744.pid)"
```

The `nanobrain-pg` container and the dev daemon on `:3100` were not touched.

