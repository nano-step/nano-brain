# Tasks: Keyset-paged embed rescan (#798)

## 1. Failing tests first

- [x] 1.1 Update `mockQuerier` in `internal/embed/queue_test.go` to the new pending signature. It serves a slice sorted by `(CreatedAt, ID)`, filters on the cursor, honours `Lim`, and records the params of every call.
- [x] 1.2 `TestScanPending_DrainsMoreThanOneBatch`: 2,500 tied pending rows; one scan enqueues 2,500 distinct IDs; recorded cursors start at `(time.Time{}, uuid.Nil)` and then equal each previous page's last row. Scenario: One rescan drains more than one batch.
- [x] 1.3 `TestScanPending_ExactMultipleTerminates`: 2,000 rows; 3 pending queries, the last returning 0. Scenario: Exact multiple of the batch size terminates cleanly.
- [x] 1.4 `TestScanPending_StopsAtChannelCapacity`: more pending rows than free slots; stops when full with a bounded number of queries. Scenario: Scan stops at channel capacity.
- [x] 1.5 `TestScanPending_AllInFlightTerminates`: all rows pre-enqueued; 0 new sends; exactly `ceil(rows/1000)` queries. Scenario: All rows already in flight.
- [x] 1.6 `TestScanPending_CancelledContextStops`: cancel after the first page; no further pending query. Scenario: Cancelled context stops the scan.
- [x] 1.7 `TestScanPending_FailedFirstAndBounded`: 2,500 failed and 20,000 pending rows; failed IDs from the first page are enqueued before any pending ID; one failed query; pending fills the rest. Scenario: Failed scan runs first and stays bounded.
- [x] 1.8 Integration `TestGetPendingChunksAllWorkspaces_KeysetTies` (`//go:build integration`): 2,500 pending chunks in one transaction; paging at 1,000 returns 2,500 distinct ordered IDs; rows of a missing workspace are excluded if the FK allows them. Scenario: Ties on created_at are neither skipped nor duplicated.
- [x] 1.9 Integration `TestGetPendingChunksAllWorkspaces_UsesCursorIndex`: EXPLAIN with the cursor inside a tie group under `SET LOCAL enable_seqscan = off` shows `Index Scan using idx_chunks_embed_status_cursor` and no Sort/Incremental Sort. Scenario: Embed worker pending scan uses index.
- [x] 1.10 Update `TestMigration_EmbedStatusIndex_Exists`: the cursor index exists and the old index does not. Scenario: Migration is reversible without lock.
- [x] 1.11 Capture the unit tests failing on current master in `red.txt`.

## 2. Implementation

- [x] 2.1 `migrations/00035_chunks_embed_status_cursor_index.sql` exactly as in design D5.
- [x] 2.2 Change `GetPendingChunksAllWorkspaces` in `internal/storage/queries/embeddings.sql` to the D1 SQL; leave `GetFailedChunksAllWorkspaces` unchanged. Run `sqlc generate`.
- [x] 2.3 Update the `QueueQuerier` pending method signature (D2).
- [x] 2.4 Split `scanByStatus` into `scanFailedChunks` (today's failed logic, unchanged) and `scanPendingChunks` (cursor pager, D3). `scanPending` runs failed first, then pending, and keeps the `scan complete` log fields. Add the cursor-source comment.
- [x] 2.5 Update other `scanByStatus` call sites in tests (`queue_test.go`, `queue_integration_test.go`).
- [x] 2.6 `TestExportCleanupMigrationUpDownUp`: read the head from goose, `DownToContext(33)`, assert 33, Up, assert the head.
- [x] 2.7 Capture the tests passing in `green.txt`.

## 3. Docs, verification, E2E, archive

- [x] 3.1 `internal/embed/AGENTS.md`: the rescan pages with a `(created_at, id)` cursor until the channel is full; the failed scan runs first, one page.
- [x] 3.2 Gates: gofmt, vet, build, `-race -count=3 ./internal/embed/`, `-race -short ./...`, `-race -tags=integration ./...` (including `internal/codesummarize` migration_00031), `git diff --check`, sqlc diff clean.
- [ ] 3.3 Migration up/down/up passes on an isolated schema (covered by 2.6).
- [ ] 3.4 E2E on `nanobrain_test`/`:3199`: a backlog of at least 3,000 pending chunks, v2026.12.1503 vs new; scan log counts and time to drain in `e2e-summary.md`.
- [ ] 3.5 `openspec archive fix-embed-scan-pagination -y` and `openspec validate --strict` after E2E passes.
