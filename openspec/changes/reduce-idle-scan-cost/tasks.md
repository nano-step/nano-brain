## 1. Tests

- [x] 1.1 Ruby pass: idle scan, edits, deletions, other language and collection, failure, unreadable files, change during a pass, ignored files, Express joins
- [x] 1.2 Ignored directories: second scan, re-ignore, failure, explicit re-extraction, late code summary, bounded memory
- [x] 1.3 Flow: shared index against `BuildFlow`, benchmark

## 2. Implementation

- [x] 2.1 `rubyCurrent`, `markRubyStale`, `deleteGraphEdges`
- [x] 2.2 Admission gate in `collectRubyContents`
- [x] 2.3 `cleanedDirs`, `cleanupIgnoredDir`, `ForgetCleanedDirs`, `ForgetCleanedDirsAbove`
- [x] 2.4 Shared `edgeIndex` in `Materialize`

## 3. Gates

- [x] 3.1 vet, build, unit and integration tests of the touched packages with `-race`
- [ ] 3.2 GitHub issue, independent review, `smoke:e2e`
- [ ] 3.3 `openspec archive reduce-idle-scan-cost`
