## Context

Edges are extracted file by file (`extractAndUpsertEdges`), so no extractor can see the mount in `app.js` while parsing `routes/items.js`. Rails already solves the same shape with a workspace pass after the scan (`resolveRubyCrossFileCalls`, run from `scanCollection` and `ReextractEdgesForWorkspace`).

## Decisions

### 1. Workspace pass after extraction, not per-file
Mount composition and the http_call join both need every file's edges. A new `resolveExpressMounts` runs next to `resolveRubyCrossFileCalls` at both call sites, gated on the `express` framework. The algorithm is a pure function in `internal/graph/express_mounts.go` (edges in, edges out) so it is unit-testable without a database; the watcher only does IO. Rejected: extraction-time (no cross-file view), query-time (every read pays, `memory_impact` would need its own copy).

### 2. Mount resolution happens at extraction, composition in the pass
The extractor implements `ImportResolvingExtractor`, so it resolves `import x from './items'` / `require('./items')` to a workspace-relative file with the existing `ResolveImportTarget` (aliases, extension and index probing). Each Express file also emits one aggregate `contains` edge (`<file>::<express-registrations>`, metadata `registrations`) listing its routes and mounts: method, path (a root `/` is kept as an empty path, a dynamic mount prefix is kept with `dynamic`), receiver, handler, `mount_file` / `mount_local`, `conditional`. One aggregate per file is deliberate: `graph_edges` identity is (source, target, type) and ignores the file, so per-route edges from two routers with the same local path and handler name (`router.get('/data', ctrl.list)`) collapse into one row and a mounted URL would vanish. The legacy per-route edges are emitted exactly as before. Nodes of the mount graph are (file, receiver); an imported router means every receiver of the target file (file-level granularity, no per-export tracking).

### 3. Additive keys, the local key stays as the alias
The pass writes derived http edges `GET /api/v1/items/data -> handler` with `local_key`, `mount: "resolved"`, `derived: "express-mount"`. The original `GET /data` edge is untouched, so `memory_flow entry="GET /data"` and #563 suffix lookups behave as before. Full-key nodes never collide. Rejected: replacing the local edge (breaks existing lookups without a flow-builder alias hop).

### 4. Idempotent rebuild
Derived edges are deleted by the `derived` metadata marker and rebuilt in one transaction each pass, so a changed prefix in `app.js` is picked up even though the route file was not re-extracted. The pass runs after the Ruby pass (which deletes all `reconcile` edges).

### 5. Unresolved mounts and the alias flag
A mount is unresolved when the prefix is not a static string or the `use` sits inside a conditional. Unresolved ancestry propagates: a route under a static child mount of a dynamic parent is flagged too and gets no shorter, wrong URL (a prefix walk that reaches a node with only unresolved incoming mounts does not treat it as a root). Such routes keep the local key and the legacy edge is re-upserted with `mount: "unresolved"`. A route reachable only under mount prefixes gets its legacy edge flagged `mount: "aliased"`; direct lookups of the local key still work, but caller flows skip aliased edges so a caller of `/data` does not land in a router mounted at `/items`. Routes never mounted by anyone are unchanged and unflagged. Derived prefixes are capped at 64 per route (capped routes are flagged unresolved).

### 5b. Upgrade path
Workspaces indexed before this change have routes but no registration aggregates, and unchanged files skip extraction. Detecting the stale files from their edges is not reliable (a mount-only file such as `router.use(child)` leaves no http edge), so the workspace carries a durable extraction version: a `contains` edge from the sentinel file `<express-extraction-version>` with metadata `{kind: "express_extraction_version", version: N}`, kept across orphan sweeps. When it is missing or behind, the mount pass runs one full re-extraction (`reextractEdges`). The version is recorded only when that run was complete: every admitted file was read, the walk finished and the context was live. Extraction and persistence errors count too: `extractAndUpsertEdges` returns its error and the re-extraction treats any failing file as incomplete (normal per-file indexing still ignores it). A failed or partial attempt records nothing and is retried on a later pass with exponential backoff (1m, 2m, 4m ... capped at 1h per workspace), logging each failing path at warn level. A fresh workspace pays one extra re-extraction on its first pass, unless a complete `ReextractEdgesForWorkspace` already recorded the version.

### 5c. Mount forms and exhausted walks (review round 2)
- `use(router)` with one argument is a static empty-prefix mount, so a prefixless parent passes its own prefix down to the child.
- A dynamic prefix on a same-file router is kept as a mount and flagged `unresolved`, like an imported one.
- A prefix walk that hits a cycle or the depth limit reports unresolved ancestry instead of silently returning nothing.
- A caller segment that mixes literals and wildcards (`foo-${id}`, `${name}.png`) must agree with the route on the literal prefix, suffix and in-between text; a pure wildcard still guesses at a static segment, a `:param` swallows either.

### 5c-1. Known limit: `use(x, router)`
`app.use(x, router)` is syntactically the same whether `x` is a middleware or a prefix held in a variable. The extractor keeps it as a dynamic mount, so the child's routes keep their local key flagged `mount: "unresolved"` (the documented fallback) and stay joinable there. The flag is how consumers tell the key is a guess. A derived route whose key and handler equal a router-local edge is served by that edge, which is then not flagged aliased. A mount cycle branch contributes no prefix, so a router with a known mount and a dead cycle branch is not made reachable at its local key.

### 5d. Writing derived edges
Derived rows are inserted with `ON CONFLICT DO NOTHING`. The edge identity ignores the source file, so on a clash with a real edge (same key and handler registered in the app file and under a mount) the real edge keeps its metadata and its owner file, and the next pass deleting marker-tagged rows cannot take it away. Only the legacy `mount` flag update still goes through the upsert, because that is a deliberate edit of an edge the extractor owns.

### 5e. Cost
The pass runs once per workspace per watcher tick, after all scans and contextual re-extraction of that tick (`processDirty`, `processAll`); `scanCollection` and `ReextractEdgesForWorkspace` still run it themselves for direct callers. Mounts are indexed by target file and by local router name, prefix walks are memoized per (file, receiver), and callers are matched only against routes bucketed by method and segment count.

### 6. http_call join
Normalized key = METHOD + path with query/fragment stripped, scheme+host stripped, a leading template-only segment (`${BASE}`) dropped. Segment match: route `:name` matches anything; caller `${...}` / `<var:...>` matches anything; otherwise equal. Among matches only those with the fewest route params survive (static `/items/data` beats `/items/:id`). Equal strings need no edge (same node). Otherwise a `reconcile` edge caller-target -> route key is written, so `memory_impact(in)` from the handler reaches the caller within 3 hops. `BuildFlow` follows integration target -> (reconcile) -> http edge -> handler.

### 7. Handler identity and file-level impact
Route edges target the bare handler name, and `memory_impact` does not expand a source-scoped `file::symbol` node to its bare name, so impact from a handler symbol never reached the route. The extractor therefore stores `handler_ref` (`file::symbol`: the imported module plus exported name, or the route file for a local function) when the handler is a bare identifier. Derived full-key edges target `handler_ref`; member, call and inline handlers keep the bare name. Each route key also gets a derived `imports` edge to the handler's file, so `memory_impact` on the handler file (not just the symbol) reaches the route and its callers. `BuildFlow` also lets a function whose only edge is an integration call (a bare `axios.get`) expand, otherwise a caller with no `calls` edge never reaches the join.

## Known limits
Import aliases without tsconfig paths stay unresolved. Same relative path in two collections of one workspace can cross-wire mounts (pre-existing source_file keying). Dynamic `router.route('/x').get` chains are not extracted today.
