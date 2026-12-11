# Author Self-Review — #776 gate 3.12 scope

## Actions Taken

- Located gate 3.12 in `scripts/harness-check.sh`: it ran `find docs/evidence -name "smoke-e2e-${branch_slug}*"` and the slug of a `fix-*` branch is `fix`, which matched an unrelated old file with no curl/HTTP lines.
- Rewrote the gate to check only `smoke-e2e-*` files the branch adds, modifies or renames since the merge base with origin/master. No such file on a code change now FAILs (it used to SKIP).
- Kept the R92 skips (docs-only, test-only).
- Updated gate 3.12 wording in docs/HARNESS_GATES.md and both harness-check skill copies.
- Re-ran the old evidence's endpoint calls on the isolated test server and appended real curl output to it.

## Files Changed

- scripts/harness-check.sh
- docs/HARNESS_GATES.md
- .claude/skills/harness-check/SKILL.md
- .opencode/skills/harness-check/SKILL.md
- docs/evidence/fix-embedding-insert-race/smoke-e2e-fix-embedding-insert-race.md (real re-run appended)
- docs/evidence/smoke-e2e-776-gate-312-scope.md, self-review-776-gate-312-scope.md, review-776.md

## Findings Summary

Gate run on five branches with the new script (HARNESS_FAST=1 pre-merge, gate 3.12 line):

| Branch | Result |
|---|---|
| this branch (adds valid smoke file) | PASS |
| scratch off master: code change + valid smoke file (master's old file has no curl) | PASS |
| scratch off master: code change, no evidence | FAIL, branch adds or modifies no smoke-e2e file |
| scratch off master: code change + smoke file without curl/HTTP | FAIL, names the file |
| `nus-rick/fix-*` scratch off master, OLD script | FAIL on the unrelated old file (the reported bug) |

All scratch branches were deleted afterwards.

## Resolution Status

- Independent review (separate agent) found no critical or major issues; minor findings on renamed files, quoted non-ASCII paths, wording, and evidence log noise were fixed. Resolved: all.
- Known and accepted: a one-line edit to an old smoke file that already has curl lines passes the gate. That is no weaker than before and matches the "added or modified" rule.
- Only committed files count, as with gates 3.5 and 3.11.
