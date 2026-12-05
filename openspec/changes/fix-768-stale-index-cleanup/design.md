## Design decisions

**os.Stat is the only truth for deletion.** A document is removed only when
its file — or the file portion before `?` for synthetic docs — returns ENOENT.
Permission errors, transient I/O failures, and missing roots keep everything.
This makes the scan sweep independent of walk bookkeeping: `seen` is purely a
stat-skipping optimization.

**The sweep never runs after an incomplete walk.** Any walk callback error
(unreadable subtree), a walk-level error (ctx cancel), or a missing/unstattable
collection root disables it. An unmounted volume looks exactly like "all files
deleted" — the guard is the difference between reconciliation and data loss,
mirroring `walkCollectionFiles` in reindex.go.

**Event cleanup cannot know file-vs-directory**, so it covers all three
source_path shapes at once: `= path`, `starts_with(path||'?')` (symbol docs),
`starts_with(path||'/')` (subtree). `starts_with` is a literal prefix match —
the pre-existing LIKE matched `_`/`%` as wildcards, so an ignored directory
`my_dir` would also delete `myXdir`; fixed in both the new and existing code.

**Self-healing beats preservation for missing files.** #584 kept stale symbol
docs because the hash fast path never re-extracted a returning file. Once the
sweep removes the file document itself, a returning file is a cache miss and
gets re-indexed wholesale — so the keep behavior is both unnecessary and
wrong (it permanently crowds search with dead-file symbols).

**Raw SQL on `w.db`, not the querier interface**, matching the existing
precedent (`cleanupPathPrefix`, `deleteGraphRowsForFile`); mock-querier unit
tests keep the exact-doc fallback path. No sqlc regeneration needed.

**Batched deletes (1000/batch)** because the real-world case that motivated
#768 was ~51k stale documents in one collection.

## Known boundary

Exact collection-root removal deletes absolute-form graph rows but misses
workspace-relative-form rows (a `./` relative prefix matches nothing); this is
conservative (never over-deletes another collection's rows) and matches
pre-existing `cleanupPathPrefix` semantics. Scan sweep is disabled for missing
roots by design, so whole-root removal relies on the fsnotify event arriving.
