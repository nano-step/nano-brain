# Review evidence for #811

Lane: high-risk (search-quality). Change type: bug-fix. The review was done by a separate agent that didn't write the code.

## Verdict: PASS

First pass: no critical or high findings, 4 medium, 3 low.

| Finding | Severity | Outcome |
|---|---|---|
| The exact scan returned NaN for zero vectors, which JSON can't encode | medium | Fixed, with a test |
| Ties sorted by embedding ID in SQL but by chunk ID in `memory_vsearch` | medium | Fixed, SQL uses chunk ID |
| The exact test case passed even with the exact scan turned off | medium | Fixed, it now runs without iterative scans. No HTTP or MCP wiring test was added |
| `bench run` didn't use the server's connection setting | medium | Fixed, uses `storage.NewPool` |
| PgBouncer in transaction mode | low | Documented in `design.md` |
| No signal on pgvector below 0.8 | low | Documented only |
| A failing `SET` could block startup | low | Fixed, it logs a warning |

Second pass on the fixes: PASS, 4 low findings left. No test covers the final sort, there's no automated HTTP or MCP wiring test, pgvector below 0.8 is documented only, and ties can shift between pages on the index path.

## Checks

- `go build ./...` and `go test -race -short ./...`: 36 packages ok, no failures.
- `go test -race -tags=integration` for cmd, storage, search, mcp and server: 11 packages ok, no failures.
- Turning iterative scans off, always using the index, or removing the NaN filter each makes the new tests fail.
- `sqlc diff` is clean with v1.31.1.
- smoke:e2e: `smoke-e2e-811-workspace-vector-recall.md`.
