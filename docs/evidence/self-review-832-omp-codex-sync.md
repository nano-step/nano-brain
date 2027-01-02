# Self-review for #832

Lane: normal. Change type: user-feature. A separate agent did the review gate.

## Verdict: PASS

| Finding | Severity | Outcome |
|---|---|---|
| Encrypted Codex messages were stored and embedded | high | Fixed. They're replaced with `[encrypted]` |
| Agent messages with an encrypted body were stored as an empty turn | medium | Fixed. They're skipped |
| A fork whose turns have no start time was skipped silently | medium | Fixed. It logs one warning |
| Review subagents lost their parent, and a user message starting with `# AGENTS.md` was dropped | low | Fixed |
| omp stored five times as many chunks as Codex | size | Long tool results are now shortened for both |
| Shortening a tool output could cut a private key in half, so it wasn't masked before being sent | high | Fixed. It's masked first, then shortened |
| Passwords and tokens inside JSON or code weren't masked before being sent | high | Fixed for every source. Masking is about 45% slower |
| A private key split between two chunks isn't masked | medium | Follow-up (#835), master does this too |
| The warning can come early when the parent's history has a turn without a time | low | Wording changed, the session is still stored later |
| Each summary gets a second export file | low | Follow-up (#836), master does this too |

Unit tests: 35 packages pass. Integration tests: 37 packages pass. smoke:e2e: `smoke-e2e-832-omp-codex-sync.md`.
