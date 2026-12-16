## Why

Issue #785. The watcher notifies flow materialization after every indexed file (`processFile`), but the Express mount pass (`resolveExpressMounts`, #774/#769) commits the composed full-path route edges later in the same tick. The materializer runs immediately when notified, so it can read the edges before the mount pass commits and build flows from router-local keys only. Nothing notifies it again until another file is indexed. Every fresh index, first index or reset plus reindex, runs into this ordering.

## What Changes

- `processFile` marks the workspace as needing flow materialization instead of notifying right away.
- `resolveExpressMounts` notifies once for a marked workspace when it returns, after its transaction has committed or failed, and clears the mark. Workspaces without Express go through the same exit, so they are notified at the same point in the tick.
- Each indexing tick therefore notifies at most once per workspace, and only if the tick indexed a file.

## Capabilities

### New Capabilities

### Modified Capabilities
- `express-route-graph`: adds a requirement on when flow materialization is notified. The base requirements are in the unarchived change `feat-769-express-mount-prefix`, so the delta uses ADDED Requirements.

## Impact

- Code: `internal/watcher/watcher.go` (`processFile`, a new mark and flush helper) and `internal/watcher/express_mounts.go` (`resolveExpressMounts`). No schema, API, MCP or config change.
- Fewer materializations: one per workspace per tick instead of one per indexed file.
- A failed mount transaction still notifies, as master does today, so the files indexed in that tick are materialized with router-local keys. The next tick that indexes a file retries both.

## Non-goals

- Notifications from the re-extraction and orphan-sweep paths. They do not notify on master and are not part of #785 (the earlier prototype added them).
- Change detection on the derived edge set.
