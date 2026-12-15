## Context

`Queue.Run` calls `scanPending` at startup and on every `rescanInterval` (5 min) tick. `scanPending` runs `scanByStatus(ctx, false)` for pending chunks and then `scanByStatus(ctx, true)` for `embed_failed` chunks. Each call loops on `GetPendingChunksAllWorkspaces(ctx, scanBatchSize)` or `GetFailedChunksAllWorkspaces`. Both queries are `ORDER BY created_at LIMIT $1` with no cursor, so every iteration after the first returns the same rows. Those rows are now in `inflight`, `Enqueue` skips them, and the June 2026 guard (`batchSkipped == len(ids)`) stops the loop. Net effect: at most `scanBatchSize` (1,000) chunks per rescan.

Measured on the dev DB: 53,044 pending rows share only 1,471 distinct `created_at` values (bulk inserts get the same `now()`), so the cursor must break ties.

## Goals / Non-Goals

**Goals:**
- One rescan enqueues pending chunks until no rows remain, the channel or backpressure limit is hit, or ctx is cancelled.
- Within one scan, no row is skipped or returned twice, including heavy `created_at` ties.
- The scan loop always terminates, with no spinning on in-flight rows.

**Non-Goals:**
- Early rescan when the channel drains, or tuning the batch size, interval, capacity or concurrency.
- Changing the retry policy for hard-failed chunks.
- Changing the failed-chunk scan.

## Decisions

### D1. Keyset cursor on (created_at, id) for the pending query

Only the pending query changes:

```sql
-- name: GetPendingChunksAllWorkspaces :many
SELECT c.id, c.created_at FROM chunks c
WHERE c.embed_status = 'pending'
  AND (c.created_at, c.id) > (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid)
  AND EXISTS (
    SELECT 1 FROM workspaces w
    WHERE w.hash = c.workspace_hash
  )
ORDER BY c.created_at, c.id
LIMIT sqlc.arg(lim);
```

sqlc (database/sql mode, so non-null timestamptz maps to `time.Time`) generates `GetPendingChunksAllWorkspacesParams{AfterCreatedAt time.Time, AfterID uuid.UUID, Lim int32}` and `GetPendingChunksAllWorkspacesRow{ID uuid.UUID, CreatedAt time.Time}`. The explicit casts are required so sqlc and pgx can type the ROW comparison. `chunks.created_at` is `NOT NULL DEFAULT now()` (00030); the dev DB has 0 NULLs.

`GetFailedChunksAllWorkspaces` is not changed.

Rejected alternatives:
- `OFFSET`: rows change status while the scan runs, so offsets shift and silently skip rows. Cost also grows with depth.
- A created_at-only cursor: with 36 rows per timestamp on average (up to 4,082 measured), `>` skips ties and `>=` repeats them.
- An id-only cursor with an `(embed_status, id)` index: the same index cost, but it loses the oldest-first order the existing spec states.
- Excluding in-flight IDs in SQL (`NOT (id = ANY($1))`): up to 10k UUIDs per query, and it still needs a stop rule.
- Raising `scanBatchSize`: it only moves the cap.

### D2. QueueQuerier signature

```go
GetPendingChunksAllWorkspaces(ctx context.Context, arg sqlc.GetPendingChunksAllWorkspacesParams) ([]sqlc.GetPendingChunksAllWorkspacesRow, error)
GetFailedChunksAllWorkspaces(ctx context.Context, limit int32) ([]uuid.UUID, error) // unchanged
```

`*sqlc.Queries` satisfies these directly (only production caller: cmd/nano-brain/main.go). The inline `mockQuerier` in `queue_test.go` is updated to match.

### D3. Split the scan into a pending pager and the unchanged failed scan

