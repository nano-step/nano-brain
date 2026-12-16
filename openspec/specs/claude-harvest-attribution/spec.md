# claude-harvest-attribution Specification

## Purpose
TBD - created by archiving change fix-claude-malformed-boundary. Update Purpose after archive.
## Requirements
### Requirement: Malformed transcript lines are unattributed boundaries
When the Claude/CCS harvester parses a transcript for attribution, a complete line that is not valid JSON or has no `type` SHALL become a placeholder at its position that attributes to no workspace. The placeholder SHALL be a segment boundary on both sides, so the existing 2-record boundary drop applies. A record without a cwd that follows a placeholder SHALL NOT take the owner from before the placeholder. Placeholders SHALL never be rendered and SHALL NOT count as messages.

#### Scenario: Malformed line at a workspace move
- **WHEN** a transcript has records in workspace A, then a malformed line, then records without a cwd, then records in workspace B
- **THEN** A's document contains no record from after the malformed line, B's document contains no record from before it, and up to 2 conversational records on each side of the malformed line are dropped

#### Scenario: Malformed line inside a single-owner run
- **WHEN** every valid record of a transcript is in workspace A and one line in the middle is malformed
- **THEN** A's document keeps every record except up to 2 conversational records on each side of the malformed line, and its provenance records the drops

#### Scenario: Malformed line before the first cwd
- **WHEN** records without a cwd come before a malformed line and the first record with a cwd comes after it
- **THEN** those leading records are not persisted to any workspace

#### Scenario: Trailing incomplete line
- **WHEN** the last line of a transcript has no terminating newline when it is read and is not valid JSON
- **THEN** it is not a placeholder and not a boundary, even if a newline is appended after it was read, and the transcript is parsed again once its size or modification time changes

#### Scenario: Valid unterminated last line
- **WHEN** the last line of a transcript has no terminating newline and is valid JSON with a `type`
- **THEN** it is kept as a record

#### Scenario: Only placeholders remain
- **WHEN** every non-blank line of a transcript is malformed
- **THEN** nothing is persisted for it and every document already stored under its session id, including one stored from another copy, is left unchanged

#### Scenario: Placeholder without any real cwd
- **WHEN** no record of a transcript carries a cwd and at least one line is malformed
- **THEN** nothing new is persisted for it and every document already stored under its session id is left unchanged

#### Scenario: A malformed line never deletes a stored document
- **WHEN** a transcript that contains a malformed line yields no share for a workspace that already holds a document of it, for example a short session whose records all fall inside the boundary drop or a subagent child whose surviving records have no attributable cwd
- **THEN** that document is left unchanged, with the same id and content

#### Scenario: Subagent child after a malformed line
- **WHEN** a subagent child has a malformed line followed by records without a cwd and its parent belongs to one workspace
- **THEN** those records do not inherit the parent's cwd until a later child record carries a cwd

#### Scenario: Message count excludes placeholders
- **WHEN** a transcript with a malformed line is persisted whole
- **THEN** the stored message count counts only parsed records

#### Scenario: Other parsers are unchanged
- **WHEN** a transcript is read through the session source reader or as a subagent's parent
- **THEN** malformed lines are handled as before, the reader never sees a placeholder, and the parent parse still fails on any malformed line

