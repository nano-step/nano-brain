## 1. Implementation

- [x] 1.1 Migration `00036`: index and locking `intern_content_blob`
- [x] 1.2 Count, lock and delete queries, run in batches
- [x] 1.3 `cleanup-orphan-storage` command with `--dry-run`

## 2. Tests

- [x] 2.1 Unused rows go, live rows stay
- [x] 2.2 Vector and text reused during cleanup survive
- [x] 2.3 Unit and integration suites, `smoke:e2e`, independent review
