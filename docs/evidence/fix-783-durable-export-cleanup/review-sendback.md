# Independent review send-back verification

Both findings reproduced before the fix: `TestCleanupPreservesOtherLiveSessionWithSameExport`
failed in all four exact/folder and normal/subagent cases with `live export removed`;
`TestCleanupFindsExportAfterWorkspaceRename` failed with `queued=0`.

After the fix, real-file integration tests passed:

```text
--- PASS: TestCleanupPreservesOtherLiveSessionWithSameExport
    --- PASS: TestCleanupPreservesOtherLiveSessionWithSameExport/exact
    --- PASS: TestCleanupPreservesOtherLiveSessionWithSameExport/folder
    --- PASS: TestCleanupPreservesOtherLiveSessionWithSameExport/subagent
    --- PASS: TestCleanupPreservesOtherLiveSessionWithSameExport/subagent-folder
--- PASS: TestCleanupWaitsForWorkspaceSummaryTransaction
--- PASS: TestCleanupFindsExportAfterWorkspaceRename
--- PASS: TestCleanupDefersUnreadableRenamedFolder
--- PASS: TestCleanupDefersAmbiguousWorkspaceHashPrefix
--- PASS: TestCleanupFindsSymlinkedRenamedFolder
--- PASS: TestRenamedWorkspaceObsoleteExportIsQueuedAndRemoved
PASS
```

The unit test `TestUnknownEntryTypeChecksDirectoryInfo` also verifies that a
directory is considered when a filesystem does not report its entry type.

`go build ./... && go test -race -short ./...` exited 0. The full
`go test -race -tags=integration ./...` exited 0 with the test database and
`NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1`; harvest and summarize reported
`ok` in 31.798s and 15.098s respectively. Migration 00034 was not changed; the
previous isolated Up → Down → Up evidence remains in `validation.md`.

After rebasing onto the reset fix, both full commands exited 0 again. The
integration output included `ok` for harvest (54.816s), handlers (28.978s),
storage (31.277s), summarize (26.212s), and watcher (45.216s). The isolated
post-rebase reset smoke is recorded in `smoke-e2e-sendback.md`.

The decision is conservative option (b): any current document with matching
content protects the file, except the file's own watcher index row, so a shared
or ambiguous path remains queued and warns instead of risking deletion. The accompanying smoke is recorded in
`smoke-e2e-sendback.md`.

Devin subsequently found that a file's own watcher index could block removal.
`TestCleanupIgnoresOnlyTheExportsOwnIndexRow` passed for both a file-only index
and a separate live session reference. After that fix, both full race commands
exited 0 again: integration reported `ok` for harvest (36.134s) and summarize
(19.999s); the focused real-server index smoke also passed.
