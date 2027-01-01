# smoke:e2e for #820, removed config keys and the database variable order

Date: 2027-01-01. Test server on port 3199 with `nanobrain_test`. The config file set `embedding.dimension: 1024` and `intelligence.api_key` to a marker value. No screenshots, since this is all log and JSON text.

```
curl -s -X POST localhost:3199/api/reload-config
HTTP/1.1 200
```

| Check | Result |
|---|---|
| Start with the old file | server is ready, one warning each for `embedding.dimension` and `intelligence.api_key` |
| The marker value in the log | 0 matches |
| `GET /api/v1/config` | no `intelligence` block, no `watcher.chunk_overlap` |
| `GET /api/v1/stats` | `dim: 768`, the stored vector size |
| A real config file written by an earlier `init`, `config check` | no warnings |
| Same file with `chunk_overlap: 777` | one warning that names the key |
| `db:migrate` with both database variables set | connects to the one in `NANO_BRAIN_DATABASE_URL` |

Full suites: unit and integration, no failures.