- `scanPending` calls `scanFailedChunks(ctx)` first and then `scanPendingChunks(ctx)`. The failed scan is bounded at one page (at most 1,000), so it keeps today's retry budget, and the pending scan can't take its slots by filling the channel first. It keeps the existing `scan complete` log line with the same fields (`pending`, `recovered`, `skipped_inflight`). `skipped_inflight` now counts in-flight skips across every page, so it can be in the tens of thousands on a large backlog. Before, it stopped at roughly one batch.
- `scanFailedChunks` issues exactly one `GetFailedChunksAllWorkspaces(ctx, scanBatchSize)` query per rescan, with today's `clearRetries` and queue-full stop. Today's loop always ran a second query when the first page was full, but that query only re-read the same rows (now in flight) and hit the all-in-flight break, so it never enqueued anything. Dropping it keeps the behaviour and makes the failed scan exactly one page.
- `scanPendingChunks`:
  - The cursor starts at `(time.Time{}, uuid.Nil)` on every call; nothing persists across rescans. The cursor must only ever be set from values returned by the query. pgx truncates `time.Time` to microseconds, so a Go-side timestamp could skip rows. Add a comment saying so.
  - After each page, the cursor moves to the last row's `(CreatedAt, ID)`.
  - The loop exits when:
    1. the page has fewer than `scanBatchSize` rows;
    2. the existing queue-full condition fires after a failed `Enqueue`. In practice only `len(q.ch) >= channelCapacity` can trigger it; `pending >= rejectionThreshold` is unreachable (pre-existing, left as is);
    3. `ctx.Err() != nil`, checked before each query;
    4. the query errors (logged with the same message as today).
  - There is no "all items in batch already in-flight" break. Progress is guaranteed because the cursor strictly increases, and the number of pages is bounded by pending rows / 1,000.
  - It keeps counting in-flight skips and keeps the `scan stopped (queue full)` log line.

### D4. Failed scan unchanged

`embed_failed` rows include hard provider rejections (400/413/422) that will fail again. Leaving the failed scan exactly as it is keeps today's load bound and avoids dead cursor parameters. Known pre-existing limit: every rescan re-fetches the oldest 1,000 failed rows, so later failed rows can starve behind permanent failures. That's out of scope here.

### D5. Partial paging index via migration 00035

`migrations/00035_chunks_embed_status_cursor_index.sql`:

```sql
-- +goose Up
-- +goose NO TRANSACTION
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_chunks_embed_status_cursor
  ON chunks (embed_status, created_at, id)
  WHERE embed_status IN ('pending', 'embed_failed');
DROP INDEX CONCURRENTLY IF EXISTS idx_chunks_embed_status;

-- +goose Down
-- +goose NO TRANSACTION
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_chunks_embed_status
  ON chunks (embed_status, created_at)
  WHERE embed_status IN ('pending', 'embed_failed');
DROP INDEX CONCURRENTLY IF EXISTS idx_chunks_embed_status_cursor;
```

This follows the pattern of 00014. The old index is a strict prefix of the new one, so the unchanged failed query and its `ORDER BY created_at` still use an index. Without `id` in the index, a page inside a `created_at` tie group re-reads and re-sorts the whole group. That measured 3.5 ms for a 4,082-row group, but bulk inserts reach at least 11,243 rows, and cost grows with group size times pages. With the paging index, the pending query is an Index Scan range on `(embed_status, created_at, id)` with no Sort node, so the spec keeps forbidding one. It can't be an Index Only Scan, because the `EXISTS (workspaces)` check reads `workspace_hash` from the heap.

## Risks / Trade-offs

