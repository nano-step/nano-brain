# smoke:e2e for #722, cleanup-orphan-storage

Date: 2026-12-31. The server ran on port 3199 against an isolated schema in `nanobrain_test`, with `nomic-embed-text` on local Ollama. It kept running while the command ran.

```
curl -s -X DELETE http://localhost:3199/api/v1/workspaces/PLACEHOLDER_HASH
nano-brain cleanup-orphan-storage --dry-run
nano-brain cleanup-orphan-storage
curl -s -X POST http://localhost:3199/api/v1/vsearch -H 'content-type: application/json' -d '{"workspace":"PLACEHOLDER_HASH","query":"payment refund flow","max_results":20}'
```

| Step | Documents | Embeddings | Vectors | Text blobs |
|---|---|---|---|---|
| Two workspaces with 30 documents each | 60 | 60 | 60 | 60 |
| One workspace removed | 30 | 30 | 60 | 60 |
| Dry run, reports 30 and 30 unused | 30 | 30 | 60 | 60 |
| Cleanup, deletes 30 and 30 | 30 | 30 | 30 | 30 |
| Deleted text written again | 31 | 31 | 31 | 31 |

After the cleanup, a search in the other workspace still returned 20 of 20 rows. A second cleanup deleted nothing.

With the version row for migration 36 removed, the command printed `Nothing deleted: the database is at migration 35 and this needs 36` and all 6 unused vectors were still there. The exit code wasn't recorded.

## Upgrade and rollback

A server built from the previous release wrote 10 documents at migration 35. The new build migrated the database to 36 on start, wrote 5 more and found all 15. Then the previous build started again on the migrated database, wrote 5 more and found all 20.

## Speed

- Building an index on `vector_id` with 1.14M rows took 0.6 seconds, in a table made for this test.

- 200,000 unused vectors and 200,000 unused blobs took 19 seconds in total. The HNSW index was dropped for this run.
- 30,000 random vectors, half deleted: `VACUUM` took 158 seconds, `REINDEX` of the HNSW index took 19, both with `maintenance_work_mem = 256MB` and no parallel workers.
