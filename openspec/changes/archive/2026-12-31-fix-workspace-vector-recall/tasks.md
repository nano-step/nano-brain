## 1. Tests

- [x] 1.1 Crowded workspace, with and without tags, through the index and the exact scan
- [x] 1.2 Chunk type, time and tag filters in the exact scan

## 2. Implementation

- [x] 2.1 `hnsw.iterative_scan` in `NewPool`
- [x] 2.2 Final sort in the four index-backed queries
- [x] 2.3 Exact queries and `SearchQueries`
- [x] 2.4 Search service, `/api/v1/vsearch`, `memory_vsearch` and `bench` use `SearchQueries`

## 3. Gates

- [x] 3.1 Unit and integration tests, `smoke:e2e`, independent review
- [x] 3.2 `openspec archive fix-workspace-vector-recall`
