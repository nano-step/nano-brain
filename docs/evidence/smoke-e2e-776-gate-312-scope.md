# Smoke E2E — #776 gate 3.12 scoping

Change type: infrastructure (shell script and docs only, no server code changed). The smoke below shows the binary built from this branch (server code identical to master at ffb9b95) still serves the core endpoints on the isolated test server (config.test.yml, port 3199, nanobrain_test, NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1). It is the same single run that is quoted in the re-run section of the fix-embedding-insert-race evidence file, which has the same output. The gate behaviour itself is shown in self-review-776.md and review-776.md.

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
