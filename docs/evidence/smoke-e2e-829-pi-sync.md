# smoke:e2e for #829

Date: 2027-01-02. Test server on port 3199 with `nanobrain_test`, without an embedding provider. Same scenario on master and on this branch. No screenshots, since this is all HTTP and SQL. The two small fixes after round 2 are covered by integration tests, not by this run.

```
curl -X POST localhost:3199/api/harvest
{"harvested":1,"skipped":4,"errors":0}
```

| Step | master | this branch |
|---|---|---|
| Session grows from 1 to 3 messages, then harvest | 1 message stored | 3 messages stored |
| Search for a word from the new messages | not found | found |
| Search for a subagent run in a nested folder | not found | found |
| Search for a session started in a subfolder of the workspace | not found | found |
| Search for a session outside every workspace | not found | not found |
| Harvest again with no change | 0 harvested | 0 harvested |
| Old text left in storage after the update | not applicable | none |
| Errors in the log | 0 | 0 |
