## Self-Review: fix/775-express-backfill-followups
Date: 2026-12-11
Reviewer: implementing agent (self-review ladder only; the independent review gate is the PR review)

## Actions Taken
- Re-read the full diff against each #775 item; checked every new identifier has a caller in the diff (`beginExpressBackfill`, `finishExpressBackfill`, `maxReextractFailureSample`, `FailedCount`, the `quiet` and `edgesCurrent` values).
- Mutation-checked each new test by undoing its change (SQL filter, version record, quiet flag, in-flight flag, unwatch delete); each test failed, then the change was restored.
- Ran the validation ladder: build, `-race -short`, `-race -tags=integration` on `nanobrain_test`, and the smoke on :3199.
- Grepped the diff for private workspace names and paths.

## Files Changed
- internal/watcher/express_mounts.go
- internal/watcher/watcher.go
- internal/storage/queries/graph.sql
- internal/storage/sqlc/graph.sql.go (regenerated with sqlc v1.31.1)
- internal/watcher/express_backfill_test.go
- internal/watcher/express_mounts_769_integration_test.go
- docs/evidence/fix-775-express-backfill-followups/
- docs/evidence/smoke-e2e-775-express-backfill-followups.md

## Findings Summary
- Critical: 0, Major: 0, Minor: 2 (plus two review findings fixed in the follow-up commit: aliased flag on an edge also served directly, and oversized files counted as current)
- Minor: the full re-extraction pass no longer logs the per-file "graph edges extracted" info line, only the failure summary.
- Minor: the backoff clock now starts when a failed run finishes instead of when it starts, so a long run is not retried immediately.

## Independent review follow-up
- Major: non-UTF8 route file counted as complete (processFile now reports false) - fixed, test TestExpressMountScanWithNonUTF8RouteFileStillUpgrades.
- Major: swallowed graph cleanup errors counted as complete (cleanupIgnoredDocument, cleanupPathPrefix, sweepMissingDocuments and sweepOrphanGraphRows now report failure) - fixed, fault-injection test TestExpressMountScanDoesNotRecordVersionAfterGraphCleanupFailure.
- Minor: finishExpressBackfill is deferred so a recovered panic releases the guard - fixed, TestExpressMountBackfillReleasesGuardAfterPanic.
- Minor: backoff cleared when the last collection is unwatched and on workspace reset - fixed, TestExpressBackfillStateClearedOnLastCollectionUnwatchAndReset and a race test.

## Second independent review follow-up
- Major: symlink resolving to an ignored target discarded the cleanup result - fixed (processFile returns it), test TestExpressMountScanDoesNotRecordVersionAfterSymlinkCleanupFailure.
- Major: reset deleted the in-flight guard - fixed: reset cancels the running run, keeps the marker until it exits, so a reset run cannot record the version. Tests TestExpressBackfillResetKeepsGuardUntilRunningRunExits and TestExpressMountResetDuringBackfillNeverRecordsVersion.
- Minor: non-UTF8 policy - chosen (b), graph and documents both keep the last good state and the backfill stays incomplete; test TestExpressMountNonUTF8RouteFileKeepsDocumentAndGraphRows checks both stores.

## Third independent review follow-up
- Major: the marker write raced reset - fixed: ResetWorkspaceState runs before the handler deletes data, cancels and drains the run (bounded by expressDrainTimeout), then removes the marker; the marker write is uncancellable so it either did not start or finished before the drain returns. Tests TestExpressMountResetRemovesMarkerWrittenByRacingRun (run paused between the cancel check and the write; fails without the marker removal) and TestExpressBackfillResetDrainIsBounded.

## Fourth review follow-up
- The uncancellable marker INSERT and DELETE now carry a 10s deadline (expressWriteTimeout) on top of WithoutCancel; a timed out write logs and records nothing. Test TestExpressMountMarkerWritesAreBoundedWhenDatabaseBlocks holds LOCK TABLE graph_edges from a second transaction; without the deadline it hangs past 10s and fails. The residual of a stalled write landing after a reset is tracked in #782.

## Resolution Status
Both minor items are intended behaviour changes and are listed in the PR description. No open critical or major findings.
