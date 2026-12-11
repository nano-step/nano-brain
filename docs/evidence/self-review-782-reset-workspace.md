## Self-Review: fix/782-reset-workspace
Date: 2026-12-11
Reviewer: implementing agent (self-review ladder only; the independent review gate is the PR review)

## Actions Taken
- Checked that every new identifier has a caller in the diff (workspaceGate, leaseWorkspace, ResetWorkspace, dropFileCacheForWorkspace, processWorkspace, backfillCollectionSymbolSpans, DeleteGraphEdgesByWorkspace, wipeWorkspace) and removed what the change made unused (ResetWorkspaceState, clearExpressExtraction, expressDrainTimeout, the backfill done channel, resolveExpressMountsOnce).
- Checked every lease entry point for nesting: no code path takes a second lease for the same workspace while holding one (reextractEdges and resolveExpressMounts stay unleased internals).
- Checked lock order: workspaceGate releases w.mu before RLock, and ResetWorkspace takes w.mu only after it holds the write side, so neither waits on the other.
- Mutation-checked the new tests: without the fileCache drop the re-index and shared-path tests fail, without the write-side lock the three stalled-writer tests fail, and without the graph and flowchart deletes the handler integration test fails.
- Ran build, -race -short, -race -tags=integration on nanobrain_test, and the smoke on :3199, plus the same smoke on origin/master as a control (fails as the issue describes).
- Grepped the diff and evidence for private workspace names and paths.

## Findings
| # | Severity | File | Description | Status |
|---|----------|------|-------------|--------|
| 1 | minor | internal/watcher/watcher.go | A reset waits for the slowest lease without a bound. Every lease honors its cancelled ctx or has its own deadline (expressWriteTimeout), so the wait is bounded in practice; noted in a ponytail comment. | ACCEPTED |
| 2 | minor | internal/watcher/watcher.go | gates holds one entry per workspace hash ever leased and is not pruned on unwatch, since a lease from before the unwatch must still exclude a later reset. | ACCEPTED |
| 3 | minor | internal/server/handlers/reset_workspace.go | The non-transactional path (db nil, tests only) now fails on a summarization cleanup error instead of warning, matching the tx path. | ACCEPTED |

## Summary
- Critical: 0 found
- Major: 0 found
- Minor: 3 found, 3 accepted
- golangci-lint is not installed locally (gate 3.4 SKIP); go vet is clean.
