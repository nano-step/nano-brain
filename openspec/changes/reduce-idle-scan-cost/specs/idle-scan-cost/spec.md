## ADDED Requirements

### Requirement: The Ruby cross-file pass runs only after a graph change
A scan SHALL run the Ruby cross-file pass of a Rails collection only when no pass has committed for it in this process, or when graph rows of its workspace were extracted or deleted, or an explicit re-extraction ended, since that pass began. An explicit re-extraction SHALL always run it.

#### Scenario: Unchanged rescan
- **WHEN** a scan finds no changed file
- **THEN** it writes no graph edge

#### Scenario: Ruby file edited or deleted
- **WHEN** a `.rb` file is edited, deleted or becomes ignored
- **THEN** the scan runs the pass and the edges reflect the change

#### Scenario: Class in another language or collection
- **WHEN** a type is added in a non-Ruby file or in another collection of the workspace
- **THEN** the next scan of the Rails collection runs the pass

#### Scenario: Failed pass
- **WHEN** a pass does not commit
- **THEN** the next scan runs it again

#### Scenario: Unreadable file or directory
- **WHEN** a pass cannot read an existing file or directory
- **THEN** it logs one warning and the next scan runs it again

#### Scenario: Change during a pass
- **WHEN** a file is indexed while a pass is running
- **THEN** the next scan runs the pass again

#### Scenario: Explicit re-extraction
- **WHEN** an explicit re-extraction ends
- **THEN** the next scan runs the pass, and the scan after it writes no graph edge

### Requirement: The Ruby cross-file pass reads only indexed files
The pass SHALL read a `.rb` file only if a scan would index it.

#### Scenario: Vendored Ruby file
- **WHEN** a Rails app has `.rb` files under `vendor/` or a gitignored directory
- **THEN** no graph edge has one of them as its source file

### Requirement: An ignored directory is purged once
A scan SHALL purge the rows below an ignored directory once per process, and again after a failed purge, after the directory was admitted, or after a writer may have added rows below it.

#### Scenario: Second scan
- **WHEN** a scan meets an ignored directory that an earlier scan purged
- **THEN** it sends no delete for it

#### Scenario: Ignored, un-ignored and ignored again
- **WHEN** a directory is ignored again after being indexed
- **THEN** its rows are purged again

#### Scenario: Late code summary
- **WHEN** a code summary is stored after its source directory was ignored and purged
- **THEN** the next scan deletes it

#### Scenario: Code summary of an indexed file
- **WHEN** a code summary is stored for a file outside every ignored directory
- **THEN** the next scan sends no delete for the ignored directories

#### Scenario: Failed purge
- **WHEN** a purge fails
- **THEN** the next scan retries it

### Requirement: Materialization shares one edge index
Flow materialization SHALL build the edge index once per run, and each flow SHALL equal the one `BuildFlow` returns for the same edges and entry.

#### Scenario: Many entries
- **WHEN** a workspace with many entry points is materialized
- **THEN** every flow is the same as with an index built for that entry alone
