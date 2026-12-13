# Smoke: cleanup after workspace rename

Date: 2026-12-11. An isolated HOME, temporary export directory, isolated
`nanobrain_test` schema, and port 3199 were used. A local fake completion
provider returned the transcript. The server and provider were stopped and the
test schema was dropped by an EXIT trap. Names and hashes below are placeholders.
The run preceded the additional symlink-folder and unknown-entry-type handling;
those paths were checked separately by `TestCleanupFindsSymlinkedRenamedFolder`
with real files and `TestUnknownEntryTypeChecksDirectoryInfo`.

For each of two parent workspaces, the test registered the parent, harvested a
child transcript to generate an export, changed the parent's registered name,
registered the nested child, and triggered reconciliation. The commands were:

```sh
curl -s -X POST http://127.0.0.1:3199/api/v1/init -H 'Content-Type: application/json' -d '{"root_path":"<parent>"}'
curl -s -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
ls -l '<old-name-export-folder>'
# In the isolated test schema: UPDATE workspaces SET name='renamed' WHERE hash='<owner>';
curl -s -X POST http://127.0.0.1:3199/api/v1/init -H 'Content-Type: application/json' -d '{"root_path":"<parent>/child"}'
curl -s -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
curl -s http://127.0.0.1:3199/api/status
```

The second old-name folder was set to mode 0500 before reconciliation and
restored to 0700 after the failed cleanup attempt.

```text
case 1: initial and reconciliation {"harvested":1,"skipped":0,"errors":0}
case 2: initial and reconciliation {"harvested":1,"skipped":1,"errors":0}
status before first tick: {"export_cleanup_pending":2,"export_cleanup_stuck":0,...}
case 1 old-name directory after first tick: total 0
case 2 old-name directory after first tick: one 665-byte markdown file
warning: {"level":"warn","error":"remove export: ... permission denied","path":"<old-name-export-folder>/<export>.md","workspace_hash":"PLACEHOLDER_HASH","attempts":1,...}
status after failure: {"export_cleanup_pending":1,"export_cleanup_stuck":0,...}
case 2 old-name directory after retry: total 0
final status: {"export_cleanup_pending":0,"export_cleanup_stuck":0,...}
SEND-BACK SMOKE PASS
```

After rebasing onto the reset fix, a separate isolated test-schema smoke seeded
one pending row, called `POST /api/v1/reset-workspace` and checked `/api/status`:

```text
before reset: {"export_cleanup_pending":1,"export_cleanup_stuck":0,...}
reset: {"deleted_documents":0,"workspace":"PLACEHOLDER_HASH"}
after reset: {"export_cleanup_pending":0,"export_cleanup_stuck":0,...}
RESET SMOKE PASS
```

The owned test server was stopped and the isolated schema dropped by the EXIT trap.

After the watcher-index review fix, a separate isolated server smoke seeded
two real export files and their file-backed document rows. One file also had
a separate live session reference. The worker removed the file with only its
own index row, retained the file with the live reference, logged the protection
warning, and status reported one pending row; the run printed `INDEX SMOKE PASS`.
The owned server was stopped and the isolated schema dropped by the EXIT trap.
