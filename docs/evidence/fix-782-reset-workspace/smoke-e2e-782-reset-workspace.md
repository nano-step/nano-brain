# smoke:e2e evidence: #782 reset-workspace

Server (DATABASE_URL and NANO_BRAIN_DATABASE_URL both pinned to nanobrain_test): `NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1 NANO_BRAIN_SERVER_PORT=3199 ./bin/nano-brain --config config.test.yml serve --unsafe-no-auth` against `nanobrain_test`. Never :3100 or `nanobrain_dev`.
Fixture: a temp `express-app` workspace (app.js mounts an items router under /api/v1, so graph edges and a flowchart exist). Script: `smoke.sh`. Raw output: `smoke.log` (this branch) and `smoke-control-master.log` (same script on origin/master).

## Reset

```
curl -s -i -X POST http://localhost:3199/api/v1/reset-workspace -H 'Content-Type: application/json' -d '{"workspace":"<workspace hash>"}'
HTTP/1.1 200 OK
{"deleted_documents":6,"workspace":"<workspace hash>"}
```

## Counts (documents chunks graph_edges flowcharts, from nanobrain_test)

| Step | This branch | origin/master (control) |
|---|---|---|
| Indexed | 6 7 15 1 | 6 7 15 1 |
| Right after the reset | 3 3 5 0 (the watcher was nudged and is already re-indexing) | 0 0 14 1 |
| Settled, no restart, no file touched | 6 7 15 1 | 0 0 14 1 |
| Pre-reset rows still present (document ids, edges and flowcharts created before the reset) | 0 0 0 | 0 14 1 |
| Result | ALL PASS | FAILURES |

On master the reset leaves 14 graph edges and the flowchart behind, and the unchanged files are never re-indexed. On this branch every pre-reset row is gone and the next scan re-creates all of them, back to the original counts, without a restart.

Endpoint listing before and after the re-index on this branch: `["GET /api/v1/items/data","USE /api/v1/items"]`.

## Review fixes rerun

The same test-only smoke script returned HTTP 200 and `{"deleted_documents":6,"workspace":"<workspace hash>"}`. Counts before reset and after the unchanged-file rescan were `6 7 15 1`; surviving pre-reset document, edge and flowchart rows were `0 0 0`. Result: `ALL PASS`.

After the startup backfill fix, the same curl returned HTTP 200 and `{"deleted_documents":6,"workspace":"<workspace hash>"}`. Counts returned from `6 7 15 1` to `6 7 15 1` without restarting, with `0 0 0` pre-reset documents, edges and flowcharts surviving; result: `ALL PASS`.

After fixing the skipped-startup-scan race, the same curl returned HTTP 200 and `{"deleted_documents":6,"workspace":"<workspace hash>"}`. Counts were `6 7 15 1` before reset, `6 7 13 1` during the immediate reindex, and `6 7 15 1` when settled; pre-reset documents, edges and flowcharts surviving: `0 0 0`. Result: `ALL PASS`.
