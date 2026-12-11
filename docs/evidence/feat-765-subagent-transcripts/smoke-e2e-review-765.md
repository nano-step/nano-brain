# Post-review smoke test

2026-12-11. The listener check for port 3199 was empty before launch; the server used an isolated HOME, an explicit temporary Claude projects directory, and the `nanobrain_test` database. It was stopped after the test. Paths and workspace hashes are redacted below.

The `agent-stays` records carry no cwd and inherit the unambiguous parent owner. The `agent-cross` records cross from alpha to beta. Each query asserted one result only in its owner and checked parent and agent provenance tags.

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
{"results":[{"id":"32aad72c-c073-4910-94a8-e2505e374488","title":"Claude Code Session parent/subagent/agent-stays","snippet":"---\nsession_id: parent/subagent/agent-stays\nsource: claude_code\nmessage_count: 8\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 0\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 1\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 2\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 3\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 4\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 5\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 6\n\n## human (2026-01-01T10:00:00Z)\n\nstayalpha 7\n","score":3.200000047683716,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-stays","harvest-sig:whole"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/parent/subagent/agent-stays","document_id":"8b07af62-2333-45c9-8ddf-b254dce6277f","created_at":"2026-12-11T15:46:26.675106+07:00","updated_at":"2026-12-11T15:46:26.675106+07:00"}],"total":1,"query_ms":5}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"stayalpha","limit":20}'
{"results":[],"total":0,"query_ms":0}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"crossalpha","limit":20}'
{"results":[{"id":"5a27b995-19bf-4e6b-91c5-6d412020e046","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 0\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 1\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossalpha 5\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:17266cc8f87a873f"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_A","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"46a6e34b-6bd2-43ed-8379-ad1cde4af921","created_at":"2026-12-11T15:46:26.645868+07:00","updated_at":"2026-12-11T15:46:26.645868+07:00"}],"total":1,"query_ms":2}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"crossalpha","limit":20}'
{"results":[],"total":0,"query_ms":1}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_B","query":"crossbeta","limit":20}'
{"results":[{"id":"8db50458-5a18-4a69-8d80-508c6673e735","title":"Claude Code Session parent/subagent/agent-cross","snippet":"---\nsession_id: parent/subagent/agent-cross\nsource: claude_code\nmessage_count: 6\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 2\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 3\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 4\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 5\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 6\n\n## human (2026-01-01T10:00:00Z)\n\ncrossbeta 7\n","score":2.4000000953674316,"tags":["claude_code","session","fallback","parent-session:parent","agent:agent-cross","harvest-sig:a01025dcd6e69b44"],"collection":"sessions","workspace_hash":"PLACEHOLDER_HASH_B","source_path":"summary://claude/parent/subagent/agent-cross","document_id":"99b10409-a8a1-4e34-9577-eeade5c0c383","created_at":"2026-12-11T15:46:26.645868+07:00","updated_at":"2026-12-11T15:46:26.645868+07:00"}],"total":1,"query_ms":3}
```

```text
curl -sS -X POST http://127.0.0.1:3199/api/v1/search -H 'X-Requested-With: nano-brain-ui' -H 'Content-Type: application/json' -d '{"workspace":"PLACEHOLDER_HASH_A","query":"crossbeta","limit":20}'
{"results":[],"total":0,"query_ms":24}
```

<!-- smoke requests -->
