# Smoke E2E — fix-embedding-insert-race

## Environment

- Built the server from this change and ran it with `config.test.yml` on port `3199`.
- Used only the isolated `nanobrain_test` database with duplicate-server protection enabled.
- Used the configured local embedding provider; the production dev server and database were not contacted.

## API smoke

```text
GET  /health       -> 200
POST /api/v1/init  -> 200
POST /api/v1/write -> 201 {"collection":"memory","chunk_count":1}
POST /api/v1/embed -> 200 {"embedded":1,"remaining":0}
```

The workspace identifier and generated document identifier were deliberately redacted from this evidence. The ordinary endpoint path wrote one pending chunk and persisted its embedding successfully. The deterministic stale-result behavior is covered by the isolated PostgreSQL and handler regressions.

## UI route check

The service binary does not register a static web UI route: both `/` and `/ui/` returned `404`. `scripts/smoke-ui.sh` is not present, so a browser/UI smoke is not applicable to this handler-only server change.

## Re-run with raw curl output (2026-12-11, #776)

The original run above predates the curl/HTTP requirement of gate 3.12 (R20) and recorded status codes only. The same four calls were re-run on master at ffb9b95 against `config.test.yml` on port 3199 (`nanobrain_test` only, `NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1`). This is a re-run of the endpoint path, not a replay of the original change's code. Workspace hash and document ids are redacted.

```text
curl -si localhost:3199/health
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
Content-Length: 80

{"status":"ok","ready":true,"version":"dev","uptime_s":N,"workspace_count":N}

curl -si -X POST localhost:3199/api/v1/init -H 'Content-Type: application/json' -d '{"root_path":"/data/workspaces/example-app"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
Content-Length: 351

{"workspace_hash":"PLACEHOLDER_HASH","root_path":"/data/workspaces/example-app","name":"example-app","agents_snippet":"..."}

curl -si -X POST localhost:3199/api/v1/write -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH","content":"smoke e2e gate 3.12 rerun","title":"smoke-776"}'
HTTP/1.1 201 Created
Content-Type: application/json
X-Nano-Brain-Version: dev
Content-Length: 242

{"id":"REDACTED","hash":"REDACTED","collection":"memory","workspace_hash":"PLACEHOLDER_HASH","chunk_count":1}

curl -si -X POST localhost:3199/api/v1/embed -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
Content-Length: 29

{"embedded":1,"remaining":0}
```
