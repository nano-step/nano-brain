# express-route-graph Specification

## Purpose
TBD - created by archiving change fix-flow-notify-after-mounts. Update Purpose after archive.
## Requirements
### Requirement: Flow materialization is notified after the Express mount pass
The watcher SHALL notify flow materialization for a workspace only when an Express mount pass for that workspace returns, at most once per return, and only if a file of the workspace was indexed since the last notification, so composed full-path route edges committed by the pass are visible to the materializer. A tick that indexes no file SHALL NOT notify.

#### Scenario: Fresh index sees composed routes
- **WHEN** a workspace with an app file mounting a router at `/api/v1` and a router defining `GET /items/data` is indexed for the first time
- **THEN** the single flow notification for that tick happens after the `GET /api/v1/items/data` route edge is committed

#### Scenario: Reset and reindex
- **WHEN** the workspace is reset and indexed again
- **THEN** the single flow notification for that tick happens after the composed route edge is committed again

#### Scenario: One notification per tick
- **WHEN** a tick indexes several files of one workspace
- **THEN** flow materialization is notified exactly once for that workspace

#### Scenario: Unchanged tick
- **WHEN** a tick indexes no file of a workspace
- **THEN** flow materialization is not notified for it

#### Scenario: Workspace without Express
- **WHEN** a workspace with no Express framework has changed files
- **THEN** it is notified exactly once for the tick, at the end of the mount pass call

#### Scenario: Failed mount transaction
- **WHEN** the Express mount pass fails to commit its derived edges
- **THEN** the tick still notifies exactly once, and a later tick that indexes a file notifies once after a successful pass

