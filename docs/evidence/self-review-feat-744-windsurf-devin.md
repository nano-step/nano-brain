# Self-review — #744 Windsurf / Devin Desktop MCP config

Date: 2026-11-29 · Branch: `kokorolx/feat-harvest-windsurf-devin-desktop-mcp_config.j`

## Actions Taken

Cherry-picked the three PR #752 commits onto `origin/master` (`ce6c475`), resolved the `docs/SETUP_AGENT.md` conflict against #749's new wizard step numbering, then squashed the follow-up fixes into the feature commit. Added hardening and regression tests for the edge cases below. Re-ran the validation ladder and a real `:3199` / `nanobrain_test` smoke test.

## Files Changed

- `cmd/nano-brain/detect.go` — `detectWindsurfConfigPaths` (Windsurf stable, Windsurf Next, Devin Desktop XDG/AppData)
- `cmd/nano-brain/mcp_client_config.go` — Windsurf wizard prompt, `writeMCPConfigFile` mode rules, `entryHasSecret`, `serverUrl` peek/oldURL
- `cmd/nano-brain/mcp_client_config_test.go` — detection, wizard, mode, null-root, and secret URL tests
- `docs/SETUP_AGENT.md` — Windsurf / Devin setup section and wizard step 8

## Findings Summary

| # | Severity | Finding | Resolution |
|---|---|---|---|
| 1 | major | `detectWindsurfConfigPaths` resolved `HOME`/`USERPROFILE`/`XDG_CONFIG_HOME`/`APPDATA` without an absolute check, so an empty home or relative override could probe `.codeium/windsurf` under cwd | Only absolute paths are probed; regression test sets a relative `XDG_CONFIG_HOME` and empty `HOME` |
| 2 | major | `mergeJSONMCPEntry` returned an empty `oldURL` for a Windsurf `serverUrl` entry, so the overwrite confirmation could be skipped on a repeat run | Falls back to `serverUrl`, matching `peekExistingJSONURL`; regression test asserts `oldURL` on the second merge |
| 3 | minor | `entryHasSecret` used `url.Query()`, which silently drops malformed query strings; URL fragments were not treated as potentially secret | Uses `url.ParseQuery` and fails closed on error; any fragment is treated as secret; tests cover `%zz` and `#secret` |
| 4 | minor | `HOME` non-absolute (Git Bash `/c/Users/...`) hid Windsurf stable/Next on Windows | Falls back to `USERPROFILE` when `HOME` is not absolute |
| 5 | minor | Nested `headers`/`env` values were not inspected by `entryHasSecret` | Any string inside a nested table is treated as a credential; recursion covers deeper maps |
| 6 | minor | Absolute `XDG_CONFIG_HOME` override, multi-client prompts, and `url`→`serverUrl` precedence were untested | Added `TestDetectWindsurfConfigPaths` XDG case, `TestPromptMCPClientConfig_MultipleWindsurfClients`, and `TestMergeJSONMCPEntry_ServerURLFallback` |
| 7 | minor | `docs/SETUP_AGENT.md` conflict against #749's step renumbering | Kept #749's step 4 and renumbered the rest; Windsurf text folded into step 8 |
| 8 | info | PR #752 was `CONFLICTING` with `master` because #749 changed `detect.go` and `SETUP_AGENT.md` | Rebased onto `ce6c475`; `go build ./...` and the full test suite pass |

No critical findings. No unused identifiers: `detectWindsurfConfigPaths`, `writeMCPConfigFile`, `entryHasSecret`, `stringHasSecret`, and the `serverUrl` fallback all have callers in the diff. The independent review (PASS) is recorded in `docs/evidence/review-feat-744-windsurf-devin.md`, and its non-blocking findings were addressed in the resolution record there.

## Resolution Status

All findings resolved in the single feature commit. Validation evidence:

- `go build ./...` — pass
- `go test -race -short ./...` — all packages pass
- `go test -race -tags=integration ./cmd/nano-brain` against `nanobrain_test` — pass
- `:3199` smoke test — `/api/status` healthy, `/mcp` initialize 200, `tools/list` returns the `memory_*` tools
- `docs/evidence/smoke-e2e-feat-744-windsurf-devin.md` records the commands and outputs

Independent review is recorded separately in `docs/evidence/review-feat-744-windsurf-devin.md`.
