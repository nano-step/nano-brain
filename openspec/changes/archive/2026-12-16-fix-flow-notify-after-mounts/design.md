## Context

`flowNotify` is set by `WithFlowNotify`; in production it is `go mat.Trigger(gctx, ws)`. `Trigger` runs `Materialize` immediately and coalesces concurrent calls into one rerun. `processFile` is reached only from `scanCollectionNoMounts`, whose two callers (`processWorkspace`, `scanCollection`) both end with `resolveExpressMounts(ctx, ws)`.

## Goals / Non-Goals

Goal: materialization for a tick starts only after that tick's mount pass has finished, at most once per workspace per tick. Non-goals: see proposal.

## Decisions

1. **Mark, then flush.** Add `flowPending map[string]bool` to `Watcher`, guarded by `w.mu`, initialised where the other maps are. `processFile` replaces `w.flowNotify(col.workspaceHash)` with `w.markFlowPending(col.workspaceHash)`, still inside `if w.graphRegistry != nil` and still only when `w.flowNotify != nil`.
2. **Flush on every exit of the mount pass.** `resolveExpressMounts` starts with `defer w.flushFlowNotify(workspaceHash)`. The helper takes `w.mu`, reads and deletes the mark, releases the lock, then calls `w.flowNotify(ws)` if the mark was set. Deferred calls run after `tx.Commit()` and after `tx.Rollback()`, so a successful pass is visible to the materializer, and the non-Express early return flushes too.
   - Rejected: notifying again after the commit while keeping per-file notifications. It adds one materialization per tick for every Express workspace, including unchanged scans, unless change detection is added.
   - Rejected: flushing in `processWorkspace` and `scanCollection` after the mount call. That is two call sites to keep in sync, and the defer keeps the flush tied to the pass itself.
3. **Failure behaviour unchanged.** A failed transaction still flushes, matching master: the files indexed in that tick get materialized, with router-local keys. Holding the mark until a later successful pass would leave a non-Express-related change unmaterialized if the mount pass keeps failing.
4. **Cleanup.** `UnwatchWorkspace`, the `workspaceGone` branch of `UnwatchCollection` and the `ResetWorkspace` cleanup delete the workspace's `flowPending` entry next to the existing per-workspace map cleanup, so a removed and re-registered workspace does not get a stray notification.
5. **Lock ordering.** `flushFlowNotify` calls `flowNotify` without holding `w.mu`. `workspaceHasExpress` and `markFlowPending` take `w.mu` briefly and are never called with it held, matching the existing helpers.

## Risks / Trade-offs

- `ReextractEdgesForWorkspace` (`POST /reindex`) also calls `resolveExpressMounts`. It never marks. The workspace lease is a read lease, so it can run alongside a tick on the same workspace and consume that tick's mark. The notification then fires after its own complete mount commit, which still sees a consistent graph, and the tick may notify once more for files indexed afterwards. `Trigger` coalesces, so the cost is at most one extra materialization. Accepted.
- Re-extraction (`upgradeExpressExtraction`, `reextractEdges`) changes edges without marking, so a mount pass in a tick that indexed nothing stays silent. Same as master, out of scope.
- A context cancelled mid-tick still flushes; `Trigger` receives the server context, not the tick context, so this matches today.

## Migration / Rollback

No migration. Rollback is a revert.

## Test Strategy

Every test records all callback invocations and asserts the count at the end, so too early and too many are reported separately. Tests drive ticks through `processWorkspace`/`processDirty`, never bare `processFile`.

Integration tests in `internal/watcher/flow_notify_785_integration_test.go`, reusing the Express fixtures from `express_mounts_769_integration_test.go`:
- `TestFlowNotifyRunsAfterExpressMountCommit`: an app file mounting a router at `/api/v1` and a router with `GET /items/data`. `WithFlowNotify` runs a callback that queries the graph edges synchronously at notification time. The composed `GET /api/v1/items/data` route edge exists when the callback runs, and the callback runs exactly once for the tick. Repeat after `ResetWorkspace` plus reindex. On master the first callback runs before the composed edge exists.
- `TestFlowNotifyOncePerTick`: a non-Express workspace with 3 changed files gets exactly 1 notification per tick, and an unchanged tick gets 0.
- `TestFlowNotifyAfterFailedMountCommit`: a trigger on `graph_edges` makes the derived insert fail. The tick still notifies exactly once. After dropping the trigger and touching a file, the next tick notifies once and the composed edge exists at that point.