- [Rows inserted during a scan with created_at behind the cursor] They're missed by that scan only; the next rescan resets the cursor. They were also enqueued directly at insert time unless the channel was full.
- [Rows behind the cursor whose Enqueue hit a full channel, or whose MarkChunkEmbedded failed] They stay pending and wait up to one `rescanInterval`. Pre-existing, and bounded.
- [Rows changing status mid-scan] An embedded row simply stops matching. No duplicates, because `inflight` still dedups.
- [Wasted pages per rescan] The cursor resets each scan, so a rescan reads pending_rows/1000 pages (about 57 on the dev DB), most of them in-flight rows that get skipped. Each page is a few ms on the paging index. A cursor that persists across rescans is a possible follow-up.
- [Drain ceiling] Each rescan enqueues at most `channelCapacity` (10k), because the scan runs inside `Run`'s select loop. Throughput is min(provider throughput, about 10k per 5 min), roughly 10x today. Early rescan is a non-goal.
- [CONCURRENTLY failure leaves an INVALID index] Same exposure as 00014. `IF NOT EXISTS` would then skip the rebuild; if this shows up, the operator drops the invalid index and restarts. The old index is dropped only after the create succeeds.
- [Index build on a large table] Non-blocking. It scans all chunks once but stores only pending/failed rows.
- [queue_depth looks higher] `/api/status` can show up to 10,000 right after a rescan. Noted in the PR body.

## Migration / Rollback

Migration 00035 swaps the index without blocking reads or writes. To roll back, run goose down for 00035 (it recreates the old index, then drops the new one) and then deploy the previous binary. If you skip goose down, the old binary still works: its `ORDER BY created_at` query uses the prefix of the new index. No data is changed.

## Test strategy

- Unit (`queue_test.go`, inline mock that honours cursor and limit over a slice sorted by (created_at, id), with heavy created_at ties that cross page boundaries):
  - one `scanPending` enqueues all 2,500 pending rows (fails on current code with 1,000);
  - exactly 2,000 pending rows: enqueues 2,000, and the third query returns 0 rows and the scan exits;
  - the first pending query is issued with `(time.Time{}, uuid.Nil)`, and each later query uses the previous page's last row;
  - with more pending rows than channel capacity, the scan stops at capacity with a bounded number of queries and no spinning;
  - when every row is already in flight, the scan advances the cursor and terminates after `ceil(rows/1000)` queries with 0 new sends;
  - a cancelled ctx stops the scan before the next query;
  - the failed scan with 2,500 failed rows calls `GetFailedChunksAllWorkspaces` and enqueues exactly as today (callCount == 1 when the page is all new; it does not page further);
  - ordering: with 2,500 failed rows and 20,000 pending rows, one `scanPending` (empty channel at the start) enqueues every failed row from the first bounded page (up to 1,000) before any pending row, and the pending scan then fills the rest of the channel;
  - the mock filters on the cursor. Tests assert the `AfterCreatedAt`/`AfterID` recorded for every call and that the number of distinct IDs enqueued equals the expected count.
- Integration (`//go:build integration`, `testutil.SetupTestDB`):
  - 2,500 pending chunks inserted in one transaction (identical created_at). Paging `GetPendingChunksAllWorkspaces` at limit 1,000 returns exactly 2,500 distinct IDs, ordered, with no duplicates;
  - rows of a workspace missing from `workspaces` are excluded, if the FK allows such rows (otherwise noted as not applicable);
  - after migrations, `idx_chunks_embed_status_cursor` exists and `idx_chunks_embed_status` does not (update `TestMigration_EmbedStatusIndex_Exists`);
  - EXPLAIN of the pending query with a cursor inside a tie group, inside a transaction with `SET LOCAL enable_seqscan = off` (the test table is tiny), shows `Index Scan using idx_chunks_embed_status_cursor`, with no `Sort` / `Incremental Sort` node;
  - `TestExportCleanupMigrationUpDownUp` (internal/storage/export_cleanup_migration_integration_test.go) stops hardcoding head 34. It reads the head from goose, calls `goose.DownToContext(ctx, db, ".", 33)` (not `DownContext`, which now stops at 34), asserts version 33, migrates up, and asserts it ends at the head again. That exercises the down path of both 00035 and 00034. Re-run `internal/codesummarize/migration_00031_integration_test.go`, which now also runs 00035 down.
- Migration up/down/up on an isolated schema succeeds.
- E2E (`nanobrain_test`, `:3199`): a backlog of at least 3,000 pending chunks, old v2026.12.1503 vs new binary, measuring scan log counts and the time to drain.
