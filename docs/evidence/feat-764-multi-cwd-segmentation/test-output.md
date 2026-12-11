# Test output for #764 (after review round 3)

Head: 72e5439. `go build ./... && go test -race -short -count=1 ./...`

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	18.882s
ok  	github.com/nano-brain/nano-brain/internal/bench	1.421s
ok  	github.com/nano-brain/nano-brain/internal/chunk	1.390s
ok  	github.com/nano-brain/nano-brain/internal/chunker	2.814s
ok  	github.com/nano-brain/nano-brain/internal/clientauth	1.420s
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	1.486s
ok  	github.com/nano-brain/nano-brain/internal/config	2.565s
ok  	github.com/nano-brain/nano-brain/internal/embed	1.535s
ok  	github.com/nano-brain/nano-brain/internal/evalbench	1.515s
ok  	github.com/nano-brain/nano-brain/internal/eventbus	1.653s
ok  	github.com/nano-brain/nano-brain/internal/flow	1.588s
ok  	github.com/nano-brain/nano-brain/internal/graph	5.199s
ok  	github.com/nano-brain/nano-brain/internal/harvest	1.692s
ok  	github.com/nano-brain/nano-brain/internal/health	1.390s
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	1.372s
ok  	github.com/nano-brain/nano-brain/internal/intelligence	1.318s
ok  	github.com/nano-brain/nano-brain/internal/links	1.323s
ok  	github.com/nano-brain/nano-brain/internal/mcp	1.917s
ok  	github.com/nano-brain/nano-brain/internal/migrate	1.434s
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.482s
ok  	github.com/nano-brain/nano-brain/internal/redact	1.322s
ok  	github.com/nano-brain/nano-brain/internal/search	1.384s
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	1.465s
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	1.575s
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	1.409s
ok  	github.com/nano-brain/nano-brain/internal/server	3.644s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	2.802s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	10.345s
ok  	github.com/nano-brain/nano-brain/internal/storage	1.375s
ok  	github.com/nano-brain/nano-brain/internal/summarize	2.910s
ok  	github.com/nano-brain/nano-brain/internal/symbol	5.689s
ok  	github.com/nano-brain/nano-brain/internal/telemetry	1.426s
ok  	github.com/nano-brain/nano-brain/internal/timefilter	1.325s
ok  	github.com/nano-brain/nano-brain/internal/tsparse	1.974s
ok  	github.com/nano-brain/nano-brain/internal/watcher	1.835s
```

`go test -race -tags=integration -count=1 ./...` (database `nanobrain_test`, isolated schema per test; `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1` so the live-server acceptance tests skip: :3199 is used by the smoke run and by other tasks)

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	39.187s
ok  	github.com/nano-brain/nano-brain/internal/bench	1.388s
ok  	github.com/nano-brain/nano-brain/internal/chunk	1.366s
ok  	github.com/nano-brain/nano-brain/internal/chunker	2.795s
ok  	github.com/nano-brain/nano-brain/internal/clientauth	1.399s
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	13.041s
ok  	github.com/nano-brain/nano-brain/internal/config	2.551s
ok  	github.com/nano-brain/nano-brain/internal/embed	2.465s
ok  	github.com/nano-brain/nano-brain/internal/evalbench	1.431s
ok  	github.com/nano-brain/nano-brain/internal/eventbus	1.592s
ok  	github.com/nano-brain/nano-brain/internal/flow	5.666s
ok  	github.com/nano-brain/nano-brain/internal/graph	6.009s
ok  	github.com/nano-brain/nano-brain/internal/harvest	43.110s
ok  	github.com/nano-brain/nano-brain/internal/health	1.332s
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	1.379s
ok  	github.com/nano-brain/nano-brain/internal/intelligence	1.333s
ok  	github.com/nano-brain/nano-brain/internal/links	2.121s
ok  	github.com/nano-brain/nano-brain/internal/mcp	51.525s
ok  	github.com/nano-brain/nano-brain/internal/migrate	1.484s
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.893s
ok  	github.com/nano-brain/nano-brain/internal/redact	1.354s
ok  	github.com/nano-brain/nano-brain/internal/search	6.019s
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	1.496s
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	1.606s
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	1.391s
ok  	github.com/nano-brain/nano-brain/internal/server	7.739s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	24.238s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	11.496s
ok  	github.com/nano-brain/nano-brain/internal/storage	28.246s
ok  	github.com/nano-brain/nano-brain/internal/storage/sqlc	2.301s
ok  	github.com/nano-brain/nano-brain/internal/summarize	13.309s
ok  	github.com/nano-brain/nano-brain/internal/symbol	6.619s
ok  	github.com/nano-brain/nano-brain/internal/telemetry	1.477s
ok  	github.com/nano-brain/nano-brain/internal/testutil	3.332s
ok  	github.com/nano-brain/nano-brain/internal/timefilter	1.342s
ok  	github.com/nano-brain/nano-brain/internal/tsparse	2.157s
ok  	github.com/nano-brain/nano-brain/internal/watcher	27.006s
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
