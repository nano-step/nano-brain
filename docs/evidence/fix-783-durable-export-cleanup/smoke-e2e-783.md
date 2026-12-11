# Smoke: durable export cleanup

Date: 2026-12-11, after rebasing onto the merged subagent transcript work. The server used an isolated HOME, a temporary export directory,
an isolated schema in `nanobrain_test`, and port 3199. An ephemeral local fake
completion provider returned the input transcript. Workspace names, hashes, and
temporary paths below are placeholders. Port 3199 was checked before startup.

The following requests were used for each case:

```sh
curl -s -X POST http://127.0.0.1:3199/api/v1/init -H 'Content-Type: application/json' -d '{"root_path":"<parent>"}'
curl -s -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
ls -l '<parent-export-folder>'
curl -s -X POST http://127.0.0.1:3199/api/v1/init -H 'Content-Type: application/json' -d '{"root_path":"<parent>/child"}'
curl -s -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
curl -s http://127.0.0.1:3199/api/status
```

Case 1 initial and reconciliation harvests returned `{"harvested":1,"skipped":0,"errors":0}`. The parent initially had one markdown export. Both cases were queued before the first cleanup tick; status reported `"export_cleanup_pending":2,"export_cleanup_stuck":0`.

Case 2 used a read-only parent export folder (`chmod 0500`). The reconciliation returned `{"harvested":1,"skipped":1,"errors":0}`. The next tick logged a warning containing the export path, workspace hash, and `permission denied`; the directory still contained the original export, and status reported one pending entry. Permissions were then restored (`chmod 0700`).

Selected response bodies and directory listings from the final-code run:

```text
initial harvest (case 1): {"harvested":1,"skipped":0,"errors":0}
reconciliation (case 1): {"harvested":1,"skipped":0,"errors":0}
initial harvest (case 2): {"harvested":1,"skipped":1,"errors":0}
reconciliation (case 2): {"harvested":1,"skipped":1,"errors":0}
status before first tick: {"export_cleanup_pending":2,"export_cleanup_stuck":0,...}
ls case 1 after first tick: total 0
ls case 2 after first tick:
total 8
-rw-------  1 USER GROUP 665 DATE 2026-01-01--claude-claude-code-session-case2--PLACEHOLDER_HASH.md
warning: {"level":"warn","error":"remove export: ... permission denied","path":"<parent-export-folder>/<export>.md","workspace_hash":"PLACEHOLDER_HASH","attempts":1,"message":"obsolete summary export cleanup failed"}
status after failure: {"export_cleanup_pending":1,"export_cleanup_stuck":0,...}
ls case 2 after retry: total 0
final status: {"export_cleanup_pending":0,"export_cleanup_stuck":0,...}
SMOKE PASS
```

The server and fake provider were stopped by the smoke process's EXIT trap,
which also dropped the isolated test schema. The smoke did not use the dev
database or the server on port 3100.

An additional pre-rebase startup check used a fresh isolated test schema and seeded one
queued real file. With summarization, disk writes, and Claude harvesting all
disabled, a `serve --unsafe-no-auth --serve-only` process left the file present
and `/api/status` returned `"export_cleanup_pending":1`. After stopping that
process and starting `serve --unsafe-no-auth` with the same configuration and
database, the worker removed the file on startup; the directory was `total 0`
and status returned `"export_cleanup_pending":0`. The check printed
`MODES SMOKE PASS` and stopped both owned server processes via its trap.
