# smoke:e2e for #822, waiting for a slow LLM

Date: 2027-01-01. Test server on port 3199 with `nanobrain_test`, HyDE on, no `max_latency_ms` set. A stub LLM answers after 1.5 seconds. No screenshots, since this is all HTTP and log text.

```
curl -X POST localhost:3199/api/v1/query -d '{"workspace":"bench-1","query":"how do we back up the database"}'
HTTP/1.1 200
```

| Build | Time | HyDE passage |
|---|---|---|
| v2027.1.103 | 0.84 s | not used, the log says the LLM call failed |
| This branch | 1.68 s | used, no failure in the log |

Unit tests: no failures. Integration tests: the first full run failed in `internal/graph` only, because those tests found an unrelated benchmark server on port 3199. With the port free, that package passes.
