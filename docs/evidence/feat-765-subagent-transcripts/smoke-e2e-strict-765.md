# Strict parent attribution smoke

2026-12-11. The test used an isolated HOME, a temporary explicit projects directory, `nanobrain_test`, and port 3199 after checking the port was free. The owned server was stopped afterward; filesystem paths and workspace hashes below are placeholders.

One cwd-less child initially inherited its single-owner parent, an explicitly attributed child crossed workspaces, and an unrelated JSONL file was ignored. After appending a second workspace to the parent, the inherited child disappeared from both workspaces while the explicit child's isolated segments remained searchable.

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/init -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"root_path":"/data/feat-765/workspaces/alpha"}'
{"workspace_hash":"PLACEHOLDER_HASH_A","root_path":"/data/feat-765/workspaces/alpha","name":"alpha","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_A\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/init -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"root_path":"/data/feat-765/workspaces/beta"}'
{"workspace_hash":"PLACEHOLDER_HASH_B","root_path":"/data/feat-765/workspaces/beta","name":"beta","agents_snippet":"## nano-brain Access\n\nnano-brain workspace: PLACEHOLDER_HASH_B\nnano-brain is accessed via CLI: `npx nano-brain \u003ccommand\u003e`."}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
{"harvested":4,"skipped":0,"errors":0}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"stayalpha","limit":20}'
{"results":[{"id":"2bff29fd-2b74-4439-b6d9-c2d32c0c8049","title":"Claude Code Session parent/subagent/agent-stays","snippet":"---\nsession_id: parent/subagent/agent-stays\nsource: claude_code\nmessage_count: 8\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 0\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 1\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 2\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 3\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 4\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 5\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 6\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 7\n","score":3.200000047683716,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-stays","harvest-sig:whole"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/parent/subagent/agent-stays","document_id":"767fa088-2c73-4192-a449-a0e4e07e6243","created_at":"2026-12-11T16:01:42.313605+07:00","updated_at":"2026-12-11T16:01:42.313605+07:00"}],"total":1,"query_ms":4}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"stayalpha","limit":20}'
{"results":[],"total":0,"query_ms":1}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"crossalpha","limit":20}'
{"results":[{"id":"0864d7a3-d73a-4d1c-9ed4-29c93502671f","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 0\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 1\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 5\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:6fe1de71a9b0f4d5"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"ea21979f-ede3-4806-8710-a7ee6ead1d3f","created_at":"2026-12-11T16:01:42.297483+07:00","updated_at":"2026-12-11T16:01:42.297483+07:00"}],"total":1,"query_ms":1}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"crossalpha","limit":20}'
{"results":[],"total":0,"query_ms":5}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"crossbeta","limit":20}'
{"results":[{"id":"42d346d8-0318-430e-94d1-940249ae02bf","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 5\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 6\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 7\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:14234ffd2f76a3a5"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_B","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"d477ffb2-ea55-45fb-905d-f50dff9b267a","created_at":"2026-12-11T16:01:42.297483+07:00","updated_at":"2026-12-11T16:01:42.297483+07:00"}],"total":1,"query_ms":0}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"crossbeta","limit":20}'
{"results":[],"total":0,"query_ms":0}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"unrelated","limit":20}'
{"results":[],"total":0,"query_ms":1}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/harvest -H 'X-Requested-With: nano-brain-ui'
{"harvested":2,"skipped":3,"errors":0}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"stayalpha","limit":20}'
{"results":[],"total":0,"query_ms":1}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"stayalpha","limit":20}'
{"results":[],"total":0,"query_ms":1}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"crossalpha","limit":20}'
{"results":[{"id":"0864d7a3-d73a-4d1c-9ed4-29c93502671f","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 0\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 1\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 5\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:6fe1de71a9b0f4d5"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"ea21979f-ede3-4806-8710-a7ee6ead1d3f","created_at":"2026-12-11T16:01:42.297483+07:00","updated_at":"2026-12-11T16:01:42.297483+07:00"}],"total":1,"query_ms":0}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"crossbeta","limit":20}'
{"results":[{"id":"42d346d8-0318-430e-94d1-940249ae02bf","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 5\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 6\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 7\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:14234ffd2f76a3a5"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_B","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"d477ffb2-ea55-45fb-905d-f50dff9b267a","created_at":"2026-12-11T16:01:42.297483+07:00","updated_at":"2026-12-11T16:01:42.297483+07:00"}],"total":1,"query_ms":1}
```

<!-- smoke requests -->
