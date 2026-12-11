## ADDED Requirements

### Requirement: Workspace-isolated subagent transcripts

The harvester SHALL ingest nested Claude subagent transcripts using the same ownership and transactional reconciliation as parent transcripts.

#### Scenario: Cross-workspace subagent

- **WHEN** a subagent transcript crosses registered workspace roots
- **THEN** each workspace receives only its attributed records after the boundary exclusion.

#### Scenario: Unknown parent attribution

- **WHEN** a cwd-less record cannot be attributed to its parent at that point
- **THEN** the record is dropped.
