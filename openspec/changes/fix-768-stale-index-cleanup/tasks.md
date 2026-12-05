## 1. Event-driven cleanup

- [x] 1.1 Replace `cleanupDeletedDocument` with `cleanupDeletedPath` covering exact doc + `?`-synthetic docs + `<path>/` subtree
- [x] 1.2 Delete graph rows for exact file (both stored forms) and directory prefix
- [x] 1.3 Drop per-workspace file-cache entries for the whole subtree
- [x] 1.4 Switch prefix deletes from LIKE to `starts_with` (fixes `_`/`%` over-match) in the new code and `cleanupPathPrefix`

## 2. Scan-time sweep

- [x] 2.1 Track `seen` files + walk-error state in `scanCollection`
- [x] 2.2 `sweepMissingDocuments`: ENOENT-only deletion, batched, with graph rows + cache cleanup
- [x] 2.3 Disable sweep on walk error, ctx cancellation, or missing/unmounted collection root

## 3. CLI

- [x] 3.1 `prune-missing --workspace <hash|name|prefix> [--dry-run]` with per-top-level-directory counts
- [x] 3.2 Skip collections whose root is not accessible
- [x] 3.3 Wire dispatch in main.go + printUsage + ops_usage_test.go

## 4. Verification

- [x] 4.1 Regression integration tests: directory removal, file+symbols removal, stopped-server deletion, root-missing guard, unchanged-tree stability
- [x] 4.2 Update #584 missing-file test to sweep+self-healing semantics
- [x] 4.3 `go build ./... && go test -race -short ./...`
- [x] 4.4 `go test -race -tags=integration ./...` (watcher, cmd, storage)
- [x] 4.5 smoke:e2e — real server, rm -rf repro, stopped-server repro, prune-missing dry-run/real (evidence in docs/evidence/fix-768-stale-index-cleanup/)
