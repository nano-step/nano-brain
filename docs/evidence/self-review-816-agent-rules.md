# Self-review for #816

Lane: normal. Change type: user-feature. A separate agent did the review gate.

## Verdict: PASS

| Finding | Severity | Outcome |
|---|---|---|
| "no" counted as yes in `init` | medium | Fixed |
| A repeated start marker removed the user's text | medium | Fixed |
| Rule files could be links out of the project | medium | Fixed with `os.OpenRoot` |
| Pi or omp entry without a url was replaced without asking | low | Fixed |
| `update --check` lost the skip command when the server runs another copy | low | Fixed |
| Inline `See @AGENTS.md` isn't recognised, LF block in CRLF files | low | Left as is, no text is lost |

Response shape: `agents_snippet` keeps its name and type, only the text changed. smoke:e2e: `smoke-e2e-816-agent-rules.md`.
