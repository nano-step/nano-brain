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

Gate run on seven branches with the new script (HARNESS_FAST=1 pre-merge, gate 3.12 line):

| Branch | Result |
|---|---|
| this branch (adds valid smoke file) | PASS |
| scratch off master: code change + valid smoke file (master's old file has no curl) | PASS |
| scratch off master: code change, no evidence | FAIL, branch adds or modifies no smoke-e2e file |
| scratch off master: code change + smoke file without curl/HTTP | FAIL, names the file |
| scratch off master: go.mod change only, no evidence | SKIP (exempt) |
| scratch off master: smoke file committed without curl lines, then fixed locally but uncommitted | FAIL (reads HEAD) |
| `nus-rick/fix-*` scratch off master, OLD script | FAIL on the unrelated old file (the reported bug) |

All scratch branches were deleted afterwards.

## Resolution Status

- Independent review (separate agent) found no critical or major issues; minor findings on renamed files, quoted non-ASCII paths, wording, and evidence log noise were fixed. Resolved: all.
- Devin Review round 1: (1) missing evidence became FAIL even for infrastructure, dependency-bump and config-only branches that the harness exempts; fixed by failing only when non-test Go source changed, otherwise SKIP (a refactor that touches Go source still needs evidence or an R7 override, since the script cannot tell a refactor from a bug fix). (2) the curl/HTTP check read the working tree; fixed by reading from HEAD with `git grep`. Resolved.
- Devin Review round 2: an npm-only bug fix (npm/*.js) skipped the gate; the runtime-source test now also counts `npm/*.js` (not `*.test.js`). Resolved.
- Coordinator review: refactor, infrastructure and dependency-bump branches that touch Go source were failing 3.12. The gate now honors a declared change type (`Change-Type:` commit trailer, PR body line, or `change-type:<type>` label on the PR or numbered issue; the label lookups need gh and were not exercised offline). Exempt types SKIP, user-feature, bug-fix, index-schema and search-quality require evidence, undeclared keeps the runtime-source rule with a hint on how to declare. Scratch-branch runs: refactor + Go = SKIP, infrastructure + Go = SKIP, bug-fix + Go = FAIL, undeclared + Go = FAIL, bug-fix with no Go = FAIL. Resolved.
- Devin Review round 3: (1) a declared exempt type now SKIPs even if the branch touches a smoke file; (2) the newest commit trailer wins (first match in newest-first git log); (3) a declaration made only in the not-yet-created PR body cannot be seen by the pre-PR hook, so the commit trailer is the documented pre-PR form (docs say so); not changed. Scratch runs: refactor + malformed smoke file = SKIP, refactor then bug-fix = FAIL, bug-fix then refactor = SKIP. Resolved.
- Devin Review round 4: commit lookup now uses real git trailers (`%(trailers:key=Change-Type,valueonly)`), so prose before the trailer cannot override it. Scratch run: prose "Change-Type: refactor was wrong" then trailer bug-fix = FAIL. Resolved.
- Known and accepted: a one-line edit to an old smoke file that already has curl lines passes the gate. That is no weaker than before and matches the "added or modified" rule.
- Only committed files count, as with gates 3.5 and 3.11.
