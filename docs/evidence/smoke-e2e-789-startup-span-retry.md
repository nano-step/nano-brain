# Issue #789: startup symbol span repair

The server restored `end_line=3` for one stale Go symbol after a restart
without an edit to the source file. The live smoke ran in 39 seconds.

## HTTP and PostgreSQL

I used a fresh binary, an isolated HOME and a private schema in
`nanobrain_test`. The schema had its own migration table at version 34.

```sh
curl -fsS http://127.0.0.1:3199/api/status
curl -fsS http://127.0.0.1:3199/api/v1/workspaces
curl -fsS -H 'Content-Type: application/json' \
  -d "{\"root_path\":\"$ROOT\"}" http://127.0.0.1:3199/api/v1/init
```

Status returned HTTP 200 with `pg_status=healthy`. The workspace list was
empty before init. After indexing the synthetic fixture, I stopped the
server and removed the line fields from just its private symbol document.
On restart, one of one symbol documents had a nonzero end line. The public
schema had zero documents under the fixture path before and after the run.
Port 3199 was free after shutdown.

## Retry without a file event

A separate race-enabled test overlay ran `Watcher.Run` with the actual
one-minute ticker, a cached file and a scripted first query failure.
It observed two queries, one re-extraction and one stale deletion in
60.057 seconds. Pending state cleared and cancellation stopped the watcher.
The live PostgreSQL run did not inject a database failure.
