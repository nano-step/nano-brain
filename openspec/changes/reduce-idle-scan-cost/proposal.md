## Why

Tracking: none; found while profiling a live daemon.

A daemon with nothing to index still keeps Postgres and the CPU busy:

- Every scan of a Rails collection runs the Ruby cross-file pass, which deletes and re-inserts all `calls` and `reconcile` edges of the workspace one row at a time. In a replayed daemon log of 37.6 hours, nothing the pass reads had changed before 178 of 248 passes (72%). In the busiest workspace that was 37 of 85 (44%).
- The pass reads `.rb` files the scan ignores, so `vendor/` gets edges that the next scan deletes again.
- Every scan purges every ignored directory, and each purge reads the whole `graph_nodes` table.
- Flow materialization rebuilds the index over all edges for every entry point.

## What Changes

- A scan runs the Ruby pass only when the graph of the workspace changed since the collection's last committed pass. The explicit re-extraction still always runs it.
- The pass reads only the `.rb` files a scan would index.
- An ignored directory is purged once per process, and again when it may hold rows again.
- `Materialize` builds the edge index and the service name once and shares them between entry points.

## Capabilities

### New Capabilities
- `idle-scan-cost`: what a scan may write or delete when nothing changed.

### Modified Capabilities

## Impact

- Code: `internal/watcher/watcher.go`, `internal/flow/builder.go`, `internal/flow/materializer.go`, `internal/codesummarize/service.go`, one argument on `handlers.ReindexCFG` and one line of wiring in `cmd/nano-brain/main.go`. No schema, API, MCP or config change.
- Edges of ignored, oversized or non-UTF8 `.rb` files are no longer created by the pass. Existing edges under ignored directories go away on the first scan after the upgrade.

## Non-goals

- Making a needed Ruby pass cheaper, for example by writing only the difference.
- Contextual JS/TS re-extraction, which still runs the pass unconditionally.
