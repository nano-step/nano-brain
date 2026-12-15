## Why

Issue #798: each embed-queue rescan (at startup and every 5 minutes) hands the workers at most 1,000 pending chunks, even when the channel has 9,000 free slots. On a real database with 57k pending chunks the backlog drains at about 200 chunks/min while Ollama sits idle most of the time. Clearing it takes about 4.8 hours instead of minutes. This showed up right after the #796 fix, which removed the backoff stall and exposed this cap as the next bottleneck.

## What Changes

- The pending-chunk scan query pages with a `(created_at, id)` keyset cursor instead of re-reading the first `LIMIT 1000` rows.
- One rescan keeps paging until there are no more pending rows, the channel or backpressure limit is reached, or the context is cancelled. It never stops just because a page was already in flight.
- The "all items in batch already in-flight" stop is removed. The moving cursor already guarantees progress, which was the reason that stop existed (June 2026 infinite-loop fix).
- The failed-chunk scan is unchanged (same query, still one page per rescan) but now runs before the pending scan, so a full channel can't starve it, so permanently failing chunks aren't re-sent to the provider in bulk every 5 minutes.
- New migration `00035` replaces the partial index `idx_chunks_embed_status (embed_status, created_at)` with `idx_chunks_embed_status_cursor (embed_status, created_at, id)`, built and dropped `CONCURRENTLY`. Without `id` in the index, each page inside a large `created_at` tie group (bulk inserts share `now()`) would re-read and re-sort the whole group.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `embed-queue`: the partial index requirement now covers `(embed_status, created_at, id)` under the new name, and a new requirement covers rescan paging with a keyset cursor until the channel is full.

## Impact

- Code: `internal/storage/queries/embeddings.sql` (pending query only), `migrations/00035_chunks_embed_status_cursor_index.sql`, `internal/embed/queue_integration_test.go` (index check), regenerated `internal/storage/sqlc/embeddings.sql.go`, `internal/embed/queue.go` (`QueueQuerier`, `scanByStatus`), `internal/embed/queue_test.go`, `internal/embed/AGENTS.md`.
- APIs: no REST, MCP or config change. `/api/status` keeps the same fields.
- DB: one non-blocking index swap on `chunks` (partial, pending/failed rows only). The pending query becomes an Index Scan range on the new paging index with no sort node. Each rescan reads pending_rows/1000 pages at a few ms each; most are in-flight rows that get skipped.
- Ops: the backlog drains at min(provider throughput, about 10,000 per rescan) instead of 1,000 per 5 minutes. `/api/status` `queue_depth` can show up to 10,000 right after a rescan, which is expected.

## Non-goals

- Triggering an early rescan when the channel drains before the 5-minute tick. The scan still waits for the ticker once it stops at channel capacity.
- Changing `scanBatchSize`, `rescanInterval`, channel capacity or concurrency.
- Changing how `embed_failed` chunks are rescanned or retried. The failed scan keeps re-fetching the oldest 1,000 failed rows each rescan, so later failed rows can starve behind permanent failures. That's pre-existing and tracked separately.
- Removing the unreachable `rejectionThreshold` (50,000) check; `pending` can't exceed channel capacity (10,000).
