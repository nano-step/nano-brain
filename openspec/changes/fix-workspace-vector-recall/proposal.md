Tracking: #811

## Why

Vector search inside one workspace misses most of its results on a database with many workspaces. All workspaces share one HNSW index. pgvector returns about 40 candidates and only then applies the workspace filter, so candidates from other workspaces use up the budget. On a live server 77 of 80 requests returned fewer rows than asked and 44 returned none.

## What Changes

- Server connections set `hnsw.iterative_scan = relaxed_order`, so the index keeps scanning until enough rows pass the filter.
- Workspaces with at most 30,000 embeddings are scanned exactly, without the shared index.
- Vector queries sort their final rows by score.

## Capabilities

### Modified Capabilities

- `search-pipeline`: adds requirements for vector results inside one workspace.

## Impact

`internal/storage` (pool, vector queries, `SearchQueries`) and the places that build the search service, `/api/v1/vsearch` and `memory_vsearch`. No schema, API or config change. Nothing is embedded again.
