# Self-review: subagent transcripts

- Change type: user-feature; lane: high-risk.
- Independent review is performed by a separate coordinator-dispatched reviewer after the PR is opened; the review verdict is pending.
- The pre-merge script derives the story key `feat` from this Orca branch and incorrectly reports unrelated review and self-review files as this change's evidence; its review PASS is not evidence for issue 765.
- Existing attribution, K=2 segmentation, signatures, transactional reconciliation, and workspace-keyed persistence are reused. A cwd-less child inherits only from a strictly parsed, single-owner parent; timestamps do not establish ownership.
- Each child's cache stamp includes its parent's stamp. Nested discovery is limited to 1,000 entries per parent and does not recurse or traverse symlinked directories.
- Subagents use raw fallback with parent and agent IDs in metadata and tags. Their source path differs from the parent and from every other agent under that parent.
- `go build ./... && go test -race -short ./...`: exit 0; `internal/harvest` passed in 2.093s after the independent-review fixes.
- `go test -race -tags=integration ./...`: exit 0 with the test DB and `NANO_BRAIN_TEST_SERVER_URL=http://127.0.0.1:1`; `internal/harvest` passed in 37.495s after the independent-review fixes.
- Smoke evidence: [strict attribution run](smoke-e2e-strict-765.md), [post-Devin run](smoke-e2e-review-765.md), and [initial run](smoke-e2e-765.md).

## Devin review, first cycle

- Shared and out-of-order timestamps no longer affect inheritance: multi-owner parents never supply cwd-less child ownership.
- A parent parse failure no longer blocks records with explicit cwds. Cwd-less records fail closed and the failed parent read is not cached, so a later cycle retries.

## Independent review: send back

- Timestamp-based inheritance was removed; multi-owner or uncertain parents cannot provide inherited ownership, and parent growth invalidates the child cache.
- Parent parsing is strict for inheritance, including malformed middle records and incomplete final lines; errors do not populate the child cache.
- Discovery accepts only `agent-*.jsonl`.
- Existing top-level parsing still skips malformed JSONL lines, which can hide a workspace transition from its own segmentation. This pre-existing privacy risk is outside this change and is reported to the coordinator.
- Before the fixes, the focused regression command failed on timestamp-based inheritance, malformed parent input, and an unrelated JSONL file; after the fixes `go test -tags=integration ./internal/harvest -run 'TestClaudeSubagent|TestClaudeParentStrict' -count=1` passed.
