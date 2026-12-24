## ADDED Requirements

### Requirement: Raw session documents follow their transcript
The Claude/CCS harvester SHALL update a stored raw document when its transcript renders to a longer text for the same owner. Chunks whose content is unchanged SHALL keep their id and embedding. It SHALL NOT write to the store for a transcript whose rendered text did not grow and whose ownership did not change.

#### Scenario: Append to a stored session
- **WHEN** records are appended to a transcript that is already stored raw
- **THEN** the next cycle makes them searchable, keeps every unchanged chunk row, inserts only new chunks and deletes only vanished ones

#### Scenario: Truncated document from an earlier version
- **WHEN** a stored raw document holds only the start of its transcript and the daemon restarts
- **THEN** later cycles complete it without a manual step

#### Scenario: Large backlog
- **WHEN** a cycle has already inserted its share of chunks
- **THEN** sessions that are already stored wait for the next cycle, and sessions that are not stored yet are still harvested

#### Scenario: Summarized session grows
- **WHEN** records are appended to a transcript whose stored document is an LLM summary
- **THEN** the summarizer is not run again and the summary is unchanged

### Requirement: Subagent documents do not depend on parent churn
A subagent transcript SHALL be attributed from its own records when every conversational record carries a cwd. When the parent is needed but cannot be read consistently, a stored subagent document SHALL be kept unchanged and retried once either file changes, unless its workspace no longer owns every directory it was attributed from.

#### Scenario: Live parent
- **WHEN** a parent transcript grows and its subagent file does not
- **THEN** the subagent's document and chunks are not written

#### Scenario: Unreadable parent, nothing stored
- **WHEN** the parent cannot be read and the subagent has no stored document
- **THEN** only records that carry their own cwd are stored, each in the workspace it attributes to

### Requirement: Oversized lines are unattributed boundaries
A transcript line longer than the parser's limit SHALL be treated as a malformed line and SHALL NOT fail the transcript.

#### Scenario: Oversized line in a transcript
- **WHEN** a transcript contains a line over the limit
- **THEN** the records outside the boundary drop are stored and the file is not read again until it changes

### Requirement: The longest copy of a session is harvested
When several transcript files share one session id, only the largest file that can be opened SHALL be harvested. A file that is smaller than the different file a document was written from SHALL NOT delete or change that document, unless the document holds records of a directory its workspace no longer owns.

#### Scenario: Two profiles hold one session
- **WHEN** two profile directories hold copies of different length
- **THEN** the stored document reflects the longer copy, whatever the scan order, and later cycles write nothing

#### Scenario: The longer copy is lost
- **WHEN** the longer copy is removed or its directory cannot be listed, with or without a restart
- **THEN** every document it stored stays unchanged, in every workspace

#### Scenario: Rewrite in place
- **WHEN** the file a document was written from is rewritten to a shorter one without that owner's records
- **THEN** the owner's document is removed

#### Scenario: Nested workspace registered while only a shorter copy is left
- **WHEN** a stored document holds records of the newly registered workspace
- **THEN** those records leave it, and documents of unaffected owners stay unchanged
