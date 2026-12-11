# Test output for #764 (after review round 5: export queue removed)

`go build ./... && go test -race -short -count=1 ./...` (35 packages ok)

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	19.605s
ok  	github.com/nano-brain/nano-brain/internal/bench	1.391s
ok  	github.com/nano-brain/nano-brain/internal/chunk	1.382s
ok  	github.com/nano-brain/nano-brain/internal/chunker	2.860s
ok  	github.com/nano-brain/nano-brain/internal/clientauth	1.401s
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	1.459s
ok  	github.com/nano-brain/nano-brain/internal/config	2.621s
ok  	github.com/nano-brain/nano-brain/internal/embed	1.522s
ok  	github.com/nano-brain/nano-brain/internal/evalbench	1.496s
ok  	github.com/nano-brain/nano-brain/internal/eventbus	1.613s
ok  	github.com/nano-brain/nano-brain/internal/flow	1.590s
ok  	github.com/nano-brain/nano-brain/internal/graph	5.719s
ok  	github.com/nano-brain/nano-brain/internal/harvest	1.705s
ok  	github.com/nano-brain/nano-brain/internal/health	1.332s
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	1.432s
ok  	github.com/nano-brain/nano-brain/internal/intelligence	1.327s
ok  	github.com/nano-brain/nano-brain/internal/links	1.338s
ok  	github.com/nano-brain/nano-brain/internal/mcp	1.909s
ok  	github.com/nano-brain/nano-brain/internal/migrate	1.454s
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.582s
ok  	github.com/nano-brain/nano-brain/internal/redact	1.401s
ok  	github.com/nano-brain/nano-brain/internal/search	1.376s
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	1.480s
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	2.442s
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	1.367s
ok  	github.com/nano-brain/nano-brain/internal/server	4.115s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	3.043s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	14.566s
ok  	github.com/nano-brain/nano-brain/internal/storage	1.374s
ok  	github.com/nano-brain/nano-brain/internal/summarize	3.359s
ok  	github.com/nano-brain/nano-brain/internal/symbol	6.559s
ok  	github.com/nano-brain/nano-brain/internal/telemetry	1.481s
ok  	github.com/nano-brain/nano-brain/internal/timefilter	1.366s
ok  	github.com/nano-brain/nano-brain/internal/tsparse	2.004s
ok  	github.com/nano-brain/nano-brain/internal/watcher	2.062s
```

`go test -race -tags=integration -count=1 ./...` (37 packages ok; database `nanobrain_test`; `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1` so the live-server acceptance tests skip)

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	68.934s
ok  	github.com/nano-brain/nano-brain/internal/bench	1.436s
ok  	github.com/nano-brain/nano-brain/internal/chunk	1.403s
ok  	github.com/nano-brain/nano-brain/internal/chunker	3.602s
ok  	github.com/nano-brain/nano-brain/internal/clientauth	1.450s
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	21.928s
ok  	github.com/nano-brain/nano-brain/internal/config	3.233s
ok  	github.com/nano-brain/nano-brain/internal/embed	3.407s
ok  	github.com/nano-brain/nano-brain/internal/evalbench	1.610s
ok  	github.com/nano-brain/nano-brain/internal/eventbus	1.625s
ok  	github.com/nano-brain/nano-brain/internal/flow	9.120s
ok  	github.com/nano-brain/nano-brain/internal/graph	9.004s
ok  	github.com/nano-brain/nano-brain/internal/harvest	92.915s
ok  	github.com/nano-brain/nano-brain/internal/health	1.348s
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	1.626s
ok  	github.com/nano-brain/nano-brain/internal/intelligence	1.373s
ok  	github.com/nano-brain/nano-brain/internal/links	4.285s
ok  	github.com/nano-brain/nano-brain/internal/mcp	105.038s
ok  	github.com/nano-brain/nano-brain/internal/migrate	2.079s
ok  	github.com/nano-brain/nano-brain/internal/openapigen	4.271s
ok  	github.com/nano-brain/nano-brain/internal/redact	1.488s
ok  	github.com/nano-brain/nano-brain/internal/search	8.934s
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	1.647s
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	1.778s
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	1.512s
ok  	github.com/nano-brain/nano-brain/internal/server	10.606s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	57.712s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	15.370s
ok  	github.com/nano-brain/nano-brain/internal/storage	71.502s
ok  	github.com/nano-brain/nano-brain/internal/storage/sqlc	2.870s
ok  	github.com/nano-brain/nano-brain/internal/summarize	25.174s
ok  	github.com/nano-brain/nano-brain/internal/symbol	8.348s
ok  	github.com/nano-brain/nano-brain/internal/telemetry	1.570s
ok  	github.com/nano-brain/nano-brain/internal/testutil	3.973s
ok  	github.com/nano-brain/nano-brain/internal/timefilter	1.347s
ok  	github.com/nano-brain/nano-brain/internal/tsparse	3.212s
ok  	github.com/nano-brain/nano-brain/internal/watcher	65.107s
```

