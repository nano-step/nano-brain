## 1. Attribution and segmentation
- [x] 1.1 `cwdAttributor`: deepest registered root, ambiguous duplicate roots resolve to none, relative cwd to none
- [x] 1.2 Segment records by owner, attach cwd-less records, drop K=2 conversational records around transitions
- [x] 1.3 Per-owner plans with provenance and a segment break marker

## 2. Harvester wiring
- [x] 2.1 One harvester per leaf with the full registered list; persist each plan under its owner
- [x] 2.2 Per-owner presence dedup; in-memory processed-file cache
- [x] 2.3 Provenance in raw fallback metadata; counts logged

## 3. Tests
- [x] 3.1 Unit: attribution, canonicalization (symlink, case, NFC/NFD), segmentation scenarios
- [x] 3.2 Integration (`testutil.SetupTestDB`): single cwd, subdirectories, A to B, nested, outside, cwd-less start/middle/boundary, symlinked root, idempotent second cycle
- [x] 3.3 Collision-leaf multi-cwd test rewritten for segmentation

## 4. Validation
- [x] 4.1 `go build ./... && go test -race -short ./...`
- [x] 4.2 `go test -race -tags=integration ./...`
- [x] 4.3 smoke:e2e evidence under `docs/evidence/feat-764-multi-cwd-segmentation/`
