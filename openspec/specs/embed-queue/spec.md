# embed-queue Specification

## Purpose
TBD - created by archiving change embed-status-index-and-inflight-dedup. Update Purpose after archive.
## Requirements
### Requirement: Partial composite index on chunks.embed_status
The `chunks` table SHALL have a partial composite index `idx_chunks_embed_status_cursor` covering `(embed_status, created_at, id)`, filtered by `WHERE embed_status IN ('pending', 'embed_failed')`. It replaces `idx_chunks_embed_status (embed_status, created_at)`. Migration `00035` SHALL create the new index and drop the old one with `CREATE INDEX CONCURRENTLY` / `DROP INDEX CONCURRENTLY`, so neither step takes a lock that blocks reads or writes on `chunks`.

#### Scenario: Embed worker pending scan uses index
- **GIVEN** the `chunks` table contains pending chunks, including a `created_at` tie group larger than one page
- **WHEN** the embed queue worker executes `GetPendingChunksAllWorkspaces` with a cursor inside that tie group (`WHERE c.embed_status = 'pending' AND (c.created_at, c.id) > ($1, $2)`, ordered by `created_at, id`)
- **THEN** `EXPLAIN` of the query SHALL show `Index Scan using idx_chunks_embed_status_cursor` (verified with `enable_seqscan = off` on small test tables)
- **AND** the plan SHALL have no `Sort` or `Incremental Sort` node

#### Scenario: Migration is reversible without lock
- **WHEN** migration `00035` runs up against a database that has `idx_chunks_embed_status`
- **THEN** `idx_chunks_embed_status_cursor` SHALL exist and `idx_chunks_embed_status` SHALL NOT exist
- **WHEN** migration `00035` runs down immediately after
- **THEN** `idx_chunks_embed_status` SHALL be recreated and `idx_chunks_embed_status_cursor` SHALL be dropped

#### Scenario: Migration is idempotent
- **WHEN** the up statements are applied to a database that already has `idx_chunks_embed_status_cursor` and no `idx_chunks_embed_status`
- **THEN** `CREATE INDEX CONCURRENTLY IF NOT EXISTS` and `DROP INDEX CONCURRENTLY IF EXISTS` SHALL be no-ops (no error)

### Requirement: In-flight dedup set in embed queue
The `embed.Queue` struct SHALL maintain an in-memory set of chunk IDs that are either currently in the channel buffer or being processed by a worker. `Enqueue` SHALL skip chunks already present in the set. `processChunk` SHALL remove the chunk from the set on every exit path (success, soft failure, hard failure, panic) via `defer`.

#### Scenario: Double Enqueue of same chunk produces single channel send
- **GIVEN** a Queue with channel capacity ≥ 2 and no active workers
- **WHEN** `q.Enqueue(id)` is called twice for the same chunk UUID `id` in succession
- **THEN** the channel SHALL contain exactly **1** message
- **AND** `q.pending.Load()` SHALL return `1`

#### Scenario: Different chunk IDs are not deduplicated
- **GIVEN** a Queue with channel capacity ≥ 2 and no active workers
- **WHEN** `q.Enqueue(id1)` then `q.Enqueue(id2)` are called with distinct UUIDs
- **THEN** the channel SHALL contain exactly **2** messages

