# Test output for #764

`go build ./... && go test -race -short ./...`

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	19.167s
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
ok  	github.com/nano-brain/nano-brain/internal/harvest	1.761s
ok  	github.com/nano-brain/nano-brain/internal/health	(cached)
ok  	github.com/nano-brain/nano-brain/internal/health/doctor	(cached)
ok  	github.com/nano-brain/nano-brain/internal/intelligence	(cached)
ok  	github.com/nano-brain/nano-brain/internal/links	(cached)
ok  	github.com/nano-brain/nano-brain/internal/mcp	(cached)
ok  	github.com/nano-brain/nano-brain/internal/migrate	(cached)
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.553s
ok  	github.com/nano-brain/nano-brain/internal/redact	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server	3.703s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	2.795s
ok  	github.com/nano-brain/nano-brain/internal/server/middleware	(cached)
ok  	github.com/nano-brain/nano-brain/internal/storage	(cached)
ok  	github.com/nano-brain/nano-brain/internal/summarize	(cached)
ok  	github.com/nano-brain/nano-brain/internal/symbol	(cached)
ok  	github.com/nano-brain/nano-brain/internal/telemetry	(cached)
ok  	github.com/nano-brain/nano-brain/internal/timefilter	(cached)
ok  	github.com/nano-brain/nano-brain/internal/tsparse	(cached)
ok  	github.com/nano-brain/nano-brain/internal/watcher	(cached)
```

`go test -race -tags=integration ./...` (database `nanobrain_test`, isolated schema per test)

```
ok  	github.com/nano-brain/nano-brain/cmd/nano-brain	35.758s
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
ok  	github.com/nano-brain/nano-brain/internal/openapigen	2.762s
ok  	github.com/nano-brain/nano-brain/internal/redact	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/hyde	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/preprocess	(cached)
ok  	github.com/nano-brain/nano-brain/internal/search/reranking	(cached)
ok  	github.com/nano-brain/nano-brain/internal/server	5.833s
ok  	github.com/nano-brain/nano-brain/internal/server/handlers	17.832s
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
