# Subagent smoke test

2026-12-11. Test server on 3199, test database `nanobrain_test`, isolated HOME and a temporary explicit projects directory. The listener check was empty before launch; the server was stopped after the run. Paths and workspace hashes below are replaced with placeholders.

The first attempt called harvest before its runner had started and returned `no harvesters configured`; it stopped cleanly. The successful rerun waited for the harvester startup log before making requests.

## Requests and responses

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/init -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"root_path":"/data/feat-765/workspaces/alpha"}'
{"workspace_hash":"PLACEHOLDER_HASH_A","root_path":"/data/feat-765/workspaces/alpha","name":"alpha","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_A\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/init -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"root_path":"/data/feat-765/workspaces/beta"}'
{"workspace_hash":"PLACEHOLDER_HASH_B","root_path":"/data/feat-765/workspaces/beta","name":"beta","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_B\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
curl -sS -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
{"harvested":4,"skipped":0,"errors":0}
```

Each search used `curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '<request>'`. The following are the responses, with response snippets abbreviated for readability; their result counts and provenance tags are unaltered.

| Request (`workspace`, `query`, `limit: 20`) | Response |
|---|---|
| `PLACEHOLDER_HASH_A`, `stayalpha` | `{"results":[{"title":"Claude Code Session parent/subagent/agent-stays","tags":["claude_code","session","fallback","parent-session:parent","agent:agent-stays","harvest-sig:whole"],"source_path":"summary://claude/parent/subagent/agent-stays"}],"total":1}` |
| `PLACEHOLDER_HASH_B`, `stayalpha` | `{"results":[],"total":0,"query_ms":1}` |
| `PLACEHOLDER_HASH_A`, `crossalpha` | `{"results":[{"title":"Claude Code Session parent/subagent/agent-cross","tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:155e263fb7d34b90"],"source_path":"summary://claude/parent/subagent/agent-cross"}],"total":1}` |
| `PLACEHOLDER_HASH_B`, `crossalpha` | `{"results":[],"total":0,"query_ms":0}` |
| `PLACEHOLDER_HASH_B`, `crossbeta` | `{"results":[{"title":"Claude Code Session parent/subagent/agent-cross","tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:496767900a0966aa"],"source_path":"summary://claude/parent/subagent/agent-cross"}],"total":1}` |
| `PLACEHOLDER_HASH_A`, `crossbeta` | `{"results":[],"total":0,"query_ms":1}` |

The source fixture had eight records in each side of the crossing. The alpha result contained records 0–5 and the beta result records 2–7, confirming two boundary records dropped on each side.

## Full requests and responses from the final run

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/init -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"root_path":"/data/feat-765/workspaces/alpha"}'
{"workspace_hash":"PLACEHOLDER_HASH_A","root_path":"/data/feat-765/workspaces/alpha","name":"alpha","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_A\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/init -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"root_path":"/data/feat-765/workspaces/beta"}'
{"workspace_hash":"PLACEHOLDER_HASH_B","root_path":"/data/feat-765/workspaces/beta","name":"beta","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_B\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
{"harvested":4,"skipped":0,"errors":0}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"stayalpha","limit":20}'
{"results":[{"id":"0c535175-4250-4c8a-b2ca-c6398b07c751","title":"Claude Code Session parent/subagent/agent-stays","snippet":"---\nsession_id: parent/subagent/agent-stays\nsource: claude_code\nmessage_count: 8\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 0\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 1\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 2\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 3\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 4\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 5\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 6\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 7\n","score":3.200000047683716,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-stays","harvest-sig:whole"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/parent/subagent/agent-stays","document_id":"5e1bec64-ebf9-4bac-a68b-e54c763ecb0b","created_at":"2026-12-11T15:26:58.014017+07:00","updated_at":"2026-12-11T15:26:58.014017+07:00"}],"total":1,"query_ms":1}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"stayalpha","limit":20}'
{"results":[],"total":0,"query_ms":0}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"crossalpha","limit":20}'
{"results":[{"id":"78650539-0100-4dcb-972f-9bb76b44cf01","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 0\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 1\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 5\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:312193e7602dcb7e"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"b6622c5e-6969-4b3e-90df-f85df890b9e0","created_at":"2026-12-11T15:26:58.004174+07:00","updated_at":"2026-12-11T15:26:58.004174+07:00"}],"total":1,"query_ms":0}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"crossalpha","limit":20}'
{"results":[],"total":0,"query_ms":3}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"crossbeta","limit":20}'
{"results":[{"id":"7e409b48-2a99-4c90-bf7c-14dfc0a59a59","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 5\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 6\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 7\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:cddffe71936439f7"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_B","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"e9406d57-1236-4d85-b997-9d9fed5cd36f","created_at":"2026-12-11T15:26:58.004174+07:00","updated_at":"2026-12-11T15:26:58.004174+07:00"}],"total":1,"query_ms":0}
```

```text
$ curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"crossbeta","limit":20}'
{"results":[],"total":0,"query_ms":0}
```

<!-- smoke requests -->
