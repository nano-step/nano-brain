# Test output for #764 (after review round 2)

`go build ./... && go test -race -short ./...`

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
ok  	github.com/nano-brain/nano-brain/internal/harvest	1.553s
ok  	github.com/nano-brain/nano-brain/internal/health	(cached)
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	(cached)
ok  	github.com/nano-brain/nano-brain/internal/intelligence	(cached)
ok  	github.com/nano-brain/nano-brain/internal/links	(cached)
ok  	github.com/nano-brain/nano-brain/internal/mcp	(cached)
ok  	github.com/nano-brain/nano-brain/internal/migrate	(cached)
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.397s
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
ok  	github.com/nano-brain/nano-brain/internal/watcher	1.700s
```

`go test -race -tags=integration ./...` (database `nanobrain_test`, isolated schema per test; `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1` so the live-server acceptance tests skip while another task holds :3199)

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	41.613s
ok  	github.com/nano-brain/nano-brain/internal/bench	1.468s
ok  	github.com/nano-brain/nano-brain/internal/chunk	1.452s
ok  	github.com/nano-brain/nano-brain/internal/chunker	2.906s
ok  	github.com/nano-brain/nano-brain/internal/clientauth	1.453s
ok  	github.com/nano-brain/nano-brain/internal/codesummarize	13.215s
ok  	github.com/nano-brain/nano-brain/internal/config	2.635s
ok  	github.com/nano-brain/nano-brain/internal/embed	2.581s
ok  	github.com/nano-brain/nano-brain/internal/evalbench	1.570s
ok  	github.com/nano-brain/nano-brain/internal/eventbus	1.666s
ok  	github.com/nano-brain/nano-brain/internal/flow	5.835s
ok  	github.com/nano-brain/nano-brain/internal/graph	5.800s
ok  	github.com/nano-brain/nano-brain/internal/harvest	41.545s
ok  	github.com/nano-brain/nano-brain/internal/health	1.395s
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	1.514s
ok  	github.com/nano-brain/nano-brain/internal/intelligence	1.399s
ok  	github.com/nano-brain/nano-brain/internal/links	2.324s
ok  	github.com/nano-brain/nano-brain/internal/mcp	56.173s
ok  	github.com/nano-brain/nano-brain/internal/migrate	1.569s
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.662s
ok  	github.com/nano-brain/nano-brain/internal/redact	1.425s
ok  	github.com/nano-brain/nano-brain/internal/search	5.496s
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	1.549s
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	1.660s
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	1.455s
ok  	github.com/nano-brain/nano-brain/internal/server	8.545s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	26.579s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	13.288s
ok  	github.com/nano-brain/nano-brain/internal/storage	30.993s
ok  	github.com/nano-brain/nano-brain/internal/storage/sqlc	2.340s
ok  	github.com/nano-brain/nano-brain/internal/summarize	14.395s
ok  	github.com/nano-brain/nano-brain/internal/symbol	7.745s
ok  	github.com/nano-brain/nano-brain/internal/telemetry	1.552s
ok  	github.com/nano-brain/nano-brain/internal/testutil	4.110s
ok  	github.com/nano-brain/nano-brain/internal/timefilter	1.433s
ok  	github.com/nano-brain/nano-brain/internal/tsparse	2.366s
ok  	github.com/nano-brain/nano-brain/internal/watcher	28.380s
```

## New isolation tests at a5003fb (before the fix)

```
--- FAIL: TestSameFilesystemPathUnicodeNormalization (0.00s)
    claudecode_discovery_test.go:276: sameFilesystemPath("/x/café", "/x/café") = true, want false (identity unavailable, fail closed)
--- FAIL: TestClaudeDiscoveryNestedChildTakesOwnershipFromParent (0.45s)
    claudecode_segmentation_integration_test.go:380: ses_split in alpha: must not contain "childPart"
    claudecode_segmentation_integration_test.go:382: ses_allchild must not be persisted in alpha
--- FAIL: TestClaudeDiscoveryGrowthAcrossBoundaryAndBack (0.41s)
    claudecode_segmentation_integration_test.go:405: ses_live in alpha: must not contain "gA-q2"
    claudecode_segmentation_integration_test.go:405: ses_live in alpha: must not contain "gA-a2"
    claudecode_segmentation_integration_test.go:414: ses_live in alpha: missing "gR-q1"
    claudecode_segmentation_integration_test.go:414: ses_live in alpha: missing "gR-a2"
    claudecode_segmentation_integration_test.go:414: ses_live in alpha: missing "segment break"
    claudecode_segmentation_integration_test.go:414: ses_live in alpha: must not contain "gA-q2"
    claudecode_segmentation_integration_test.go:414: ses_live in alpha: must not contain "gA-a2"
    claudecode_segmentation_integration_test.go:415: ses_live in beta: must not contain "gB-q2"
    claudecode_segmentation_integration_test.go:415: ses_live in beta: must not contain "gB-a2"
--- FAIL: TestClaudeDiscoveryReplacedSummaryDocsLoseTheirDiskExports (0.41s)
    claudecode_segmentation_integration_test.go:463: ses_exp must not be persisted in alpha
FAIL
FAIL	github.com/nano-brain/nano-brain/internal/harvest	1.872s
FAIL
--- FAIL: TestPersist_ThreeSameNamedOwnersOfOneSessionKeepTheirOwnExports (0.41s)
    persist_disk_test.go:273: aaaaaaaaaaaa-twin-1: export = "legacy export", err <nil>; want its own summary
FAIL
FAIL	github.com/nano-brain/nano-brain/internal/summarize	0.970s
FAIL
```
