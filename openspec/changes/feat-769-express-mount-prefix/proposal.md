## Why

With `flow.enabled: true`, Express routes are stored under their router-local key (`GET /data`) while JS `http_call` edges point at the full URL (`GET /api/v1/items/data`). The two never meet, so `memory_impact` cannot reach callers in another repo, and two routers that both declare `router.get('/data', ...)` collapse into one node whose `memory_flow` chain contains both handlers. #563 only added a read-time suffix lookup, which cannot disambiguate colliding paths and is not used by `memory_impact`/`memory_graph`. This is the write-path follow-up (#769).

## What Changes

- Express extractor records mounts: `app.use(prefix, X)` / `router.use(prefix, X)` become `USE <prefix>` http edges with metadata (`receiver`, resolved target file via the existing `ImportContext`, or local receiver name, `dynamic`/`conditional` flags). Route edges gain a `receiver` metadata field.
- New workspace-level post-extraction pass composes mounts (nested, multiple parents) and writes derived http edges keyed by the full mounted path. The router-local edge is kept as the alias (existing lookups keep working); derived edges carry `local_key`.
- Unresolvable mounts (dynamic prefix, conditional `use`, unresolvable import) keep the router-local key and flag the original edge `mount: "unresolved"`.
- Same pass joins `http_call` integration edges to route keys: query string stripped, `:param` matches `${...}` / `<var:...>` / literal segments, base URL stripped. Non-identical keys get a `reconcile` edge caller-target -> route key.
- `flow.BuildFlow` continues from an integration leaf into the joined handler.

## Capabilities

### Modified Capabilities
- `express-route-graph`: routes keyed by full mounted path, callers joined
- `flow-visualization`: caller flows continue into the handler

## Impact

- `internal/graph/express_extractor.go`, new `internal/graph/express_mounts.go` (pure composition + join), `internal/flow/builder.go`, `internal/watcher/watcher.go`.
- Risk (high-risk lane, search-quality gate): extra route nodes appear next to the legacy local key; mitigated by keeping the legacy key as the alias and by deriving everything in one idempotent, marker-deleted pass.
- Out of scope, follow-up: Nuxt server routes (file-based, no mounts), NestJS/Rails/Go routers, per-receiver export resolution for imported routers.