#### Scenario: processChunk cleans inflight set even on panic
- **GIVEN** a Queue with an embedder that panics on `Embed()`
- **AND** a chunk ID `id` previously added to the in-flight set via Enqueue
- **WHEN** `q.processChunk(ctx, id)` runs and the embedder panics
- **THEN** the panic SHALL propagate (caller's responsibility to recover)
- **AND** after recovery, the chunk SHALL NOT be present in the in-flight set
- **AND** a subsequent `q.Enqueue(id)` SHALL succeed (channel send happens)

#### Scenario: Channel-full Enqueue does not leak inflight entry
- **GIVEN** a Queue with channel capacity = 1, channel already full
- **WHEN** `q.Enqueue(id)` is called with a new chunk UUID `id`
- **THEN** the channel send SHALL hit the default branch (capacity exceeded)
- **AND** `id` SHALL NOT remain in the in-flight set (so a future Enqueue can retry once channel drains)

#### Scenario: Rescan skips chunks already in flight
- **GIVEN** a Queue running with workers blocked on a slow embedder
- **AND** 100 chunks were enqueued from a prior tick, all currently in the channel or being processed
- **WHEN** the pending rescan runs and fetches the same 100 chunk IDs from the database
- **THEN** the channel SHALL receive 0 additional sends for those IDs
- **AND** the in-flight set size SHALL remain 100

#### Scenario: New chunk after processChunk completion is enqueued
- **GIVEN** a Queue where `q.Enqueue(id)` was called and `processChunk(ctx, id)` ran to completion
- **WHEN** `q.Enqueue(id)` is called again with the same chunk ID
- **THEN** the second Enqueue SHALL succeed (channel send happens)
- **AND** the in-flight set SHALL contain `id`

### Requirement: Backpressure check precedes dedup check
The Enqueue method SHALL evaluate the backpressure threshold (`q.pending.Load() >= rejectionThreshold`) BEFORE consulting the in-flight set. A chunk SHALL NOT be added to the in-flight set if it is rejected by backpressure.

#### Scenario: Backpressure rejects without polluting in-flight set
- **GIVEN** a Queue where `q.pending.Load()` returns a value ≥ `rejectionThreshold` (50000)
- **WHEN** `q.Enqueue(chunkID)` is called with a new chunk UUID
- **THEN** the Enqueue SHALL return `false` immediately (backpressure)
- **AND** `chunkID` SHALL NOT be present in the in-flight set
- **AND** the channel SHALL NOT receive any new message

### Requirement: handleRetry preserves in-flight set on successful re-enqueue
The `handleRetry` method SHALL return `bool` indicating whether the chunk was successfully re-enqueued into `q.ch`. The processChunk method SHALL use a conditional defer that calls `inflight.Delete(chunkID)` only when handleRetry returns `false` (or when handleRetry was not called at all). This guarantees the in-flight set accurately reflects channel membership across retry cycles.

#### Scenario: Soft failure with successful retry re-enqueue keeps chunk in-flight
- **GIVEN** a Queue with an embedder that returns a soft (retriable) error
- **AND** retry count for `chunkID` is below `maxRetries`
- **AND** the channel has spare capacity
- **WHEN** `processChunk(ctx, chunkID)` runs and triggers the soft-failure path
- **THEN** `handleRetry` SHALL re-enqueue `chunkID` directly into `q.ch` and return `true`
- **AND** processChunk's conditional defer SHALL NOT delete `chunkID` from the in-flight set
- **AND** after processChunk returns, `chunkID` SHALL still be present in the in-flight set
- **AND** the channel SHALL contain `chunkID` for the next worker to pick up

#### Scenario: Soft failure with channel-full re-enqueue removes chunk from in-flight
- **GIVEN** a Queue with an embedder that returns a soft error
- **AND** retry count for `chunkID` is below `maxRetries`
- **AND** the channel is full (cannot accept the re-enqueue)
- **WHEN** `processChunk(ctx, chunkID)` runs and triggers handleRetry
- **THEN** `handleRetry` SHALL log a warning and return `false`
- **AND** processChunk's conditional defer SHALL delete `chunkID` from the in-flight set
- **AND** the next rescan SHALL be able to re-enqueue this chunk from the database

#### Scenario: Max retries reached marks failed and removes from in-flight
- **GIVEN** a Queue where retry count for `chunkID` has reached `maxRetries`
- **WHEN** `handleRetry(ctx, chunkID, workspaceHash)` is called
- **THEN** `MarkChunkEmbedFailed` SHALL be invoked
- **AND** `handleRetry` SHALL return `false`
- **AND** processChunk's conditional defer SHALL delete `chunkID` from the in-flight set

### Requirement: Rescan pages through pending chunks with a keyset cursor
Each embed-queue rescan (at startup and on every rescan tick) SHALL page through `pending` chunks with a `(created_at, id)` keyset cursor. It SHALL keep enqueuing until a page returns fewer than `scanBatchSize` rows, the channel is full, the context is cancelled, or the query fails. A rescan SHALL NOT stop only because every row in a page was already in flight. The cursor SHALL start at `(time.Time{}, uuid.Nil)` on every rescan and SHALL only advance to the `(created_at, id)` of the last row returned by the query. The failed-chunk scan SHALL run before the pending scan and SHALL keep its existing single-page behaviour.

#### Scenario: One rescan drains more than one batch
- **GIVEN** 2,500 pending chunks in live workspaces, many sharing the same `created_at`, and an empty channel with capacity 10,000
- **WHEN** one rescan runs
- **THEN** all 2,500 chunk IDs SHALL be enqueued exactly once
- **AND** each pending query after the first SHALL use the `(created_at, id)` of the previous page's last row as its cursor

#### Scenario: Exact multiple of the batch size terminates cleanly
- **GIVEN** exactly 2,000 pending chunks and `scanBatchSize` 1,000
- **WHEN** one rescan runs
- **THEN** 2,000 IDs SHALL be enqueued
- **AND** the third pending query SHALL return 0 rows and the scan SHALL stop

#### Scenario: Ties on created_at are neither skipped nor duplicated
- **GIVEN** 2,500 pending chunks inserted in one transaction so they share an identical `created_at`
- **WHEN** `GetPendingChunksAllWorkspaces` is paged with limit 1,000 using the cursor
- **THEN** exactly 2,500 distinct IDs SHALL be returned in `(created_at, id)` order with no duplicates

#### Scenario: Scan stops at channel capacity
- **GIVEN** more pending chunks than free channel slots
- **WHEN** one rescan runs
- **THEN** the scan SHALL stop once the channel is full
- **AND** it SHALL issue a bounded number of queries without spinning

#### Scenario: All rows already in flight
- **GIVEN** every pending chunk is already in the in-flight set
- **WHEN** one rescan runs
- **THEN** the channel SHALL receive no new sends
- **AND** the scan SHALL terminate after `ceil(pending rows / scanBatchSize)` pending queries

#### Scenario: Cancelled context stops the scan
- **WHEN** the context is cancelled while a rescan is paging
- **THEN** no further pending query SHALL be issued

#### Scenario: Failed scan runs first and stays bounded
- **GIVEN** 2,500 `embed_failed` chunks, 20,000 pending chunks and an empty channel
- **WHEN** one rescan runs
- **THEN** every failed chunk from the first failed page (up to 1,000) SHALL be enqueued before any pending chunk
- **AND** `GetFailedChunksAllWorkspaces` SHALL be called once
- **AND** the pending scan SHALL then fill the remaining channel capacity

