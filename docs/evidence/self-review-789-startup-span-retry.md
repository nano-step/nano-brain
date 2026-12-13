# Startup span repair (#789)

## Actions Taken

Checked the startup walk, retry admission, cancellation and pending-state
cleanup. Compared the reviewed watcher and both test files against their
checksums before committing. Checked the new helper call sites.

## Files Changed

- `internal/watcher/watcher.go`: retry scheduling and repair results.
- `internal/watcher/watcher_test.go`: check for nil retry state after reset.
- `internal/watcher/symbol_span_retry_789_test.go`: retry regressions.

## Findings Summary

Graph freshness and a complete filesystem walk are separate conditions.
Only a full walk with successful repair and a live context clears a
registered collection's retry. The graph marker still requires current edges.
Reset and unwatch remove obsolete state. There is no public API change.

## Resolution Status

Both initial retry defects are covered by passing regressions. The build,
short race suite, integration race suite and isolated startup smoke passed.
The transient query failure used a scripted backend, not a PostgreSQL fault.
