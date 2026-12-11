# Post-commit export race verification

The cleanup test pauses immediately after hashing an old collision-suffix file
and starts a writer whose new document has already committed. Before the fix,
the writer replaced that path during the pause and the test failed with
`new export lost: ... no such file or directory`. After the fix:

```text
--- PASS: TestCleanupDoesNotRemovePostCommitExport (0.68s)
--- PASS: TestCleanupSerializesBackfillAcrossProcesses (1.65s)
--- PASS: TestBackfillWaitsForCleanupLockAndSkipsRetiredSummary (1.33s)
    --- PASS: TestBackfillWaitsForCleanupLockAndSkipsRetiredSummary/retired_false
    --- PASS: TestBackfillWaitsForCleanupLockAndSkipsRetiredSummary/retired_true
```

The cross-process test starts a separate writer while cleanup is paused at the
same hook. With the database advisory lock temporarily removed, it failed with
`cross-process writer bypassed cleanup lock`; restoring the lock made it pass.
The real backfill helper is also tested while the advisory lock is held and after
the queued document is retired. All integration tests use isolated schemas in
`nanobrain_test` and `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1`.

The implementation uses both a per-workspace in-process mutex and the same
transaction-scoped PostgreSQL advisory lock around actual disk writes. The
database lock also coordinates a standalone backfill process with the server.

An isolated server smoke on port 3199 exercised two ownership changes with disk
export enabled. Both reconciliations returned zero errors and status showed two
pending exports; the first cleanup tick removed the writable export and retained
the read-only export with a permission warning and pending count of one. After
permissions were restored, a retry removed the second file, status reported zero
pending, and the run printed `POST-COMMIT SMOKE PASS`. The owned server and fake
provider stopped and the isolated test schema was dropped by an EXIT trap.
The curl commands and directory-listing procedure match `smoke-e2e-783.md`.
Selected responses and listings, with hashes and paths omitted:

```text
case 1 reconciliation: {"harvested":1,"skipped":0,"errors":0}
case 2 reconciliation: {"harvested":1,"skipped":1,"errors":0}
before first tick: {"export_cleanup_pending":2,"export_cleanup_stuck":0,...}
case 1 after first tick: total 0
case 2 after first tick: one 665-byte markdown export; permission denied
after failure: {"export_cleanup_pending":1,"export_cleanup_stuck":0,...}
case 2 after retry: total 0
after retry: {"export_cleanup_pending":0,"export_cleanup_stuck":0,...}
POST-COMMIT SMOKE PASS
```

```text
$ go build ./... && go test -race -short ./...
exit 0
ok github.com/nano-brain/nano-brain/cmd/nano-brain 19.918s
ok github.com/nano-brain/nano-brain/internal/summarize 4.033s

$ NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1 go test -race -tags=integration ./...
exit 0
ok github.com/nano-brain/nano-brain/cmd/nano-brain 32.744s
ok github.com/nano-brain/nano-brain/internal/harvest 35.758s
ok github.com/nano-brain/nano-brain/internal/summarize 20.410s
```
