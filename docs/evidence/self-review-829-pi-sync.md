# Self-review for #829

Lane: high-risk (session data, deletes documents on an owner change). Change type: bug-fix. A separate agent did the review gate.

## Verdict: PASS

| Finding | Severity | Outcome |
|---|---|---|
| A summary written during a refresh could be replaced by raw text | high | Fixed. The write takes the export locks and checks the stored document again |
| Every nested subagent run would get an LLM summary | high | Fixed. They're stored raw and tagged with their parent session |
| The first cycle after an upgrade took 43 s and queued 34,404 chunks | medium | Fixed. Newest files first, about 2,000 chunks per cycle, 3.0 s |
| A moved session stayed in its old workspace, and old exports stayed on disk | medium | Fixed for every new move |
| A manual harvest didn't count waiting files, and a future file time was stored as is | low | Fixed |
| A line over 10 MB stops a session from updating | low | Follow-up, same as before this change |
| Old duplicates of summarized sessions stay where they are | low | Follow-up, same as before this change |

Unit tests: 35 packages pass. Integration tests: 37 packages pass. smoke:e2e: `smoke-e2e-829-pi-sync.md`.
