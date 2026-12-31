## ADDED Requirements

### Requirement: Vector search fills its result limit inside one workspace

Vector search scoped to a workspace SHALL return as many rows as requested when a workspace at or below the exact-scan size has that many matching embeddings, however many nearer embeddings other workspaces hold. Above that size the index scan SHALL continue past its first candidates until enough rows match or pgvector's scan limits are reached.

#### Scenario: Another workspace crowds the query

- **WHEN** another workspace holds 300 embeddings nearer to the query than any in the searched workspace
- **AND** the searched workspace holds 30 matching embeddings
- **THEN** a search for 20 results returns 20 rows from the searched workspace

#### Scenario: Search with tags

- **WHEN** the same search also filters by a tag that all 30 embeddings have
- **THEN** it returns 20 rows

### Requirement: Vector results are ordered by score

Vector search SHALL return rows by descending score, with the chunk ID as tie-breaker.

#### Scenario: Relaxed index order

- **WHEN** the index returns rows slightly out of order
- **THEN** the caller still receives them by descending score

#### Scenario: Stored zero vector

- **WHEN** a workspace holds an embedding with all components zero
- **THEN** the search leaves it out instead of returning a NaN score
