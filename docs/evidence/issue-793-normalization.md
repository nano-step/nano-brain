# Migration 00030: reader availability and backfill cost (#793)

The migration now joins a primary-keyed, analyzed map of surviving documents
instead of checking an unindexed correlated subquery for each row. It copies
data and builds the GIN and HNSW indexes before switching table names. The
fix belongs in 00030 because a later migration cannot unblock an upgrade
stuck in 00030. Databases already at v30 or later do not replay it.

## PostgreSQL measurements

PostgreSQL 17.10, isolated `nanobrain_test` schema, `work_mem = 4MB`.
The old lookup on 674,000 UUID pairs showed `SubPlan 1` with an inner
sequential scan in EXPLAIN. We did not run that plan to completion.

Migration 00030 Up SQL took 14.159 seconds on a synthetic v29 fixture
with 674,000 documents and 1,000 distinct contents. All 674,000 documents
were visible through the view, with 67,400 predecessor links and 606,600
null links. There were zero mismatches in IDs, paths, contents or links.
The benchmark used ordinary indexes instead of concurrent ones for the
v1-29 setup only, ran 00030 unchanged, then rolled back. This is not a
timing estimate for a 21 GB database with real embeddings on PostgreSQL 16.

## Regression checks

`go test -race -count=1 -tags=integration ./internal/storage -run '^TestMigration00030'`
uses isolated schemas. A second connection could read all six source
tables after the bulk inserts, while each attempt to acquire a writer
lock returned SQLSTATE 55P03. Goose tests covered surviving and filtered
predecessors, normalized data and storage size. The pool test checked
that unrelated notices and notice details are not logged.

`go build ./...`, `go vet ./internal/storage/...`, `sqlc compile`, `sqlc diff`
and both uncached race suites passed (35 short, 37 integration packages).
Independent static review found no blocking migration or test issues.

## Upgrade considerations

Use a maintenance window for writes. The migration blocks writers before
reading source rows. Existing long transactions can delay the exclusive
lock at cutover, and new reads can queue behind it. Leave disk space for
both schemas, indexes and temporary sorts. Server logs show `00030:`
phase notices. No database-wide memory settings are changed.
