# smoke:e2e evidence for #764 (multi-cwd segmentation), review round 3

Date: 2026-12-11. Head under test: `6c9dcca` (binary built with `CGO_ENABLED=0 go build -o bin/nano-brain ./cmd/nano-brain`).
Server: `./bin/nano-brain --config <config> serve --unsafe-no-auth` on port **3199** against database `nanobrain_test` (`NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1`, isolated HOME, `harvester.claudecode.session_dirs` pointing at a temp projects directory). The dev server on :3100 and `nanobrain_dev` were not touched; migration 00034 was applied by the server at start (`migration_version` 34). Names, paths and hashes below are placeholders. The server was stopped afterwards and `lsof -nP -iTCP:3199 -sTCP:LISTEN` prints nothing; the six smoke workspaces were deleted from `nanobrain_test`.

## Fixture

| Case | Transcript | Records |
|---|---|---|
| 1 | `ses_case1.jsonl`, in A's projects leaf | lines 1-6 cwd A (zebraalpha), 7-10 cwd A/sub (zebrasub), 11-16 cwd B (zebrabeta) |
| 2 | `ses_case2.jsonl`, in P's projects leaf | lines 1-6 cwd P (quartzparent), 7-12 cwd P/child (quartzchild) |
| 3 | two workspaces, both named `twin` (`/data/workspaces/g1/twin`, `/data/workspaces/g2/twin`), one summary each for session `ses_twin` | plus a legacy export folder `twin/` from an earlier version |

With K=2: A keeps lines 1-8 (zebrasub-q1/a1 are boundary-dropped), B keeps lines 13-16 (zebrabeta-q0/a0 are boundary-dropped).

## Results

- **Case 1.** Harvest reported `{"harvested":3,"skipped":0,"errors":0}`. A's document holds zebraalpha-q0..a2 and zebrasub-q0/a0 only, B's holds zebrabeta-q1..a2 only. Searching `zebrabeta` in A and `zebraalpha` in B returns `total:0`; the controls (`zebrasub` in A, `zebrabeta` in B) return `total:1`. The boundary records `zebrabeta-q0` and `zebrasub-q1` return `total:0` in both workspaces.
- **Case 2.** With only P registered, `quartzchild` is found in P (`total:1`). After registering the child and harvesting again, `quartzchild` is found in the child (`total:1`) and no longer in P (`total:0`); the control `quartzparent` still hits in P. The second harvest reported `{"harvested":2,"skipped":2,"errors":0}`: the child's document was written and P's was revised in place.
- **Case 3.** The two same-named workspaces export to `twin-<hash12>` folders that differ, each file name ends in `--<hash12>`, each holds its own summary, a second run writes nothing (`0 files, 1 skipped` each), and the legacy `twin/` folder is byte-for-byte untouched. The `WARNING ... port 3100` line printed by the backfill command is its generic check for the dev server; the command itself only read `nanobrain_test`. Without an LLM provider the harvester writes raw documents and no exports, so the exports of case 3 come from `backfill-summaries` over two seeded summary documents.

## Requests and responses

### Register workspace A

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/workspaces/a"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: a9a2f466
Date: Fri, 11 Dec 2026 07:03:16 GMT
Content-Length: 380

