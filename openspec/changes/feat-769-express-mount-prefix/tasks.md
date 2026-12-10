## 1. Extractor
- [x] 1.1 `ExtractEdgesWithImportContext` on ExpressExtractor, import/require map
- [x] 1.2 Route edges carry `receiver`; USE edges carry mount metadata (file/local/dynamic/conditional)

## 2. Composition and join
- [x] 2.1 `internal/graph/express_mounts.go`: compose prefixes (nested, multi-parent, cycle guard)
- [x] 2.2 http_call normalization + join (param/template wildcards, most-specific wins)
- [x] 2.3 Unit tests for the four acceptance scenarios plus unresolved and cycles

## 3. Watcher and flow
- [x] 3.1 `resolveExpressMounts` wired after the Ruby pass (scan + reextract + file event)
- [x] 3.2 `BuildFlow` continues integration leaf into joined handler
- [x] 3.3 Integration test against `nanobrain_test`
- [x] 3.7 Review round 4: extraction and persistence errors block recording the version, exponential retry backoff with the failing paths logged
- [x] 3.6 Review round 3: durable extraction version for the upgrade (mount-only files), version recorded only after a complete re-extraction with retry, imports-edge collision and derived-row cleanup assertions
- [x] 3.5 Review round 2 (independent reviewer): same-file dynamic mounts, use(router), per-file backfill detection, template segment literals, collision-safe derived writes, unresolved on cycle/depth, one pass per tick and bucketed matching
- [x] 3.4 Review round 1: per-file registration aggregate, root paths, unresolved ancestry, aliased flag, canonical handler in flowchart readers, one-time backfill

## 4. Validation
- [x] 4.1 build + short tests, integration tests, smoke:e2e log in docs/evidence/feat-769-express-mount-prefix/
