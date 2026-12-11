### MODIFIED Requirements

### Requirement: Transcript records attribute to workspaces by cwd
The Claude/CCS harvester SHALL attribute every transcript record to the registered workspace whose root tree contains the record's cwd, choosing the deepest root when several contain it, and SHALL persist a record only into the workspace it attributes to.

#### Scenario: Single cwd is unchanged
- **WHEN** every record of a transcript has the same cwd inside one registered workspace
- **THEN** the whole transcript is persisted to that workspace with no segmentation metadata

#### Scenario: Subdirectories belong to the workspace
- **WHEN** a transcript moves between a workspace root and its subdirectories
- **THEN** the whole transcript is persisted to that workspace and the moves are not boundaries

#### Scenario: Move between two workspaces
- **WHEN** a transcript starts in workspace A and moves to workspace B
- **THEN** A receives only the records attributed to A, B receives only the records attributed to B, and the 2 conversational records on each side of the move are dropped

#### Scenario: Nested workspaces
- **WHEN** workspace A contains a registered workspace A2 and a cwd is inside A2
- **THEN** the records attribute to A2 and not to A

#### Scenario: cwd outside every workspace
- **WHEN** a segment's cwd is inside no registered workspace
- **THEN** its records are dropped, and a transcript with no attributable cwd persists nothing

#### Scenario: Records without a cwd
- **WHEN** a record has no cwd
- **THEN** it attaches to the previous segment, or to the first segment at the start of the transcript, and a transcript with no cwd at all is persisted only to the sole workspace of its leaf

### Requirement: Dropped records are auditable
#### Scenario: Provenance of a segmented document
- **WHEN** a transcript is persisted in part
- **THEN** the document metadata records the persisted line ranges, kept and boundary-dropped counts and the number of records omitted for other workspaces and for no workspace, without naming or locating any other workspace

### Requirement: Symlinks, case and Unicode do not change attribution
#### Scenario: Symlinked root
- **WHEN** a workspace is registered through a symlink and a transcript records the real path of a subdirectory
- **THEN** the records attribute to that workspace
