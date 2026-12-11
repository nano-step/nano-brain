# smoke:e2e evidence for #764 (multi-cwd segmentation), review round 5 (queue removed)

Date: 2026-12-11. Head under test: `d483954` (binary built with `CGO_ENABLED=0 go build -o bin/nano-brain ./cmd/nano-brain`). Server: `./bin/nano-brain --config <config> serve --unsafe-no-auth` on port **3199** against `nanobrain_test` (`NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1`, isolated HOME, `harvester.claudecode.session_dirs` pointing at a temp directory). Port 3199 was free before the start (`lsof` printed nothing); the dev server on :3100 and `nanobrain_dev` were not touched. Names, paths and hashes are placeholders.

This run is after removing the export cleanup queue and migration 00034, so the persistence path changed. Before it, the test database still had migration 34 from earlier runs; I dropped `pending_export_removals` and the `goose_db_version` row 34 from `nanobrain_test` afterwards and started the server once more: `/api/status` reports `"migration_version":33`. `git diff origin/master --stat -- migrations/` is empty.

## Results

| Check | Result |
|---|---|
| Case 1 harvest (A to A/sub to B) | {"harvested":3,"skipped":0,"errors":0} |
| `zebrabeta` in A / `zebraalpha` in B (must be 0) | 0 / 0 |
| controls: `zebrasub` in A, `zebrabeta` in B (must be 1) | 1 / 1 |
| Case 2 before child registers: `quartzchild` in P | 1 |
| Case 2 harvest after registering the child | {"harvested":2,"skipped":2,"errors":0} |
| after: `quartzchild` in child / in P / `quartzparent` in P | 1 / 0 / 1 |

Same results as the earlier smoke on 72e5439: the segmentation output did not change. The only warn line in the server log is the unrelated embed-queue "scan stopped: all items in batch already in-flight". The server had no summarizer (no LLM provider), so it takes the raw path; the summary path and the export removal (success, failure WARN, disabled export) are covered by integration tests with real files: `TestSummarizedReconciliationIsAtomic`, `TestObsoleteExportThatCannotBeRemovedWarnsAndHarvestSucceeds`, `TestRemoveSummaryFromDisk`. Case 3 of the earlier smoke (same-named workspaces, export folders) is unchanged by this commit and covered by `TestRemoveSummaryExports_OnlyIdenticalFilesInTheOwnFolder`.

The server (my own PID, found with `lsof`) was stopped with `kill <pid>`; `lsof -nP -iTCP:3199 -sTCP:LISTEN` prints nothing. The four smoke workspaces were deleted from `nanobrain_test`.

## Requests and responses


### Register a

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/smoke3/ws/a"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:17 GMT
Content-Length: 380

