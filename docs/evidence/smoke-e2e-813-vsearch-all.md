# smoke:e2e for #813, vsearch in all workspaces

Date: 2026-12-31. Port 3199, isolated schema in `nanobrain_test`. Every request asked for 20 results with workspace `all`.

```
curl -s -X POST http://localhost:3199/api/v1/vsearch -H 'content-type: application/json' -d '{"workspace":"all","query":"payment refund flow","max_results":20}'
```

| Request | Rows, before (60 documents in two workspaces) | Rows, after (30 documents in one workspace) |
|---|---|---|
| `/api/v1/vsearch` | 0 | 20 |
| `/api/v1/query` | 20 | 20 |
| `memory_vsearch`, with and without tags | 20 | 20 |

The two runs used different data. Results from two workspaces at once are covered by `TestSearchQueries_AllWorkspaces`.
