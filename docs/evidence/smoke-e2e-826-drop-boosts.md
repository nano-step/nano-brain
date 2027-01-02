# smoke:e2e for #826, upgrade and downgrade

Date: 2027-01-02. Test server on port 3199 with `nanobrain_test`, in its own schema, without an embedding provider. No screenshots, since this is all HTTP, SQL and log text.

```
curl -X POST localhost:3199/api/v1/graph/pagerank/compute -d '{"workspace":"PLACEHOLDER_HASH"}'
HTTP/1.1 404
```

| Step | Result |
|---|---|
| v2027.1.201 indexes one file | version 36, 7 entity rows, 4 chunks |
| This branch starts on that database | version 37, tables and function gone, 4 chunks |
| Config sets `pagerank_enabled: true` and `entity_boost_factor: 0.9` | one warning each, the server starts |
| This branch indexes a new file | found by search |
| v2027.1.201 starts again on version 37 | starts, indexes a new file, search works |
| Same queries on both builds | same order and scores for the same files |
