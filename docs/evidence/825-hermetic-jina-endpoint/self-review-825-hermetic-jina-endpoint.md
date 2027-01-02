# Self-review — Hermetic Jina custom endpoint (#825)

## Actions Taken

- Replaced the custom-endpoint fixture's outbound URL with an HTTP loopback server and synthetic request/response data.
- Checked that the request exercises POST method, endpoint path, token header, model, query, document order, top-N and return-documents configuration.
- Verified the response reverses document order with distinct scores; a separate non-retryable HTTP 400 fixture checks the original-order fallback and one-request behavior.
- Independently checked the full Go build and full unskipped race tests (35 packages passed, exit 0).

## Files Changed

- `internal/search/reranking/reranker_test.go` (test-only).
- Evidence under this directory; no production code, public API, dependency or provider policy change.

## Findings Summary

- The old custom endpoint used an external placeholder hostname and only checked the network fallback; that made the test nondeterministic.
- No production behavior is changed. The local mock is not proof of real provider compatibility.

## Resolution Status

- The test exercises the actual HTTP implementation without accessing any external endpoint.
- The original fallback semantics are covered independently. Full race tests completed without skips.
- No new critical or major findings identified by the implementer; independent review is tracked separately.
