## Context

Scans run one after another on the watcher's goroutine. Explicit re-extractions run on request goroutines at the same time, under the same shared workspace lease.

## Decisions

1. **Any graph change marks the pass stale, not only `.rb` files.** The pass reads the `contains`, `calls` and `http` edges of the whole workspace. Its class index holds classes of every language and collection, so a Go type can change what a Ruby constant resolves to. Files without graph rows, such as Markdown, do not count.
2. **`rubyCurrent` is set before the pass reads its inputs and removed unless it commits.** A pass that could not read an existing file does not count either; it logs one warning and the next scan repeats it, so a permanently unreadable file or directory keeps the pass running every scan, as before this change. A change during the pass removes it too, and nothing sets it again, so the next scan repeats the pass. Setting it after the commit would lose that change.
3. **Writers mark after their own commit.** A pass that started before the commit may not have seen the rows.
   An explicit re-extraction also marks when it ends: a scan's pass running alongside it may commit last with older inputs.
4. **The Express mount pass does not mark.** The `http` edges it derives reuse the handlers of the routes they come from, so they yield no new reconcile edge. It runs every tick and would otherwise keep the pass stale forever.
5. **The pass applies the whole admission gate:** ignore rules, symlink target, size and binary content. Otherwise the pass would add rows that the next scan deletes, and each deletion would trigger another pass.
6. **`cleanedDirs` keeps only directories the last walk stopped at.** That drops directories that were admitted again, disappeared or are now below another ignored directory, and bounds the memory.
7. **Writers that may add rows below an ignored directory forget it.** The Ruby pass and the edge re-extraction forget each directory they admit. Explicit re-extractions and `reindex-cfg` forget the whole workspace when they finish. The code summarizer stores a summary long after it read the source, so the directory may have been purged meanwhile. It reports each stored summary, and only purged directories that contain its source are forgotten: summaries of indexed files repeat no purge. Checking the ignore rules before the write instead would leave a window between the check and the write, and `ShouldSkipPath` does not see nested ignore files. The other background writers have no gap: embeddings and entities belong to a chunk and go with it, flow documents have `flow://` paths, session documents have URI paths or the path of the session file, which belongs to no collection's source tree, and the symbol backfill runs on the scan goroutine.
8. **`edgeIndex` also holds the middleware edges and the service name.** `BuildFlow` keeps its signature and builds a fresh index.

## Risks / Trade-offs

- Rows changed outside the daemon, for example by `prune-missing`, are not noticed until the next graph change or restart.
- A document that a client writes through the API with a `source_path` below an ignored directory used to disappear at the next scan. It now stays until that directory is purged again.
- When two service names have the same number of files, one is still picked at random, but now once per materialization instead of once per entry. The name is not part of the stored summary.

## Migration / Rollback

None. Both maps live in memory and start empty, so a restart runs every pass and purge once.

## Test Strategy

Integration tests in `internal/watcher/idle_scan_integration_test.go` count row writes and DELETE statements with triggers on `graph_edges`. `internal/flow/index_reuse_test.go` compares every entry and holds the benchmark.