{"workspace_hash":"PLACEHOLDER_HASH_A","root_path":"/data/smoke3/ws/a","name":"a","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_A\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Register b

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/smoke3/ws/b"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:19 GMT
Content-Length: 380

{"workspace_hash":"PLACEHOLDER_HASH_B","root_path":"/data/smoke3/ws/b","name":"b","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_B\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Register p

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/smoke3/ws/p"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:20 GMT
Content-Length: 380

{"workspace_hash":"PLACEHOLDER_HASH_P","root_path":"/data/smoke3/ws/p","name":"p","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_P\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Trigger harvest

```
$ curl -si -X POST http://localhost:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:22 GMT
Content-Length: 39

{"harvested":3,"skipped":0,"errors":0}
```

### Search "zebrabeta" in a

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_A","query":"zebrabeta","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:25 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":3}
```

### Search "zebraalpha" in b

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_B","query":"zebraalpha","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:28 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":6}
```

### Search "zebrasub" in a

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_A","query":"zebrasub","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:29 GMT
Content-Length: 1071

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case1","snippet":"---\nsession_id: ses_case1\nsource: claude_code\nmessage_count: 8\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nzebraalpha-q0\n\n## assistant (2026-01-01T10:00:00Z)\n\nzebraalpha-a0\n\n## human (2026-01-01T10:00:01Z)\n\nzebraalpha-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebraalpha-a1\n\n## human (2026-01-01T10:00:02Z)\n\nzebraalpha-q2\n\n## assistant (2026-01-01T10:00:02Z)\n\nzebraalpha-a2\n\n## human (2026-01-01T10:00:00Z)\n\nzebrasub-q0\n\n## assistant (2026-01-01T10:00:00Z)\n\nzebrasub-a0\n","score":0.800000011920929,"tags":["claude_code","session","fallback","harvest-sig:09ed5c0651070a9e"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/ses_case1","document_id":"DOC_ID","created_at":"2026-12-11T14:52:22.726987+07:00","updated_at":"2026-12-11T14:52:22.726987+07:00"}],"total":1,"query_ms":1}
```

### Search "zebrabeta" in b

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_B","query":"zebrabeta","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:31 GMT
Content-Length: 855

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case1","snippet":"---\nsession_id: ses_case1\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:01Z\n---\n\n## human (2026-01-01T10:00:01Z)\n\nzebrabeta-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebrabeta-a1\n\n## human (2026-01-01T10:00:02Z)\n\nzebrabeta-q2\n\n## assistant (2026-01-01T10:00:02Z)\n\nzebrabeta-a2\n","score":1.600000023841858,"tags":["claude_code","session","fallback","harvest-sig:a8c5addae03c36bb"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_B","source_path":"summary://claude/ses_case1","document_id":"DOC_ID","created_at":"2026-12-11T14:52:22.726987+07:00","updated_at":"2026-12-11T14:52:22.726987+07:00"}],"total":1,"query_ms":1}
```

### Search "quartzchild" in p

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","query":"quartzchild","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:32 GMT
Content-Length: 1201

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case2","snippet":"…---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q0\n\n## assistant (2026-01-01T10:00:00Z)\n\nquartzparent-a0\n\n## human (2026-01-01T10:00:01Z)\n\nquartzparent-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a1\n\n## human (2026-01-01T10:00:02Z)\n\nquartzparent-q2\n\n## assistant (2026-01-01T10:00:02Z)\n\nquartzparent-a2\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q0\n\n## assistant (2026-01-01T10:00:00Z)\n\nquartzchild-a0\n\n## human (2026-01-01T10:00:01Z)\n\nquartzchild-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a1\n\n## human (2026-01-01T10:00:02Z)\n\nquartzchild-q2\n\n## assistant (2026-01-01T10:00:02Z)\n\nquartzchild-a2\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","harvest-sig:whole"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_P","source_path":"summary://claude/ses_case2","document_id":"DOC_ID","created_at":"2026-12-11T14:52:22.747996+07:00","updated_at":"2026-12-11T14:52:22.747996+07:00"}],"total":1,"query_ms":0}
```

### Register child

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/smoke3/ws/p/child"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:34 GMT
Content-Length: 390

{"workspace_hash":"PLACEHOLDER_HASH_C","root_path":"/data/smoke3/ws/p/child","name":"child","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_C\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Trigger harvest (child registered)

```
$ curl -si -X POST http://localhost:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:36 GMT
Content-Length: 39

{"harvested":2,"skipped":2,"errors":0}
```

### Search "quartzchild" in child

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_C","query":"quartzchild","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:37 GMT
Content-Length: 859

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case2","snippet":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:01Z\n---\n\n## human (2026-01-01T10:00:01Z)\n\nquartzchild-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a1\n\n## human (2026-01-01T10:00:02Z)\n\nquartzchild-q2\n\n## assistant (2026-01-01T10:00:02Z)\n\nquartzchild-a2\n","score":1.600000023841858,"tags":["claude_code","session","fallback","harvest-sig:696eaab6cf5829b9"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_C","source_path":"summary://claude/ses_case2","document_id":"DOC_ID","created_at":"2026-12-11T14:52:36.2939+07:00","updated_at":"2026-12-11T14:52:36.2939+07:00"}],"total":1,"query_ms":0}
```

### Search "quartzchild" in p

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","query":"quartzchild","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:39 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":1}
```

### Search "quartzparent" in p

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","query":"quartzparent","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:42 GMT
Content-Length: 865

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case2","snippet":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q0\n\n## assistant (2026-01-01T10:00:00Z)\n\nquartzparent-a0\n\n## human (2026-01-01T10:00:01Z)\n\nquartzparent-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a1\n","score":1.600000023841858,"tags":["claude_code","session","fallback","harvest-sig:e7a8e1242ca6dddb"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_P","source_path":"summary://claude/ses_case2","document_id":"DOC_ID","created_at":"2026-12-11T14:52:22.747996+07:00","updated_at":"2026-12-11T14:52:36.2939+07:00"}],"total":1,"query_ms":0}
```

### Fetch child document

```
$ curl -si -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_C","path":"summary://claude/ses_case2"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: REQ
Date: Fri, 11 Dec 2026 07:52:44 GMT
Content-Length: 733

{"id":"DOC_ID","title":"Claude Code Session ses_case2","content":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:01Z\n---\n\n## human (2026-01-01T10:00:01Z)\n\nquartzchild-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a1\n\n## human (2026-01-01T10:00:02Z)\n\nquartzchild-q2\n\n## assistant (2026-01-01T10:00:02Z)\n\nquartzchild-a2\n","source_path":"summary://claude/ses_case2","collection":"sessions","tags":["claude_code","session","fallback","harvest-sig:696eaab6cf5829b9"],"workspace_hash":"PLACEHOLDER_HASH_C","created_at":"2026-12-11T14:52:36+07:00","updated_at":"2026-12-11T14:52:36+07:00"}
```
