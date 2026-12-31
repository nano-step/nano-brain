# Review evidence for #722

Lane: high-risk (deletes stored data, adds a migration). The review was done by a separate agent that didn't write the code.

## Verdict: PASS

| Finding | Severity | Outcome |
|---|---|---|
| The command ran on a database without migration 36 | high | Fixed, it refuses to delete |
| The second check before deleting had no test | medium | Fixed |
| The batch loop had no test | medium | Fixed |
| The `REINDEX` advice lacked memory settings | medium | Fixed in the printed text |
| An interrupted migration could leave an invalid index | low | Fixed, the migration drops it first |
| The isolation level was assumed | low | Fixed, set explicitly |
| Usage list, harvester comment, changelog wording, blob count | low | Fixed |

## Checks

- `go test -race -short ./...` and `go test -race -tags=integration ./...` pass.
- Removing the second check for vectors, stopping after one batch, or removing the lock from `intern_content_blob` each makes a test fail.
- smoke:e2e: `smoke-e2e-722-orphan-storage.md`.
