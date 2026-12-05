## Why

Documents whose files were deleted from disk stay in the index forever (issue
#768 — in one real workspace 58% of the `code` collection, 51,142 of 88,579
documents, belonged to deleted directories). Two lifecycle gaps cause it:

1. `handleFSEvent` on Remove/Rename looked up one document by exact
   `source_path`. A removed directory matches nothing, and the dropped subtree
   watches mean per-file events never arrive either — nothing is deleted.
   Synthetic symbol documents (`<file>?symbol=…`) match neither the exact
   lookup nor a `<path>/` prefix, so they orphan even for single-file deletes.
2. `scanCollection` only walks what exists; files deleted while the server
   was stopped are never reconciled.

## What Changes

- **Event-driven cleanup** (`cleanupDeletedPath`, replacing
  `cleanupDeletedDocument`): on Remove/Rename delete the exact document, its
  `<path>?…` synthetic symbol documents, and everything under `<path>/`, plus
  graph rows for the file and the directory prefix. Uses `starts_with`
  (literal prefix) instead of LIKE, fixing an over-match of paths containing
  `_`/`%` in the existing `cleanupPathPrefix` too.
- **Scan-time sweep** (`sweepMissingDocuments`): after a complete, error-free
  walk, delete documents whose backing file verifiably does not exist
  (`os.Stat` → ENOENT), in batches, with graph rows and file-cache entries.
  The sweep is disabled when the walk errored or the collection root is
  missing/unmounted — an unavailable volume must never wipe the index.
- **CLI** `nano-brain prune-missing --workspace <hash|name|prefix> [--dry-run]`
  for one-off reconciliation of already-corrupted indexes, reporting counts
  per top-level directory.
- **#584 test update**: stale symbol docs of genuinely missing files are now
  swept instead of kept. This is self-healing where the old behavior was not:
  a returning file has no document, so the hash fast path cannot skip it and
  the scan re-indexes it fully. The #584 protection survives where it
  mattered — walk errors (unreadable subtrees) disable the sweep.

## Capabilities

### Modified Capabilities

- `watcher`: document lifecycle now removes index entries for deleted files
  and directories, both event-driven and at scan time, with hard safety gates.

## Impact

- **Files**: `internal/watcher/watcher.go`, `cmd/nano-brain/cmd_prune_missing.go`,
  tests; `main.go`/`ops.go`/`ops_usage_test.go` dispatch sync.
- **Data**: deletes only rows proven stale (ENOENT). No migration.
- **Breaking**: no. Behavior change is limited to deleting documents that
  should never have survived.
