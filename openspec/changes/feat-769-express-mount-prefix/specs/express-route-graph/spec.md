## ADDED Requirements

### Requirement: Routes keyed by full mounted path
With the express framework detected, the indexer SHALL write an http edge keyed by the full mounted path for every route reachable through resolvable `use(prefix, router)` mounts, recursing through nested mounts.

#### Scenario: Colliding local paths stay distinct
- **WHEN** an items router and a users router both declare `router.get('/data')` and are mounted at `/api/v1/items` and `/api/v1/users`
- **THEN** `GET /api/v1/items/data` and `GET /api/v1/users/data` are distinct nodes and `memory_flow` for each returns only its own handler

#### Scenario: Unmounted apps keep their keys
- **WHEN** a file declares routes and no mount targets it
- **THEN** its edges are unchanged and carry no `mount` flag

#### Scenario: Unresolvable mount
- **WHEN** the prefix is dynamic, the `use` is conditional, or the router import cannot be resolved
- **THEN** the router-local key is kept and the edge is flagged `mount: "unresolved"`

#### Scenario: Router-local key still resolves
- **WHEN** a client asks `memory_flow` for the router-local key
- **THEN** it resolves as before

### Requirement: http_call callers join route nodes
#### Scenario: Param route matches template caller
- **WHEN** a route `GET /api/v1/items/:id` exists and a caller targets `GET /api/v1/items/${id}?x=1`
- **THEN** a reconcile edge joins them and `memory_impact` (direction in, depth <= 3) on the handler lists the caller

#### Scenario: Handler file and handler symbol both reach callers
- **WHEN** `memory_impact` (direction in, depth <= 3) runs on the handler's file or on its `file::symbol`
- **THEN** the route key and the calling function are listed

#### Scenario: Flow continues into the handler
- **WHEN** `memory_flow` starts at a function that calls a mounted route URL
- **THEN** the chain continues from the integration node into that route's handler

#### Scenario: Prefixless use passes the parent mount down
- GIVEN `app.use('/api', index)` and, in the index router, `router.use(child)`
- WHEN the child router defines `GET /x`
- THEN the route is keyed `GET /api/x`

#### Scenario: Dynamic prefix on a same-file router
- GIVEN `app.use(prefix, router)` where `router` is declared in the same file
- THEN its routes keep the router-local key and are flagged `mount: "unresolved"`

#### Scenario: Mount cycle or depth limit
- WHEN a route is only reachable through a mount cycle or a chain deeper than the limit
- THEN the route keeps its local key and is flagged `mount: "unresolved"`

#### Scenario: Template segment with literal text
- GIVEN the caller `/items/foo-${id}`
- THEN it joins `GET /items/foo-123` and does not join `GET /items/bar-123`

#### Scenario: Upgrade of a pre-existing index
- GIVEN a workspace indexed before registrations existed, including an unchanged prefixless mount-only router file
- WHEN the mount pass runs
- THEN the workspace is fully re-extracted once and the nested routes get their mounted keys
- AND if that re-extraction was incomplete (an unreadable file, an interrupted walk) it is retried on a later pass

#### Scenario: Derived edges never replace real edges
- GIVEN a real edge with the same source, target and type as a derived route edge
- THEN the real edge keeps its metadata and owner file across repeated passes and across deletion of the router file's edges
