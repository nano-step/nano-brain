# Independent Agent Review — PR #749 / Issue #745

Date: 2026-11-28. Three read-only independent agents reviewed correctness/state lifetime, privacy/security, and UX/config/docs fidelity. This file is the parent-agent adjudication, not a merge approval.

## Verdict

Do not treat PR #749 as privacy-complete or merge unchanged. The implementation is a real improvement over startup-only harvesting and the production path is correctly wired, but independent review plus local measurement found blocker-class attribution gaps.

## Independently verified evidence

- Local Claude Code 2.1.332 bundle contains `normalize("NFC")` in its cwd canonicalization path and project leaf encoding logic equivalent to non-alphanumeric replacement plus >200 hash suffix. The current Go encoder does not NFC-normalize before encoding.
- Privacy-safe measurement of the 30 newest real CCS transcript files on this machine, using only top-level JSON `cwd` fields and emitting no paths/content: 30/30 had cwd, 12/30 had multiple distinct cwd values, and 8/30 had different first/last cwd values. Mixed-cwd transcripts are therefore common, not theoretical.
- A coarser regex sample of 200 newer files also found cwd-less files, but that measurement may include false positives and was not used as proof.

## Blocking or high-priority findings accepted as valid

1. Mixed-cwd transcripts are unsafe: only the first cwd is validated, then the whole transcript is rendered into that workspace. A session that changes directory can leak later content across workspaces or be dropped entirely.
2. Unicode NFC normalization is missing from both leaf encoding and cwd comparison. NFC/NFD-equivalent valid workspace paths can silently miss harvesting or be rejected.
3. Collision grouping is spelling-based, not filesystem-identity-based. Case-insensitive filesystems can bypass the fail-closed group when encoded leaves differ only by case.
4. Official `CLAUDE_CONFIG_DIR` is not auto-detected; `CLAUDECODE_STORAGE_DIR` is nano-brain-specific and currently under-specified. `CLAUDE_CODE_PROJECT_DIR_NAME` can also override leaf names and is unsupported.
5. Mixed config reload can erase future restart-required warnings because the full config baseline is replaced even though harvester runtime state remains startup-bound.
6. Overwrite-init with an already-running daemon can leave the newly written harvester config inactive without a clear restart warning.

## Valid risks requiring explicit product decision

- Cwd-less legacy transcripts cannot be privacy-attributed reliably. Current behavior preserves legacy ingestion for a single registered binding; this is compatibility, not proof of safe ownership. Workspace registration/removal makes the decision time-dependent.
- Presence-based dedupe freezes active sessions at first ingest and makes divergent same-session-ID copies first-copy-wins.
- Exact workspace-root matching misses sessions launched from subdirectories.
- Provenance is not persisted: CCS profile/root/leaf/transcript identity and validated cwd are unavailable for later audit or selective cleanup.
- `/api/status` mixes raw config, request-time glob expansion, and runtime-active state; `serve_only` can make enabled misleading.
- Restrictive `session_dirs` is not a hard boundary against symlinked leaves/files. This is residual unless malicious local actors are in scope.

## Findings treated as non-blocking or out of scope

- Count multiplication in collision groups is an observability issue, not a persistence correctness bug.
- Missing roots returning a silent zero-cycle is operational noise but dynamic future discovery is intentional.
- Historical misattribution is not revalidated; important upgrade guidance, but not introduced by this PR.
- Committed Codex session IDs are low-risk hygiene noise, not workspace secrets.

## Better architecture recommended

1. Invert discovery: scan each projects root once, build a reverse index from NFC-normalized encoded workspace candidates to workspace bindings, and match physical leaf entries through that index instead of probing every workspace path.
2. Group physical leaves by filesystem identity (`os.SameFile`/device+inode where available), not spelling alone.
3. Parse each transcript once and extract the complete cwd timeline. Do not treat first cwd as ownership.
4. MVP privacy-safe policy: ingest only transcripts whose canonical cwd set is unambiguous and belongs to the bound workspace; fail closed for mixed-cwd and cwd-less transcripts. Better follow-up: segment/redact transcript content by cwd and persist workspace-specific views.
5. Persist provenance: projects root, profile if inferable, leaf identifier, transcript path or stable hash, validated cwd set, and ingestion time.
6. Normalize NFC at the same boundary as Claude before encoding/hash input, and use Unicode-aware canonical path comparison.
7. Support official `CLAUDE_CONFIG_DIR`; explicitly document or support `CLAUDE_CODE_PROJECT_DIR_NAME`.
8. Track pending restart-required config separately from reloadable config so reload cannot launder restart state.
9. Make `/api/status` distinguish configured patterns, resolved existing dirs, and runtime-active state.
10. Add a reproducible committed E2E harness rather than relying on ephemeral `/tmp` outputs and author-reported measurements.

## Immediate recommendation

Hold merge until at least mixed-cwd, NFC, filesystem-identity collision grouping, and the official config-home detection gap are fixed or explicitly scoped out. Cwd-less legacy behavior should either become opt-in or be documented as an accepted privacy risk rather than described as fixed.

## Resolution record — issues #756–#761 (implemented on this PR)

All six blocking findings were fixed one-by-one, each as its own commit, reviewed by the parent agent before commit:

