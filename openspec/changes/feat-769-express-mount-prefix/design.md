## Context

Edges are extracted file by file (`extractAndUpsertEdges`), so no extractor can see the mount in `app.js` while parsing `routes/items.js`. Rails already solves the same shape with a workspace pass after the scan (`resolveRubyCrossFileCalls`, run from `scanCollection` and `ReextractEdgesForWorkspace`).

## Decisions

### 1. Workspace pass after extraction, not per-file
Mount composition and the http_call join both need every file's edges. A new `resolveExpressMounts` runs next to `resolveRubyCrossFileCalls` at both call sites, gated on the `express` framework. The algorithm is a pure function in `internal/graph/express_mounts.go` (edges in, edges out) so it is unit-testable without a database; the watcher only does IO. Rejected: extraction-time (no cross-file view), query-time (every read pays, `memory_impact` would need its own copy).

### 2. Mount resolution happens at extraction, composition in the pass
The extractor implements `ImportResolvingExtractor`, so it resolves `import x from './items'` / `require('./items')` to a workspace-relative file with the existing `ResolveImportTarget` (aliases, extension and index probing). It stores that as `mount_file` on the `USE <prefix>` edge. A local identifier (router declared in the same file) is stored as `mount_local`. Nodes of the mount graph are (file, receiver); an imported router means every receiver of the target file (file-level granularity, no per-export tracking).

### 3. Additive keys, the local key stays as the alias
The pass writes derived http edges `GET /api/v1/items/data -> handler` with `local_key`, `mount: "resolved"`, `derived: "express-mount"`. The original `GET /data` edge is untouched, so `memory_flow entry="GET /data"` and #563 suffix lookups behave as before. Full-key nodes never collide. Rejected: replacing the local edge (breaks existing lookups without a flow-builder alias hop).

### 4. Idempotent rebuild
Derived edges are deleted by the `derived` metadata marker and rebuilt in one transaction each pass, so a changed prefix in `app.js` is picked up even though the route file was not re-extracted. The pass runs after the Ruby pass (which deletes all `reconcile` edges).

### 5. Unresolved mounts
A mount is unresolved when the prefix is not a static string, the `use` sits inside a conditional, or the import cannot be resolved. Routes of the target file keep the local key and the original edge is re-upserted with `mount: "unresolved"`. Routes never mounted by anyone (root app, single-file apps) are unchanged and unflagged.

### 6. http_call join
Normalized key = METHOD + path with query/fragment stripped, scheme+host stripped, a leading template-only segment (`${BASE}`) dropped. Segment match: route `:name` matches anything; caller `${...}` / `<var:...>` matches anything; otherwise equal. Among matches only those with the fewest route params survive (static `/items/data` beats `/items/:id`). Equal strings need no edge (same node). Otherwise a `reconcile` edge caller-target -> route key is written, so `memory_impact(in)` from the handler reaches the caller within 3 hops. `BuildFlow` follows integration target -> (reconcile) -> http edge -> handler.

### 7. Handler identity and file-level impact
Route edges target the bare handler name, and `memory_impact` does not expand a source-scoped `file::symbol` node to its bare name, so impact from a handler symbol never reached the route. The extractor therefore stores `handler_ref` (`file::symbol`: the imported module plus exported name, or the route file for a local function) when the handler is a bare identifier. Derived full-key edges target `handler_ref`; member, call and inline handlers keep the bare name. Each route key also gets a derived `imports` edge to the handler's file, so `memory_impact` on the handler file (not just the symbol) reaches the route and its callers. `BuildFlow` also lets a function whose only edge is an integration call (a bare `axios.get`) expand, otherwise a caller with no `calls` edge never reaches the join.

## Known limits
Import aliases without tsconfig paths stay unresolved. Same relative path in two collections of one workspace can cross-wire mounts (pre-existing source_file keying). Dynamic `router.route('/x').get` chains are not extracted today.