## Round 5: export removal tests (queue removed; best effort after the commit)

```
--- PASS: TestSummarizedReconciliationIsAtomic (0.68s)
--- PASS: TestObsoleteExportThatCannotBeRemovedWarnsAndHarvestSucceeds (0.47s)
--- PASS: TestSummaryWithNulDoesNotBlockTheReconciliation (0.41s)
ok  	github.com/nano-brain/nano-brain/internal/harvest	3.222s
--- PASS: TestRemoveSummaryExports_OnlyIdenticalFilesInTheOwnFolder (0.00s)
--- PASS: TestRemoveSummaryFromDisk (0.58s)
    --- PASS: TestRemoveSummaryFromDisk/removes_the_export (0.00s)
    --- PASS: TestRemoveSummaryFromDisk/a_failed_removal_warns_with_the_path,_owner_and_reason (0.00s)
    --- PASS: TestRemoveSummaryFromDisk/disk_export_disabled_keeps_the_file_and_warns (0.00s)
ok  	github.com/nano-brain/nano-brain/internal/summarize	2.234s
```

`git diff origin/master --stat -- migrations/` prints nothing (migration 00034 is gone, master stays at 00033).

## Round 4: NUL in a provider summary, without the sanitize line (before)

```
--- FAIL: TestSummaryWithNulDoesNotBlockTheReconciliation (0.44s)
    claudecode_summary_atomic_integration_test.go:208: errors = 1, want 0
FAIL
FAIL	github.com/nano-brain/nano-brain/internal/harvest	1.132s
FAIL
```

## Round 4: summarized-mode atomicity, run against cba18c9 (before the fix)

```
--- FAIL: TestSummarizedReconciliationIsAtomic (0.36s)
    claudecode_summary_atomic_integration_test.go:136: ses_atomic: the parent's previous summary must be untouched when the child's write fails
FAIL
FAIL	github.com/nano-brain/nano-brain/internal/harvest	0.962s
FAIL
```

## Round 4: NFC/NFD test on Linux (golang:1.26 container)

With the original spelling carried through (current code): `--- PASS: TestCwdAttributorNFCAndNFDDirectoriesAreDistinct`.
With the spelling normalized to NFC before the identity check (mutation), and the missing-path assertion removed so only the existing-directory direction remains:

```
claudecode_segments_test.go:195: existing, distinct NFD directory attributed to NFC workspace: owner = "W", want none
--- FAIL: TestCwdAttributorNFCAndNFDDirectoriesAreDistinct
```

## New tests, run against 909fcc1 (before the fixes)

Linux (golang:1.26 container, ext4-like overlay; macOS folds NFC/NFD so that test skips there):

