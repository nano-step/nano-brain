# Review of #811, workspace vector recall

Reviewer: separate code-reviewer agent
Review Verdict: PASS

Two passes, read-only. The first covered the whole diff and found nothing critical or high. The second covered the fixes and found only low issues.

The reviewer regenerated the sqlc code and got the same output, compared the filters, limits and scores of all six queries with the originals, and checked that every workspace caller goes through `SearchQueries`. It ran the build and the integration tests for storage, search, mcp and cmd, without `-race` and without the smoke run.

Low issues left open:

1. No test fails when the final `ORDER BY` is removed from the index queries.
2. No automated HTTP or MCP wiring test.
3. pgvector below 0.8 is documented only. The `SET` succeeds there, so the warning doesn't appear.
4. Ties can shift between pages on the index path. That was already so before this change.

What changed after the first pass is listed in `self-review-811-workspace-vector-recall.md`.
