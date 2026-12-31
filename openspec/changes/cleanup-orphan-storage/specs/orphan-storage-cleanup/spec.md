## ADDED Requirements

### Requirement: Delete unused text and vectors on request

`cleanup-orphan-storage` SHALL delete vectors that no embedding uses and text that no document, chunk or vector uses. It SHALL keep everything else.

#### Scenario: Documents were deleted

- **WHEN** 4 of 6 embedded documents have been deleted and the command runs
- **THEN** the 4 unused vectors and their text are gone
- **AND** the other 2 documents keep their text and vectors

#### Scenario: Dry run

- **WHEN** the command runs with `--dry-run`
- **THEN** it prints the counts and deletes nothing

#### Scenario: Database is not migrated

- **WHEN** the database is below migration 36 and the command runs without `--dry-run`
- **THEN** it deletes nothing and exits with an error

### Requirement: Safe beside a running server

The cleanup SHALL NOT delete a vector or text that another transaction is linking again.

#### Scenario: Vector is reused during cleanup

- **WHEN** an open transaction has linked an unused vector to a chunk
- **THEN** the cleanup skips that vector
- **AND** the embedding exists after the transaction commits
