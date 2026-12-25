## Why

Nothing tells a user that a newer nano-brain exists. Daemons run for weeks on old versions and miss fixes.

## What Changes

- The server asks npm once a day for a newer version. `updates.check: false` turns this off.
- While there is one, MCP clients that connect are told in the server instructions to show the changelog and ask the user.
- New command `nano-brain update` with `--check`, `--yes` and `--skip`. It shows the changelog, installs after a yes, checks that the new binary starts and restarts the server if launchd runs it.
- `GET /api/status` reports `launchd_service`, `pid` and `executable`, so the command can tell which job and which copy the server is.

## Capabilities

### New Capabilities
- `update-offer`: when a newer version is offered and what may install it.

### Modified Capabilities

## Impact

- Code: `internal/update`, `cmd/nano-brain/cmd_update.go`, `internal/mcp/server.go`, `internal/server/handlers/health.go`, `internal/config`. No schema change.
- New outbound requests: `registry.npmjs.org` once a day from the server; that and the `github.com` release feed from the command. They carry no user data.

## Non-goals

- Installing without a yes.
- Updating copies from install.sh, npx, pnpm, containers or Windows. The command says how to.
- Restarting servers that launchd does not run.
- Codex. Its model does not see server instructions.
