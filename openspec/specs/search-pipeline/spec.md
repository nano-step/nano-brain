## Purpose

How search queries are parsed, matched and ordered.
## Requirements
### Requirement: FTS5 query sanitization
The `searchFTS` function SHALL sanitize user queries before passing them to FTS5 `MATCH`. All user-provided query strings MUST be treated as literal search text, never as FTS5 syntax.

#### Scenario: Query containing hyphenated words
- **WHEN** user searches for `nano-brain`
- **THEN** the search treats the entire hyphenated term as a literal phrase, not as `opencode NOT memory`

#### Scenario: Query containing FTS5 column names
- **WHEN** user searches for `memory architecture`
- **THEN** the search treats `memory` as a search term, not as a column reference
- **THEN** no `no such column` error is thrown

#### Scenario: Query containing FTS5 operators
- **WHEN** user searches for `AND OR NOT NEAR`
- **THEN** the search treats these as literal words, not as FTS5 boolean operators

#### Scenario: Query containing double quotes
- **WHEN** user searches for `he said "hello"`
- **THEN** internal double quotes are escaped and the search completes without SQL error

#### Scenario: Empty or whitespace-only query
- **WHEN** user searches for `   ` or empty string
- **THEN** the search returns an empty result set without error

#### Scenario: Normal multi-word query
- **WHEN** user searches for `sqlite vector search`
- **THEN** the search returns documents containing those terms, ranked by BM25 relevance

### Requirement: Stable result ordering on tied scores

The search pipeline (`internal/search/rrf.RRFMerge` and `internal/search/recency.ApplyRecencyBoost`) SHALL produce a deterministic result order when multiple results have mathematically identical scores. When two or more results have equal RRF scores or equal recency-boosted scores, ordering between them SHALL be determined by ascending result `id` (UUID string comparison).

Without this guarantee, cursor-based pagination cannot return a stable slice of a result set across paginated calls — equal-score results would reorder between page 1 and page 2 due to Go map iteration order or PostgreSQL `LIMIT` without `ORDER BY` indeterminism.

#### Scenario: RRF fusion breaks ties by id ASC

- **GIVEN** two BM25 candidates A and B that produce identical RRF scores after fusion
- **WHEN** `RRFMerge` is called on a result set containing A and B
- **THEN** the result whose `id` sorts smaller (lexicographic UUID string comparison) appears earlier in the output slice
- **THEN** running `RRFMerge` again on the same input SHALL produce the same output order

#### Scenario: Recency boost preserves stable order on tied boosted scores

- **GIVEN** two results X and Y with identical pre-boost scores AND identical `created_at` timestamps
- **WHEN** `ApplyRecencyBoost` is called on the result set
- **THEN** the result whose `id` sorts smaller appears earlier in the output slice
- **THEN** running `ApplyRecencyBoost` again on the same input SHALL produce the same output order

#### Scenario: Paginated calls return non-overlapping, non-skipping slices

- **GIVEN** a quiescent index with 20 documents matching a query
- **WHEN** the first call returns results 1–10 with stable ordering
- **AND THEN** the second call (with cursor) returns results 11–20
- **THEN** no result appears in both pages
- **THEN** no result from 1–20 is absent from the union of both pages

### Requirement: Vector search fills its result limit inside one workspace

Vector search scoped to a workspace SHALL return as many rows as requested when a workspace at or below the exact-scan size has that many matching embeddings, however many nearer embeddings other workspaces hold. Above that size the index scan SHALL continue past its first candidates until enough rows match or pgvector's scan limits are reached.

#### Scenario: Another workspace crowds the query

- **WHEN** another workspace holds 300 embeddings nearer to the query than any in the searched workspace
- **AND** the searched workspace holds 30 matching embeddings
- **THEN** a search for 20 results returns 20 rows from the searched workspace

#### Scenario: Search with tags

- **WHEN** the same search also filters by a tag that all 30 embeddings have
- **THEN** it returns 20 rows

### Requirement: Vector search across all workspaces

Every vector search entry point SHALL search all workspaces when the workspace is `all`.

#### Scenario: HTTP vector search in all workspaces

- **WHEN** `POST /api/v1/vsearch` is called with workspace `all`
- **THEN** it returns matching rows from every workspace

### Requirement: Vector results are ordered by score

Vector search SHALL return rows by descending score, with the chunk ID as tie-breaker.

#### Scenario: Relaxed index order

- **WHEN** the index returns rows slightly out of order
- **THEN** the caller still receives them by descending score

#### Scenario: Stored zero vector

- **WHEN** a workspace holds an embedding with all components zero
- **THEN** the search leaves it out instead of returning a NaN score

