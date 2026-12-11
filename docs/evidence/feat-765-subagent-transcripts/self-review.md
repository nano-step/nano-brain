# Self-review: subagent transcripts

- Change type: user-feature; lane: high-risk.
- Independent review is performed by a separate coordinator-dispatched reviewer after the PR is opened; the review verdict is pending.
- The pre-merge script derives the story key `feat` from this Orca branch and incorrectly reports unrelated review and self-review files as this change's evidence; its review PASS is not evidence for issue 765.
- Existing attribution, K=2 segmentation, signatures, transactional reconciliation, and workspace-keyed persistence are reused. Parent timestamps and boundary records determine whether cwd-less child records can inherit ownership.
- Each child's cache stamp includes its parent's stamp. Nested discovery is limited to 1,000 entries per parent and does not recurse or traverse symlinked directories.
- Subagents use raw fallback with parent and agent IDs in metadata and tags. Their source path differs from the parent and from every other agent under that parent.
- `go build ./... && go test -race -short ./...`: exit 0; `internal/harvest` passed in 3.046s after the review fixes.
- `go test -race -tags=integration ./...`: exit 0 with the test DB and `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1`; `internal/harvest` passed in 177.623s after the review fixes.
- Smoke evidence: [post-review run](smoke-e2e-review-765.md) and [initial run](smoke-e2e-765.md).

## Devin review, first cycle

- Shared timestamps: compare actual owners separately from the boundary-masked cwd and keep the timestamp unattributed if any of its records is boundary-dropped.
- A single-owner parent with out-of-order timestamps still provides an unambiguous owner; timestamp ordering matters only for a multi-owner parent.
- A parent parse failure no longer blocks records with explicit cwds. Cwd-less records fail closed and the failed parent read is not cached, so a later cycle retries.
