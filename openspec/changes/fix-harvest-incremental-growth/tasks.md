## 1. Tests first

- [x] 1.1 Integration: whole and open-segment growth, chunk ids and embeddings kept, unchanged file writes nothing
- [x] 1.2 Integration: parent growth and unreadable parent leave a subagent document alone
- [x] 1.3 Integration: oversized line, duplicate copies, summaries not re-run, legacy documents catch up
- [x] 1.4 Unit: oversized line in every parse mode

## 2. Implementation

- [x] 2.1 Growth rule for raw documents
- [x] 2.2 Chunk reconciliation and replaced blob removal
- [x] 2.3 Parent read only when needed; keep on unreadable parent
- [x] 2.4 Oversized line placeholder
- [x] 2.5 Longest copy selection
- [x] 2.6 Paced catch-up
- [x] 2.7 Recorded source: a shorter copy never undoes a longer one

## 3. Verify

- [x] 3.1 vet, build, unit and integration tests
- [x] 3.2 `internal/harvest/AGENTS.md`
- [x] 3.3 Smoke E2E with a built binary on the test port
- [x] 3.4 Independent review and fixes
