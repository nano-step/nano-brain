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
