# Migration 30 (#793)

## Actions Taken

Checked the copy order, writer locks, predecessor lookup, schema names
and pgx notice handler against the measured upgrade.

## Files Changed

Migration 00030, the storage pool and corresponding unit and integration tests.

## Findings Summary

The previous lookup used an unindexed subplan. The keyed left join
kept all 67,400 valid references in the synthetic test. The six source
tables allowed concurrent reads in the integration test.

## Resolution Status

No unresolved blockers. Writes pause during migration. The benchmark
does not predict the duration of building a populated vector index.
