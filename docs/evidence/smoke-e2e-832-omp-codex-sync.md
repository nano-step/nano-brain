# smoke:e2e for #832

Date: 2027-01-02. Test server on port 3199 with `nanobrain_test`, without an embedding provider, using made-up sessions. No screenshots, since this is all HTTP and SQL.

```
curl -X POST localhost:3199/api/harvest
{"harvested":4,"skipped":1,"errors":0}
```

| Step | Result |
|---|---|
| First harvest: one omp and one Codex session, each with a subagent | 4 stored |
| Both sessions grow, harvest again | 2 updated, search finds the new messages |
| Harvest again with no change | 0 harvested |
| Subagent sessions | tagged with their parent session |
| Long tool output with Vietnamese text | start and end kept |
| Encrypted Codex message | stored as `[encrypted]` |
| Copied parent history, developer messages, injected `AGENTS.md` | not stored |
| Codex session outside every workspace | not stored |
| Errors and warnings in the log | 0 |
