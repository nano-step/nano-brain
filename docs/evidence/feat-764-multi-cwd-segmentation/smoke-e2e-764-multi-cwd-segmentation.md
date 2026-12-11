# smoke:e2e evidence for #764 (multi-cwd segmentation)

Date: 2026-12-11. Binary built with `CGO_ENABLED=0 go build -o bin/nano-brain ./cmd/nano-brain`.
Server: `./bin/nano-brain --config config.test.yml serve --unsafe-no-auth` on port **3199** against database `nanobrain_test` (config.test.yml with the DSN host set to localhost and `harvester.claudecode.session_dirs` pointing at a temp projects directory; isolated HOME; `NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1`). The dev server on :3100 and `nanobrain_dev` were not touched. Names, paths and hashes are placeholders.

## Fixture

Two registered workspaces, `ws-alpha` and `ws-beta` (siblings, `ws-alpha/pkg` is a subdirectory of alpha). One transcript, `ses_smoke.jsonl`, stored in alpha's projects leaf with 16 records:

| Lines | cwd | Text tag |
|---|---|---|
| 1-6 | ws-alpha | alpha-root-q0..a2 |
| 7-10 | ws-alpha/pkg | alpha-sub-q0..a1 |
| 11-16 | ws-beta | beta-work-q0..a2 |

Expected with K=2: alpha keeps lines 1-8 (root and subdirectory are one segment; the last 2 records before the move, alpha-sub-q1/a1, are dropped), beta keeps lines 13-16 (beta-work-q0/a0 are dropped).

## Requests and responses

### Register workspace alpha

```
$ curl -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json' -d '{"root_path":"/data/workspaces/ws-alpha"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 413b07cd
Date: Fri, 11 Dec 2026 05:48:52 GMT
Content-Length: 381

{"workspace_hash":"PLACEHOLDER_HASH_ALPHA","root_path":"/data/workspaces/ws-alpha","name":"alpha","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_ALPHA\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Register workspace beta

```
$ curl -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json' -d '{"root_path":"/data/workspaces/ws-beta"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: edfb690e
Date: Fri, 11 Dec 2026 05:48:58 GMT
Content-Length: 379

{"workspace_hash":"PLACEHOLDER_HASH_BETA","root_path":"/data/workspaces/ws-beta","name":"beta","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_BETA\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Trigger harvest

```
$ curl -X POST http://localhost:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: ae197bef
Date: Fri, 11 Dec 2026 05:49:02 GMT
Content-Length: 39

{"harvested":2,"skipped":0,"errors":0}
```

### List session documents of workspace alpha

```
$ curl 'http://localhost:3199/api/v1/documents?workspace=PLACEHOLDER_HASH_ALPHA&collection=sessions'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 803f8690
Date: Fri, 11 Dec 2026 05:49:06 GMT
Content-Length: 354

{"documents":[{"id":"DOC_ID_ALPHA","title":"Claude Code Session ses_smoke","collection":"sessions","source_path":"summary://claude/ses_smoke","tags":["claude_code","session","fallback"],"created_at":"2026-12-11T12:49:02.854714+07:00","updated_at":"2026-12-11T12:49:02.854714+07:00","supersedes_id":null,"superseded_by_id":null}]}
```

### List session documents of workspace beta

```
$ curl 'http://localhost:3199/api/v1/documents?workspace=PLACEHOLDER_HASH_BETA&collection=sessions'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 102fb967
Date: Fri, 11 Dec 2026 05:49:09 GMT
Content-Length: 354

{"documents":[{"id":"DOC_ID_BETA","title":"Claude Code Session ses_smoke","collection":"sessions","source_path":"summary://claude/ses_smoke","tags":["claude_code","session","fallback"],"created_at":"2026-12-11T12:49:02.744146+07:00","updated_at":"2026-12-11T12:49:02.744146+07:00","supersedes_id":null,"superseded_by_id":null}]}
```

### Fetch alpha document content

```
$ curl -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_ALPHA","path":"summary://claude/ses_smoke"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 5607bbdb
Date: Fri, 11 Dec 2026 05:49:12 GMT
Content-Length: 912

{"id":"DOC_ID_ALPHA","title":"Claude Code Session ses_smoke","content":"---\nsession_id: ses_smoke\nsource: claude_code\nmessage_count: 8\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nalpha-root-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nalpha-root-a0\n\n## human (2026-01-01T10:00:00Z)\n\nalpha-root-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nalpha-root-a1\n\n## human (2026-01-01T10:00:00Z)\n\nalpha-root-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nalpha-root-a2\n\n## human (2026-01-01T10:00:00Z)\n\nalpha-sub-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nalpha-sub-a0\n","source_path":"summary://claude/ses_smoke","collection":"sessions","tags":["claude_code","session","fallback"],"workspace_hash":"PLACEHOLDER_HASH_ALPHA","created_at":"2026-12-11T12:49:02+07:00","updated_at":"2026-12-11T12:49:02+07:00"}
```

### Fetch beta document content

```
$ curl -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_BETA","path":"summary://claude/ses_smoke"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: a09a5e54
Date: Fri, 11 Dec 2026 05:49:14 GMT
Content-Length: 694

{"id":"DOC_ID_BETA","title":"Claude Code Session ses_smoke","content":"---\nsession_id: ses_smoke\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nbeta-work-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nbeta-work-a1\n\n## human (2026-01-01T10:00:00Z)\n\nbeta-work-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nbeta-work-a2\n","source_path":"summary://claude/ses_smoke","collection":"sessions","tags":["claude_code","session","fallback"],"workspace_hash":"PLACEHOLDER_HASH_BETA","created_at":"2026-12-11T12:49:02+07:00","updated_at":"2026-12-11T12:49:02+07:00"}
```

## Server log (harvest, structured)

```
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_smoke","records":16,"owners":2,"records_kept":12,"records_dropped":4,"time":"2026-12-11T12:49:02+07:00","message":"attributed transcript records by cwd"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_smoke","workspace":"PLACEHOLDER_HASH_BETA","segments":1,"omitted_other_workspace":10,"omitted_unattributed":0,"time":"2026-12-11T12:49:02+07:00","message":"persisting segmented transcript"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_smoke","workspace":"PLACEHOLDER_HASH_ALPHA","segments":1,"omitted_other_workspace":6,"omitted_unattributed":0,"time":"2026-12-11T12:49:02+07:00","message":"persisting segmented transcript"}
```

## Result

- Harvest reported `{"harvested":2,"skipped":0,"errors":0}`: one transcript produced one document in alpha and one in beta.
- alpha's document contains alpha-root-q0..a2 and alpha-sub-q0/a0 (8 records), and nothing tagged beta-work.
- beta's document contains beta-work-q1..a2 (4 records), and nothing tagged alpha-root or alpha-sub.
- The boundary records (alpha-sub-q1, alpha-sub-a1, beta-work-q0, beta-work-a0) appear in neither document.
- Cleanup: the server was stopped by its own PID and the two smoke workspaces and their documents were deleted from `nanobrain_test`.
