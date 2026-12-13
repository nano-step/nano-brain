# Validation: durable export cleanup

Date: 2026-12-11, after rebasing onto the merged subagent transcript work. Integration tests used `nanobrain_test` isolated schemas and
`NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1`.

```text
$ go build ./... && go test -race -short ./...
exit 0
ok github.com/nano-brain/nano-brain/internal/config (cached)
ok github.com/nano-brain/nano-brain/internal/harvest 2.186s
ok github.com/nano-brain/nano-brain/internal/openapigen 2.700s
ok github.com/nano-brain/nano-brain/internal/server/handlers (cached)
ok github.com/nano-brain/nano-brain/internal/storage (cached)
ok github.com/nano-brain/nano-brain/internal/summarize (cached)

$ go test -race -tags=integration ./...
exit 0
ok github.com/nano-brain/nano-brain/internal/config (cached)
ok github.com/nano-brain/nano-brain/internal/harvest 44.073s
ok github.com/nano-brain/nano-brain/internal/server/handlers (cached)
ok github.com/nano-brain/nano-brain/internal/storage (cached)
ok github.com/nano-brain/nano-brain/internal/summarize (cached)

$ go test -race -tags=integration ./internal/harvest -run '^TestExportCleanupQueueRollsBackWithReconciliation$' -count=1
ok github.com/nano-brain/nano-brain/internal/harvest 2.580s

$ go test -tags=integration ./internal/storage -run '^TestExportCleanupMigrationUpDownUp$' -v -count=1
goose: successfully migrated database to version: 34
goose: successfully migrated database to version: 34
migration versions: up 34, down 33, up 34
--- PASS: TestExportCleanupMigrationUpDownUp (1.04s)
PASS
ok github.com/nano-brain/nano-brain/internal/storage 1.585s
```

The migration test starts from an isolated schema migrated through version 33,
applies version 34, rolls it down, and applies it again. See the sibling smoke
evidence for a running-server ownership change and permission failure.