- **#756 (critical, mixed-cwd)** — `2d89b7d`: `distinctCanonicalClaudeCodeCwds` canonicalizes and dedupes every transcript cwd; transcripts with 2+ distinct cwds are skipped for ALL workspaces before per-workspace matching. Regression integration fixture proves a `/cd`-switching transcript is ingested nowhere while a single-cwd one routes correctly.
- **#757 (high, NFC)** — `a48d812`: `golang.org/x/text/unicode/norm` direct dependency; NFC normalization applied before leaf encoding/long-path hashing AND after `EvalSymlinks` in canonicalization (macOS returns NFD spellings). Mutation-verified: removing normalization fails the new tests.
- **#758 (high, filesystem-identity grouping)** — `a2f1f73`: leaf bindings and base dirs dedupe by `os.SameFile` on canonical-string miss, so case-variant spellings of one physical leaf produce exactly one binding/group; `sameFilesystemPath` hardened with a stat-based fallback. Real-machine-verified bypass mechanism on case-insensitive APFS.
- **#759 (medium, CLAUDE_CONFIG_DIR)** — `0a4ea0b`: official `CLAUDE_CONFIG_DIR` contributes `<dir>/projects` right after `CLAUDECODE_STORAGE_DIR`; both env overrides retain before first creation, reject relative values, tilde-expand at detection time; docs mirror the exact detection union; `CLAUDE_CODE_PROJECT_DIR_NAME` documented as unsupported.
- **#760 (medium, reload laundering)** — `677dd37`: restart-required fields diff against an immutable startup config snapshot instead of the wholesale-replaced fullCfg. Regression proof: without the fix both the laundering direction AND the revert false-positive direction reproduce. All 20 restart-required table entries fixed uniformly.
- **#761 (medium, overwrite-init warning)** — `a8e45df`: init prints a prominent restart warning whenever it writes config while a server was already healthy; freshly-started daemons and the keep path correctly produce no warning. 4 tests cover all combinations.

## Residual / deferred (documented, not fixed in this PR)

- Cwd-less legacy transcripts remain compatibility-preserving for unambiguous bindings — documented as accepted risk, not proof of ownership.
- Presence-based dedupe freezes active sessions at first ingest.
- Exact workspace-root matching misses subdirectory-launched sessions.
- Provenance (profile/leaf/cwd-set) is not persisted — selective audit/cleanup impossible.
- Reverse-index scan-order redesign not done: current implementation is correct at O(roots × workspaces); inversion is an optimization, not a correctness fix.
- `/api/status` does not yet separate configured/resolved/runtime-active state.
- `runNonInteractiveInit` (`--yes`) has an analogous stale-daemon trap left for a follow-up decision.

## Codex re-review of the #756–#761 fix chain

A bounded Codex review of commits `db1014e..a8e45df` (code only) returned two findings:

1. **P1 — NFC normalization conflates distinct directories on normalization-sensitive filesystems** (Linux byte-oriented filesystems where NFC/NFD spellings can coexist as distinct entries). Adjudication: VALID but pathological — impossible on macOS/Windows, requires deliberately adversarial layout on Linux, and Claude Code itself already NFC-normalizes when encoding leaves so both spellings share one leaf in Claude's own storage. Fully closing requires filesystem-identity-aware cwd dedupe, disproportionate today. Filed as follow-up **#762**; accepted residual, not a merge blocker.
2. **P2 — case-variant cwd over-skip**: canonical-string dedupe treats case-variant spellings of one physical directory as distinct cwds, over-skipping valid sessions. Adjudication: already documented residual of #758; the direction is fail-CLOSED (lossy, never leaky). Folded into **#762**.

No other actionable defects were found in the fix chain.

## Pre-merge independent gap review & adversarial red-team (`dcf8401`)

Two additional independent read-only agents reviewed the full PR before merge:

1. **Gap & correctness reviewer** — verdict: **MERGE READY** (zero blockers/majors; verified state-lifetime, persistence, concurrency, privacy hygiene, docs alignment, and dead code).
2. **Adversarial red-team reviewer** — confirmed zero CRITICAL/HIGH fail-closed bypasses (multi-cwd and encoded-collision invariants held against scanner truncation, malformed JSON, trailing slashes, symlink aliases, NFC/NFD, and reload races), and surfaced three actionable hardening fixes implemented before merge:
   - **Relative `cwd` daemon-cwd resolution (fixed):** `canonicalFilesystemPath` no longer resolves relative paths via `filepath.Abs`/`EvalSymlinks`, and `sameFilesystemPath` rejects non-absolute paths before both string comparison and `os.Stat`/`os.SameFile` fallback.
   - **Env literal glob metacharacters (fixed):** `escapeGlobMeta` escapes `*`, `?`, `[`, `\` in env/platform/CCS-root literal prefixes on Unix so literal env dirs cannot widen scope or drop on `ErrBadPattern`, and `SessionDirsResolved` preserves existing literal directories containing glob characters before falling back to `filepath.Glob`.
   - **Context cancellation in harvest loops (fixed):** `HarvestAll` in both `ClaudeCodeHarvester` and `ClaudeCodeDiscoveryHarvester` exits early on `ctx.Err() != nil` to prevent shutdown error storms.
   - **Non-blocking / rejected items:** `bufio.Scanner` 10 MB line cap in `parseJSONLFile` is pre-existing on master and fails closed (skipping oversized lines would risk hiding a `cwd` and breaking fail-closed safety); duplicate-hash workspace bindings setting `ambiguousCwdLess=true` is intentional safe fail-closed behavior; file-level symlinks inside a leaf remain part of the documented local-attacker threat model.