```
--- PASS: TestSameFilesystemPath_NormalizesLexicalAndSymlinkPaths (0.00s)
--- PASS: TestEncodeClaudeProjectsDirNFCNFDEquivalence (0.00s)
--- PASS: TestEncodeClaudeProjectsDirLongPathNFCNFDEquivalence (0.00s)
--- PASS: TestSameFilesystemPathUnicodeNormalization (0.00s)
    claudecode_discovery_test.go:285: filesystem is case-sensitive (stat /tmp/TestSameFilesystemPathCaseVariantSpellingsOnDisk2331269757/001/work space: no such file or directory): case-variant collision cannot occur here
--- SKIP: TestSameFilesystemPathCaseVariantSpellingsOnDisk (0.00s)
--- PASS: TestSameFilesystemPathUnicodeNormalizationOnDisk (0.00s)
--- PASS: TestSameFilesystemPathRejectsRelativeAgainstDaemonCwd (0.00s)
    claudecode_segments_test.go:173: filesystem keeps NFC and NFD spellings apart; see TestCwdAttributorNFCAndNFDDirectoriesAreDistinct
--- SKIP: TestCwdAttributorUnicodeSpellingsOfOneDirectory (0.00s)
    claudecode_segments_test.go:191: missing NFD cwd attributed to NFC workspace: owner = "W", want none
--- FAIL: TestCwdAttributorNFCAndNFDDirectoriesAreDistinct (0.00s)
FAIL
FAIL	github.com/nano-brain/nano-brain/internal/harvest	0.008s
FAIL
```

macOS, integration (the removal-queue table does not exist before; the legacy test passes before and after by design, it documents item 1):

```
--- FAIL: TestClaudeDiscoveryReplacedSummaryDocsLoseTheirDiskExports (0.70s)
    claudecode_segmentation_integration_test.go:464: ERROR: relation "pending_export_removals" does not exist (SQLSTATE 42P01)
--- FAIL: TestClaudeDiscoveryFailedWriteLeavesPreviousStateIntact (0.90s)
    claudecode_segmentation_integration_test.go:531: ses_split: the parent's previous document must be untouched while the child's write fails
--- FAIL: TestClaudeDiscoveryRewriteWithSameShapeIsRevised (0.81s)
    claudecode_segmentation_integration_test.go:579: ses_rw in alpha: missing "edit-q0"
    claudecode_segmentation_integration_test.go:579: ses_rw in alpha: must not contain "orig"
    claudecode_segmentation_integration_test.go:580: ses_rw in beta: missing "bTwo-q1"
    claudecode_segmentation_integration_test.go:580: ses_rw in beta: must not contain "bOne"
--- FAIL: TestClaudeDiscoveryRevisedDocumentKeepsItsID (0.62s)
    claudecode_segmentation_integration_test.go:637: id kept = false, content revised = true; want both true
FAIL
FAIL	github.com/nano-brain/nano-brain/internal/harvest	4.148s
FAIL
```

New summarize tests (`TestDrainPendingExportRemovals`, `TestRemoveSummaryExports_OnlyIdenticalFilesInTheOwnFolder`, `TestSaveReplacesSummaryInPlaceAndDropsOldChunks`) exercise APIs that did not exist at 909fcc1, so they cannot be run against it; they pass now (`ok internal/summarize`).

## Linux run of the Unicode tests after the fix (golang:1.26 container)

```
--- PASS: TestSameFilesystemPathUnicodeNormalization
--- PASS: TestSameFilesystemPathUnicodeNormalizationOnDisk
--- SKIP: TestCwdAttributorUnicodeSpellingsOfOneDirectory (filesystem keeps NFC and NFD spellings apart)
--- PASS: TestCwdAttributorNFCAndNFDDirectoriesAreDistinct
ok  	github.com/nano-brain/nano-brain/internal/harvest
```

## Export-queue tests, run against 7e0cfa2 (before the Devin round-3 fixes)

```
--- FAIL: TestClaudeDiscoveryRevisedDocumentKeepsItsID (0.38s)
    claudecode_segmentation_integration_test.go:640: queued removals = 0, want the replaced raw document's export queued once
--- FAIL: TestClaudeDiscoveryInterruptedRevisionStillQueuesTheOldExport (0.40s)
    claudecode_segmentation_integration_test.go:669: queued removals for the parent = 0, want 1 although retirement never ran
FAIL
FAIL	github.com/nano-brain/nano-brain/internal/harvest	1.283s
FAIL
```
