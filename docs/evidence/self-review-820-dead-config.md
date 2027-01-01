# Self-review for #820

Lane: high-risk (the config API returns fewer keys). Change type: bug-fix. A separate agent did the review gate.

## Verdict: PASS

| Finding | Severity | Outcome |
|---|---|---|
| The test-server command in AGENTS.md set the weaker variable | medium | Fixed, the owner approved the edit |
| README backup steps could dump another database than the one changed | medium | Fixed |
| Tests didn't clear `NANO_BRAIN_DATABASE_URL` | low | Fixed |
| Dev guide, doctor hint and two comments were out of date | low | Fixed |
| `10737418240.0` still warns although it equals the old default | low | Left as is, `init` never wrote that |

Response shape: `/api/v1/config` no longer returns the removed keys. `/api/v1/stats` keeps `embedding.dim` and now reports the stored size. smoke:e2e: `smoke-e2e-820-dead-config.md`.
