# smoke:e2e for #811, workspace vector recall

Date: 2026-12-31. Old binary built from `origin/master`, new binary from this branch. Both ran on port 3199 against an isolated schema in `nanobrain_test`, with `nomic-embed-text` on local Ollama. The connection turned off sorts and sequential scans so Postgres used the HNSW index on this little data.

## Crowded workspace

One workspace got 200 documents about payment refunds, the other 25 about gardening. The searches ask the gardening workspace about refunds, so the other workspace holds all the nearest vectors.

```
curl -s -X POST http://localhost:3199/api/v1/vsearch -H 'content-type: application/json' -d '{"workspace":"PLACEHOLDER_HASH","query":"payment refund flow","max_results":20}'
curl -s -X POST http://localhost:3199/api/v1/query -H 'content-type: application/json' -d '{"workspace":"PLACEHOLDER_HASH","query":"payment refund flow","max_results":20}'
curl -s -X POST http://localhost:3199/mcp -H 'content-type: application/json' -H 'accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_vsearch","arguments":{"workspace":"PLACEHOLDER_HASH","query":"payment refund flow","max_results":20}}}'
```

| Request | Rows, old | Rows, new |
|---|---|---|
| `/api/v1/vsearch`, gardening workspace | 0 | 20 |
| `/api/v1/query`, gardening workspace | 0 | 20 |
| `memory_vsearch`, gardening workspace | 0 | 20 |
| `/api/v1/vsearch`, refund workspace | 20 | 20 |

Scores came back in descending order, and the new server logged no warnings or errors.

## All workspaces

Second run on a fresh schema with 60 documents in two workspaces, same query with `"workspace":"all"`.

| Request | Rows, old | Rows, new |
|---|---|---|
| `/api/v1/query` | 20 | 20 |
| `memory_vsearch`, with and without tags | 20 | 20 |
| `/api/v1/vsearch` | 0 | 0 |

The last row is an older gap: the HTTP handler has no case for `all`. This change doesn't touch it.
