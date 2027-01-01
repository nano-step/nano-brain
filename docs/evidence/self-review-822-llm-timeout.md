# Self-review for #822

Lane: high-risk (search quality). Change type: bug-fix. A separate agent did the review gate.

## Verdict: PASS

| Finding | Severity | Outcome |
|---|---|---|
| The upgrade note didn't say that a config reload doesn't apply a new preprocessing value | medium | Fixed in the changelog |
| With both features on, the two waits add up to 20 seconds | low | Documented |
| No test held the configured default | low | Test added |
| The benchmark client also stops at 10 seconds | low | Left for a follow-up |
| The reranking default in the docs is wrong, older than this change | low | Left for a follow-up |

Response shape: unchanged. smoke:e2e: `smoke-e2e-822-llm-timeout.md`.
