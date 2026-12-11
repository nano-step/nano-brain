# Test output for #764 (after review round 4)

`go build ./... && go test -race -short -count=1 ./...`

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	20.920s
ok  	github.com/nano-brain/nano-brain/internal/bench	1.541s
ok  	github.com/nano-brain/nano-brain/internal/chunk	1.549s
ok  	github.com/nano-brain/nano-brain/internal/chunker	2.875s
ok  	github.com/nano-brain/nano-brain/internal/clientauth	1.542s
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	1.576s
ok  	github.com/nano-brain/nano-brain/internal/config	2.714s
ok  	github.com/nano-brain/nano-brain/internal/embed	1.659s
ok  	github.com/nano-brain/nano-brain/internal/evalbench	1.634s
ok  	github.com/nano-brain/nano-brain/internal/eventbus	1.764s
ok  	github.com/nano-brain/nano-brain/internal/flow	1.641s
ok  	github.com/nano-brain/nano-brain/internal/graph	8.547s
ok  	github.com/nano-brain/nano-brain/internal/harvest	1.820s
ok  	github.com/nano-brain/nano-brain/internal/health	1.345s
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	1.364s
ok  	github.com/nano-brain/nano-brain/internal/intelligence	1.313s
ok  	github.com/nano-brain/nano-brain/internal/links	1.357s
ok  	github.com/nano-brain/nano-brain/internal/mcp	2.241s
ok  	github.com/nano-brain/nano-brain/internal/migrate	1.545s
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.907s
ok  	github.com/nano-brain/nano-brain/internal/redact	1.397s
ok  	github.com/nano-brain/nano-brain/internal/search	1.424s
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	1.483s
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	1.621s
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	1.384s
ok  	github.com/nano-brain/nano-brain/internal/server	5.985s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	2.905s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	13.222s
ok  	github.com/nano-brain/nano-brain/internal/storage	1.380s
ok  	github.com/nano-brain/nano-brain/internal/summarize	5.334s
ok  	github.com/nano-brain/nano-brain/internal/symbol	8.354s
ok  	github.com/nano-brain/nano-brain/internal/telemetry	1.454s
ok  	github.com/nano-brain/nano-brain/internal/timefilter	1.358s
ok  	github.com/nano-brain/nano-brain/internal/tsparse	3.058s
ok  	github.com/nano-brain/nano-brain/internal/watcher	2.229s
```

`go test -race -tags=integration -count=1 ./...` (database `nanobrain_test`; `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1` so the live-server acceptance tests skip)

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	48.889s
ok  	github.com/nano-brain/nano-brain/internal/bench	1.519s
ok  	github.com/nano-brain/nano-brain/internal/chunk	1.480s
ok  	github.com/nano-brain/nano-brain/internal/chunker	3.971s
ok  	github.com/nano-brain/nano-brain/internal/clientauth	1.510s
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	19.917s
ok  	github.com/nano-brain/nano-brain/internal/config	3.742s
ok  	github.com/nano-brain/nano-brain/internal/embed	3.645s
ok  	github.com/nano-brain/nano-brain/internal/evalbench	1.723s
ok  	github.com/nano-brain/nano-brain/internal/eventbus	1.598s
ok  	github.com/nano-brain/nano-brain/internal/flow	6.283s
ok  	github.com/nano-brain/nano-brain/internal/graph	6.534s
ok  	github.com/nano-brain/nano-brain/internal/harvest	52.140s
ok  	github.com/nano-brain/nano-brain/internal/health	1.310s
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	1.450s
ok  	github.com/nano-brain/nano-brain/internal/intelligence	1.345s
ok  	github.com/nano-brain/nano-brain/internal/links	2.307s
ok  	github.com/nano-brain/nano-brain/internal/mcp	61.079s
ok  	github.com/nano-brain/nano-brain/internal/migrate	1.459s
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.891s
ok  	github.com/nano-brain/nano-brain/internal/redact	1.359s
ok  	github.com/nano-brain/nano-brain/internal/search	8.730s
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	1.515s
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	1.636s
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	1.508s
ok  	github.com/nano-brain/nano-brain/internal/server	10.400s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	29.985s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	16.286s
ok  	github.com/nano-brain/nano-brain/internal/storage	34.144s
ok  	github.com/nano-brain/nano-brain/internal/storage/sqlc	2.595s
ok  	github.com/nano-brain/nano-brain/internal/summarize	19.278s
ok  	github.com/nano-brain/nano-brain/internal/symbol	8.527s
ok  	github.com/nano-brain/nano-brain/internal/telemetry	1.492s
ok  	github.com/nano-brain/nano-brain/internal/testutil	3.424s
ok  	github.com/nano-brain/nano-brain/internal/timefilter	1.382s
ok  	github.com/nano-brain/nano-brain/internal/tsparse	3.735s
ok  	github.com/nano-brain/nano-brain/internal/watcher	30.009s
```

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
