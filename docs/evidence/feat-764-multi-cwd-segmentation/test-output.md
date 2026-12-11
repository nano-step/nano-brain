# Test output for #764 (after review round 3)

Head: 6c9dcca. `go build ./... && go test -race -short ./...`

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	19.250s
ok  	github.com/nano-brain/nano-brain/internal/bench	(cached)
ok  	github.com/nano-brain/nano-brain/internal/chunk	(cached)
ok  	github.com/nano-brain/nano-brain/internal/chunker	(cached)
ok  	github.com/nano-brain/nano-brain/internal/clientauth	(cached)
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	(cached)
ok  	github.com/nano-brain/nano-brain/internal/config	(cached)
ok  	github.com/nano-brain/nano-brain/internal/embed	(cached)
ok  	github.com/nano-brain/nano-brain/internal/evalbench	(cached)
ok  	github.com/nano-brain/nano-brain/internal/eventbus	(cached)
ok  	github.com/nano-brain/nano-brain/internal/flow	(cached)
ok  	github.com/nano-brain/nano-brain/internal/graph	(cached)
ok  	github.com/nano-brain/nano-brain/internal/harvest	1.828s
ok  	github.com/nano-brain/nano-brain/internal/health	(cached)
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	(cached)
ok  	github.com/nano-brain/nano-brain/internal/intelligence	(cached)
ok  	github.com/nano-brain/nano-brain/internal/links	(cached)
ok  	github.com/nano-brain/nano-brain/internal/mcp	(cached)
ok  	github.com/nano-brain/nano-brain/internal/migrate	(cached)
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.531s
ok  	github.com/nano-brain/nano-brain/internal/redact	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	(cached)
ok  	github.com/nano-brain/nano-brain/internal/storage	(cached)
ok  	github.com/nano-brain/nano-brain/internal/summarize	(cached)
ok  	github.com/nano-brain/nano-brain/internal/symbol	(cached)
ok  	github.com/nano-brain/nano-brain/internal/telemetry	(cached)
ok  	github.com/nano-brain/nano-brain/internal/timefilter	(cached)
ok  	github.com/nano-brain/nano-brain/internal/tsparse	(cached)
ok  	github.com/nano-brain/nano-brain/internal/watcher	(cached)
```

`go test -race -tags=integration ./...` (database `nanobrain_test`, isolated schema per test; `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1` so the live-server acceptance tests skip: :3199 is used by the smoke run and by other tasks)

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	(cached)
ok  	github.com/nano-brain/nano-brain/internal/bench	(cached)
ok  	github.com/nano-brain/nano-brain/internal/chunk	(cached)
ok  	github.com/nano-brain/nano-brain/internal/chunker	(cached)
ok  	github.com/nano-brain/nano-brain/internal/clientauth	(cached)
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	(cached)
ok  	github.com/nano-brain/nano-brain/internal/config	(cached)
ok  	github.com/nano-brain/nano-brain/internal/embed	(cached)
ok  	github.com/nano-brain/nano-brain/internal/evalbench	(cached)
ok  	github.com/nano-brain/nano-brain/internal/eventbus	(cached)
ok  	github.com/nano-brain/nano-brain/internal/flow	(cached)
ok  	github.com/nano-brain/nano-brain/internal/graph	(cached)
ok  	github.com/nano-brain/nano-brain/internal/harvest	(cached)
ok  	github.com/nano-brain/nano-brain/internal/health	(cached)
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	(cached)
ok  	github.com/nano-brain/nano-brain/internal/intelligence	(cached)
ok  	github.com/nano-brain/nano-brain/internal/links	(cached)
ok  	github.com/nano-brain/nano-brain/internal/mcp	(cached)
ok  	github.com/nano-brain/nano-brain/internal/migrate	(cached)
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.387s
ok  	github.com/nano-brain/nano-brain/internal/redact	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	(cached)
ok  	github.com/nano-brain/nano-brain/internal/storage	(cached)
ok  	github.com/nano-brain/nano-brain/internal/storage/sqlc	(cached)
ok  	github.com/nano-brain/nano-brain/internal/summarize	(cached)
ok  	github.com/nano-brain/nano-brain/internal/symbol	(cached)
ok  	github.com/nano-brain/nano-brain/internal/telemetry	(cached)
ok  	github.com/nano-brain/nano-brain/internal/testutil	(cached)
ok  	github.com/nano-brain/nano-brain/internal/timefilter	(cached)
ok  	github.com/nano-brain/nano-brain/internal/tsparse	(cached)
ok  	github.com/nano-brain/nano-brain/internal/watcher	(cached)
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
