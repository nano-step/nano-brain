## 1. Tests first (red)

- [x] 1.1 `TestFlowNotifyRunsAfterExpressMountCommit` (fresh index, reset plus reindex). Scenarios: Fresh index sees composed routes, Reset and reindex
- [x] 1.2 `TestFlowNotifyOncePerTick` (non-Express workspace, 3 changed files, then an unchanged tick). Scenarios: One notification per tick, Unchanged tick, Workspace without Express
- [x] 1.3 `TestFlowNotifyAfterFailedMountCommit`. Scenario: Failed mount transaction
- [x] 1.4 Capture the failing run on master in `.omc/state/785/red.txt`

## 2. Implementation

- [x] 2.1 `flowPending` map, `markFlowPending`, `flushFlowNotify` in `internal/watcher/watcher.go`
- [x] 2.2 `processFile` marks instead of notifying
- [x] 2.3 `resolveExpressMounts` defers the flush
- [x] 2.4 Tests green in `.omc/state/785/green.txt`

## 3. Docs, gates, E2E, archive

- [x] 3.1 Docs: no watcher AGENTS.md exists; timing is documented in the spec and in the helper comments
- [x] 3.2 gofmt, vet, build, `-race -count=3 ./internal/watcher/`, short suite, integration suite, `git diff --check`
- [x] 3.3 E2E old vs new on `nanobrain_test`/`:3199`
- [x] 3.4 `openspec archive fix-flow-notify-after-mounts -y` and validate