{"workspace_hash":"PLACEHOLDER_HASH_A","root_path":"/data/workspaces/a","name":"a","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_A\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Register workspace B

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/workspaces/b"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: bfa27e3b
Date: Fri, 11 Dec 2026 07:03:18 GMT
Content-Length: 380

{"workspace_hash":"PLACEHOLDER_HASH_B","root_path":"/data/workspaces/b","name":"b","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_B\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Register workspace P (parent)

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/workspaces/p"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 531d8e40
Date: Fri, 11 Dec 2026 07:03:19 GMT
Content-Length: 380

{"workspace_hash":"PLACEHOLDER_HASH_P","root_path":"/data/workspaces/p","name":"p","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_P\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Register twin workspace 1

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/workspaces/g1/twin"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: d4b7cc89
Date: Fri, 11 Dec 2026 07:03:21 GMT
Content-Length: 389

{"workspace_hash":"PLACEHOLDER_HASH_TWIN_1","root_path":"/data/workspaces/g1/twin","name":"twin","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_TWIN_1\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Register twin workspace 2

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/workspaces/g2/twin"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: ae2c555a
Date: Fri, 11 Dec 2026 07:03:23 GMT
Content-Length: 389

{"workspace_hash":"PLACEHOLDER_HASH_TWIN_2","root_path":"/data/workspaces/g2/twin","name":"twin","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_TWIN_2\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Trigger harvest

```
$ curl -si -X POST http://localhost:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 9acfe8e0
Date: Fri, 11 Dec 2026 07:03:25 GMT
Content-Length: 39

{"harvested":3,"skipped":0,"errors":0}
```

### Fetch document of a for ses_case1

```
$ curl -si -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_A","path":"summary://claude/ses_case1"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 49bb9799
Date: Fri, 11 Dec 2026 07:03:26 GMT
Content-Length: 941

{"id":"DOC_ID","title":"Claude Code Session ses_case1","content":"---\nsession_id: ses_case1\nsource: claude_code\nmessage_count: 8\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nzebraalpha-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebraalpha-a0\n\n## human (2026-01-01T10:00:00Z)\n\nzebraalpha-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebraalpha-a1\n\n## human (2026-01-01T10:00:00Z)\n\nzebraalpha-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebraalpha-a2\n\n## human (2026-01-01T10:00:00Z)\n\nzebrasub-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebrasub-a0\n","source_path":"summary://claude/ses_case1","collection":"sessions","tags":["claude_code","session","fallback","harvest-sig:ba8d604cd3cfd353"],"workspace_hash":"PLACEHOLDER_HASH_A","created_at":"2026-12-11T14:03:24+07:00","updated_at":"2026-12-11T14:03:24+07:00"}
```

### Fetch document of b for ses_case1

```
$ curl -si -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_B","path":"summary://claude/ses_case1"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 87f888b6
Date: Fri, 11 Dec 2026 07:03:28 GMT
Content-Length: 725

{"id":"DOC_ID","title":"Claude Code Session ses_case1","content":"---\nsession_id: ses_case1\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nzebrabeta-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebrabeta-a1\n\n## human (2026-01-01T10:00:00Z)\n\nzebrabeta-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebrabeta-a2\n","source_path":"summary://claude/ses_case1","collection":"sessions","tags":["claude_code","session","fallback","harvest-sig:e7970ec2acd17400"],"workspace_hash":"PLACEHOLDER_HASH_B","created_at":"2026-12-11T14:03:24+07:00","updated_at":"2026-12-11T14:03:24+07:00"}
```

### Case 1: search "zebrabeta" (B-only phrase) in A

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_A","query":"zebrabeta","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 77410f27
Date: Fri, 11 Dec 2026 07:03:30 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":3}
```

### Case 1: search "zebraalpha" (A-only phrase) in B

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_B","query":"zebraalpha","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: efc5c654
Date: Fri, 11 Dec 2026 07:03:33 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":1}
```

### Case 1: search "zebrasub" (A subdirectory phrase) in A (control, must hit)

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_A","query":"zebrasub","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: e6f487d5
Date: Fri, 11 Dec 2026 07:03:35 GMT
Content-Length: 1072

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case1","snippet":"---\nsession_id: ses_case1\nsource: claude_code\nmessage_count: 8\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nzebraalpha-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebraalpha-a0\n\n## human (2026-01-01T10:00:00Z)\n\nzebraalpha-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebraalpha-a1\n\n## human (2026-01-01T10:00:00Z)\n\nzebraalpha-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebraalpha-a2\n\n## human (2026-01-01T10:00:00Z)\n\nzebrasub-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebrasub-a0\n","score":0.800000011920929,"tags":["claude_code","session","fallback","harvest-sig:ba8d604cd3cfd353"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/ses_case1","document_id":"DOC_ID","created_at":"2026-12-11T14:03:24.975095+07:00","updated_at":"2026-12-11T14:03:24.975095+07:00"}],"total":1,"query_ms":12}
```

### Case 1: search "zebrabeta" in B (control, must hit)

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_B","query":"zebrabeta","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: c5997983
Date: Fri, 11 Dec 2026 07:03:39 GMT
Content-Length: 855

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case1","snippet":"---\nsession_id: ses_case1\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nzebrabeta-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebrabeta-a1\n\n## human (2026-01-01T10:00:00Z)\n\nzebrabeta-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nzebrabeta-a2\n","score":1.600000023841858,"tags":["claude_code","session","fallback","harvest-sig:e7970ec2acd17400"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_B","source_path":"summary://claude/ses_case1","document_id":"DOC_ID","created_at":"2026-12-11T14:03:24.975095+07:00","updated_at":"2026-12-11T14:03:24.975095+07:00"}],"total":1,"query_ms":3}
```

### Case 1: boundary record "zebrabeta-q0" in A

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_A","query":"zebrabeta-q0","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: e24791b2
Date: Fri, 11 Dec 2026 07:03:42 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":2}
```

### Case 1: boundary record "zebrabeta-q0" in B

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_B","query":"zebrabeta-q0","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 0202d988
Date: Fri, 11 Dec 2026 07:03:44 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":5}
```

### Case 1: boundary record "zebrasub-q1" in A

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_A","query":"zebrasub-q1","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 8516f103
Date: Fri, 11 Dec 2026 07:03:46 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":1}
```

### Case 1: boundary record "zebrasub-q1" in B

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_B","query":"zebrasub-q1","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: be6e3508
Date: Fri, 11 Dec 2026 07:03:48 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":1}
```

### Fetch document of p for ses_case2

```
$ curl -si -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","path":"summary://claude/ses_case2"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 37a1ae45
Date: Fri, 11 Dec 2026 07:03:50 GMT
Content-Length: 1169

{"id":"DOC_ID","title":"Claude Code Session ses_case2","content":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 12\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a0\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a1\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a2\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a0\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a1\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a2\n","source_path":"summary://claude/ses_case2","collection":"sessions","tags":["claude_code","session","fallback","harvest-sig:whole"],"workspace_hash":"PLACEHOLDER_HASH_P","created_at":"2026-12-11T14:03:25+07:00","updated_at":"2026-12-11T14:03:25+07:00"}
```

### Case 2, before the child registers: "quartzchild" in parent P (parent holds it)

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","query":"quartzchild","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: b8f2babd
Date: Fri, 11 Dec 2026 07:03:51 GMT
Content-Length: 1201

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case2","snippet":"…---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a0\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a1\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a2\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a0\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a1\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a2\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","harvest-sig:whole"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_P","source_path":"summary://claude/ses_case2","document_id":"DOC_ID","created_at":"2026-12-11T14:03:25.000054+07:00","updated_at":"2026-12-11T14:03:25.000054+07:00"}],"total":1,"query_ms":2}
```

### Register child workspace C (nested under P, registered late)

```
$ curl -si -X POST http://localhost:3199/api/v1/init -H 'Content-Type: application/json'  -d '{"root_path":"/data/workspaces/p/child"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 7273dc60
Date: Fri, 11 Dec 2026 07:03:53 GMT
Content-Length: 390

{"workspace_hash":"PLACEHOLDER_HASH_C","root_path":"/data/workspaces/p/child","name":"child","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_C\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

### Trigger harvest

```
$ curl -si -X POST http://localhost:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: be943b76
Date: Fri, 11 Dec 2026 07:03:55 GMT
Content-Length: 39

{"harvested":2,"skipped":2,"errors":0}
```

### Case 2, after: "quartzchild" in child C

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_C","query":"quartzchild","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 6d5e7d8e
Date: Fri, 11 Dec 2026 07:03:56 GMT
Content-Length: 863

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case2","snippet":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a1\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a2\n","score":1.600000023841858,"tags":["claude_code","session","fallback","harvest-sig:d210c3266da7f5d8"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_C","source_path":"summary://claude/ses_case2","document_id":"DOC_ID","created_at":"2026-12-11T14:03:55.058617+07:00","updated_at":"2026-12-11T14:03:55.058617+07:00"}],"total":1,"query_ms":6}
```

### Case 2, after: "quartzchild" in parent P

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","query":"quartzchild","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 719e70e2
Date: Fri, 11 Dec 2026 07:03:58 GMT
Content-Length: 38

{"results":[],"total":0,"query_ms":1}
```

### Case 2, after: "quartzparent" in parent P (control, must hit)

```
$ curl -si -X POST http://localhost:3199/api/v1/search -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","query":"quartzparent","limit":5}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 003a6569
Date: Fri, 11 Dec 2026 07:04:00 GMT
Content-Length: 867

{"results":[{"id":"DOC_ID","title":"Claude Code Session ses_case2","snippet":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a0\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a1\n","score":1.600000023841858,"tags":["claude_code","session","fallback","harvest-sig:6ceb4d9294b19dd3"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_P","source_path":"summary://claude/ses_case2","document_id":"DOC_ID","created_at":"2026-12-11T14:03:25.000054+07:00","updated_at":"2026-12-11T14:03:55.058617+07:00"}],"total":1,"query_ms":1}
```

### Fetch document of child for ses_case2

```
$ curl -si -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_C","path":"summary://claude/ses_case2"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 9969cac0
Date: Fri, 11 Dec 2026 07:04:02 GMT
Content-Length: 733

{"id":"DOC_ID","title":"Claude Code Session ses_case2","content":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a1\n\n## human (2026-01-01T10:00:00Z)\n\nquartzchild-q2\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzchild-a2\n","source_path":"summary://claude/ses_case2","collection":"sessions","tags":["claude_code","session","fallback","harvest-sig:d210c3266da7f5d8"],"workspace_hash":"PLACEHOLDER_HASH_C","created_at":"2026-12-11T14:03:55+07:00","updated_at":"2026-12-11T14:03:55+07:00"}
```

### Fetch document of p for ses_case2

```
$ curl -si -X POST http://localhost:3199/api/v1/get -H 'Content-Type: application/json'  -d '{"workspace":"PLACEHOLDER_HASH_P","path":"summary://claude/ses_case2"}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Nano-Brain-Version: dev
X-Request-Id: 791d1bc5
Date: Fri, 11 Dec 2026 07:04:04 GMT
Content-Length: 737

{"id":"DOC_ID","title":"Claude Code Session ses_case2","content":"---\nsession_id: ses_case2\nsource: claude_code\nmessage_count: 4\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q0\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a0\n\n## human (2026-01-01T10:00:00Z)\n\nquartzparent-q1\n\n## assistant (2026-01-01T10:00:01Z)\n\nquartzparent-a1\n","source_path":"summary://claude/ses_case2","collection":"sessions","tags":["claude_code","session","fallback","harvest-sig:6ceb4d9294b19dd3"],"workspace_hash":"PLACEHOLDER_HASH_P","created_at":"2026-12-11T14:03:25+07:00","updated_at":"2026-12-11T14:03:55+07:00"}
```

### Case 3: seed one summary document per twin workspace (same session, same title) straight into nanobrain_test

```
$ psql -d nanobrain_test -c "INSERT INTO documents (...) VALUES (<twin 1>, 'Summary: Claude Code Session ses_twin', 'summary://claude/ses_twin', ...)"
INSERT 0 1
$ psql -d nanobrain_test -c "INSERT INTO documents (...) VALUES (<twin 2>, same title and source path ...)"
INSERT 0 1
```

### Case 3: export both with backfill-summaries (first run)

```
$ HOME=/data/smoke/home ./bin/nano-brain --config /data/smoke/config.yml backfill-summaries --output-dir=/data/smoke/out --workspace=PLACEHOLDER_HASH_TWIN_1 2>&1 | tail -4; HOME=/data/smoke/home ./bin/nano-brain --config /data/smoke/config.yml backfill-summaries --output-dir=/data/smoke/out --workspace=PLACEHOLDER_HASH_TWIN_2 2>&1 | tail -4
WARNING: nano-brain server appears to be running on port 3100. Concurrent writes could conflict. Consider stopping the server before backfill.

Found 1 summaries. Written 1 files (0 skipped — identical content, 0 overwritten as new path, 0 failed).
WARNING: nano-brain server appears to be running on port 3100. Concurrent writes could conflict. Consider stopping the server before backfill.

Found 1 summaries. Written 1 files (0 skipped — identical content, 0 overwritten as new path, 0 failed).
```

### Case 3: second run is idempotent

```
$ HOME=/data/smoke/home ./bin/nano-brain --config /data/smoke/config.yml backfill-summaries --output-dir=/data/smoke/out --workspace=PLACEHOLDER_HASH_TWIN_1 2>&1 | tail -3; HOME=/data/smoke/home ./bin/nano-brain --config /data/smoke/config.yml backfill-summaries --output-dir=/data/smoke/out --workspace=PLACEHOLDER_HASH_TWIN_2 2>&1 | tail -3
WARNING: nano-brain server appears to be running on port 3100. Concurrent writes could conflict. Consider stopping the server before backfill.

Found 1 summaries. Written 0 files (1 skipped — identical content, 0 overwritten as new path, 0 failed).
WARNING: nano-brain server appears to be running on port 3100. Concurrent writes could conflict. Consider stopping the server before backfill.

Found 1 summaries. Written 0 files (1 skipped — identical content, 0 overwritten as new path, 0 failed).
```

### Case 3: export folders on disk (the legacy "twin" folder is untouched)

```
$ cd /data/smoke/out && ls -1 && echo '---' && for f in */*; do echo "$f: $(cat "$f")"; done
twin
twin-PLACEHOLDER_TWIN_1
twin-PLACEHOLDER_TWIN_2
---
twin-PLACEHOLDER_TWIN_1/2026-01-01--claude-claude-code-session-ses-twin--PLACEHOLDER_TWIN_1.md: summary written for twin workspace 1
twin-PLACEHOLDER_TWIN_2/2026-01-01--claude-claude-code-session-ses-twin--PLACEHOLDER_TWIN_2.md: summary written for twin workspace 2
twin/2026-01-01--claude-claude-code-session-ses_twin.md: legacy export from an earlier version
```

## Server log (harvest, structured)

```
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_case1","records":16,"owners":2,"records_kept":12,"records_dropped":4,"time":"2026-12-11T14:03:24+07:00","message":"attributed transcript records by cwd"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_case1","workspace":"PLACEHOLDER_HASH_B","segments":1,"omitted_other_workspace":10,"omitted_unattributed":0,"time":"2026-12-11T14:03:24+07:00","message":"persisting segmented transcript"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_case1","workspace":"PLACEHOLDER_HASH_A","segments":1,"omitted_other_workspace":6,"omitted_unattributed":0,"time":"2026-12-11T14:03:24+07:00","message":"persisting segmented transcript"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_case1","records":16,"owners":2,"records_kept":12,"records_dropped":4,"time":"2026-12-11T14:03:55+07:00","message":"attributed transcript records by cwd"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_case2","records":12,"owners":2,"records_kept":8,"records_dropped":4,"time":"2026-12-11T14:03:55+07:00","message":"attributed transcript records by cwd"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_case2","workspace":"PLACEHOLDER_HASH_C","segments":1,"omitted_other_workspace":6,"omitted_unattributed":0,"time":"2026-12-11T14:03:55+07:00","message":"persisting segmented transcript"}
{"level":"info","component":"claudecode-discovery-harvester","component":"claudecode-harvester","session":"ses_case2","workspace":"PLACEHOLDER_HASH_P","segments":1,"omitted_other_workspace":6,"omitted_unattributed":0,"time":"2026-12-11T14:03:55+07:00","message":"persisting segmented transcript"}
```
