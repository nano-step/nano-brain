# Independent review — #744 Windsurf / Devin Desktop MCP config

Review Verdict: PASS

Reviewer: independent review subagent (read-only)

- Commit under review: `9242af2` (`feat(init): write Windsurf/Devin Desktop MCP config (#744)`)
- Branch: `kokorolx/feat-harvest-windsurf-devin-desktop-mcp_config.j`
- Base: `origin/master` @ `ce6c475`
- Diff: 4 files, +301 / −62 (`cmd/nano-brain/detect.go`, `cmd/nano-brain/mcp_client_config.go`,
  `cmd/nano-brain/mcp_client_config_test.go`, `docs/SETUP_AGENT.md`)
- Issue: nano-step/nano-brain#744 (MCP wiring only; session harvest of the AES-GCM `.pb`
  transcripts is explicitly out of scope — option 3 in the issue)

No code or tests were modified by this review. Only this file was written.

## Method

```bash
git diff origin/master..9242af2                 # full diff, per-file reviewed
gh issue view 744 --json title,body,labels       # issue contract (paths, JSON shape, out-of-scope)
gh issue view 725 --json title,body              # the "#725" reference in the code comment
go build ./...                                   # BUILD_OK
go vet ./cmd/nano-brain/                         # clean
gofmt -l cmd/nano-brain/                         # none of the 3 changed .go files listed
go test -race -short -count=1 ./cmd/nano-brain/  # ok  github.com/nano-brain/nano-brain/cmd/nano-brain  19.068s
go test -short -count=1 -coverprofile=... ./cmd/nano-brain   # line coverage of the new code
```

## Findings

### Critical

None.

### Major

None blocking.

### Minor

1. **`detect.go:286-289` — Windsurf stable/Next are silently not detected on Windows under
   Git Bash / msys.** `home := os.Getenv("HOME")` falls back to `USERPROFILE` only when `HOME` is
   *empty*. Git Bash exports `HOME=/c/Users/<name>`, and on Windows `filepath.IsAbs("/c/Users/<name>")`
   is `false` (no volume name), so both `candidates` entries built from `home` at `detect.go:302-307`
   are skipped. Devin Desktop is still detected because it comes from `APPDATA`
   (`detect.go:297-301`), so the result is an inconsistent client list rather than a wrong write.
   Fix: fall back to `USERPROFILE` when `HOME` is empty **or** non-absolute. Not a blocker — the
   failure mode is "prompt not offered", never a bad path or a write outside the config dir.

2. **`mcp_client_config.go:112-136` — `entryHasSecret` does not inspect nested values.** The loop
   only type-asserts top-level values to `string`; a nested `{"headers": {"Authorization": "..."}}`
   or `{"env": {"TOKEN": "..."}}` entry would return `false` and keep the old (possibly `0644`) mode.
   Latent today: all four call sites (`:162`, `:178`, `:242`, `:300`) build flat entries. The doc
   comment reads as an unconditional fail-closed guarantee, so either recurse into
   `map[string]any` values or narrow the comment.

3. **Test gap — the absolute `XDG_CONFIG_HOME` override is never exercised.** `detect.go:294-296`
   has 0 coverage in the full-package profile; `TestDetectWindsurfConfigPaths` (`mcp_client_config_test.go:775-808`)
   only sets `XDG_CONFIG_HOME` to `""` and to `"relative-xdg"`. The issue names
   "`$XDG_CONFIG_HOME/devin/` respected" explicitly, so the one behaviour the issue calls out is the
   one without a test. Three added lines, no doubt about correctness — coverage gap only.

4. **Stale comments now contradict the code they sit on.**
   - `mcp_client_config_test.go:167-169` and `:421-423` still read "must tighten it to 0600, not
     leave it at its prior mode" while the renamed tests assert `0644` is kept for non-secret URLs.
   - `mcp_client_config.go:262` still says "for each of the three supported clients (Claude Code,
     OpenCode, Codex CLI)" — there can now be up to three more prompts.
   - `mcp_client_config.go:41-43` still says `oldURL` is the prior entry's `"url"` field; `:70-72`
     now also reads `serverUrl` (the `peekExistingJSONURL` comment at `:381-384` was updated, this
     one was not).

5. **`mcp_client_config.go:106` — whole-file non-atomic rewrite of a user-authored global config.**
   `os.WriteFile` truncates then writes. For the project-local `.mcp.json` this is pre-existing and
   low-stakes; for `~/.codeium/windsurf/mcp_config.json` the same file holds every other Cascade
   server the user configured through the UI, so an interrupted write loses all of them. A
   temp-file + `os.Rename` would remove the class. Not a regression introduced here (the JSON merge
   already worked this way) — flagged because the new target file is shared with user content.

6. **Test gap — single-client and `url`→`serverUrl` conversion are untested.**
   `TestPromptMCPClientConfig_WindsurfWritesGlobalServerURL` (`:811-856`) installs exactly one
   client; nothing covers two/three installed clients producing two/three prompts. The precedence at
   `mcp_client_config.go:67-72` (prefer `url`, fall back to `serverUrl`) is exercised only for the
   `serverUrl` side (`TestMergeJSONMCPEntry_NullRoot`, `:869-886`), not for an existing
   `{"url": ...}` entry being converted.

### Info

1. **Prompt wording for a global write.** `promptAndWrite` asks "Configure %s for this workspace?"
   (`mcp_client_config.go:459`) while the Windsurf entry is global and workspace-unbound. The label
   carries the config path (`:297`), which distinguishes the three clients, but "for this workspace"
   is misleading for a global file. Same wording already applies to global Codex.
2. **`resolveMCPURL` still hardcodes `:3100`** (`cmd/nano-brain/cmd_mcp_url.go:9-17`, #725 item 1).
   The Windsurf entry inherits it, so a daemon on another port writes a URL that cannot work.
   Pre-existing and out of scope for #744, but #744's "MCP tools work" acceptance cannot be met on a
   non-default port until #725 item 1 lands.
3. **`detect.go:290-293` dead assignment on Windows** — `devin` is computed from `home` and then
   unconditionally overwritten at `:297-301`. Harmless; could be a `switch runtime.GOOS`.
4. **Mode is never loosened.** `writeMCPConfigFile` only ever tightens (`:101-105`); a `.mcp.json`
   that once held a token stays `0600` in a shared repo after the token is removed. Fail-closed and
   probably intended, but it is a one-way transition.
5. **Test placement.** `TestDetectWindsurfConfigPaths` lives in `mcp_client_config_test.go:775`;
   `cmd/nano-brain/AGENTS.md` assigns `detect.go` coverage to `detect_test.go`.
6. **Docs.** `docs/SETUP_AGENT.md:44` says "at most six consequential questions" — up to three more
   MCP-client prompts now exist. The new section (`:289-300`) omits the `$XDG_CONFIG_HOME/devin`
   override that `detect.go:294` supports, and omits the issue's caveat that some builds document
   `url` instead of `serverUrl`.
7. **Comment-bearing (JSONC) `mcp_config.json`** fails `json.Unmarshal` at `mcp_client_config.go:50`,
   so the wizard prints an error and leaves the file untouched. Fail-safe; #725 item 2 tracks JSONC
   only for `opencode.jsonc`.

## What I verified

**1. Correctness and state lifetime (`detect.go:285-321`, `mcp_client_config.go:46-136`, `:294-303`)**

- Missing dirs: detection is `os.Stat(dir) == nil && info.IsDir()` (`:315`), so a non-existent or
  file-not-directory candidate is skipped; `""` candidates are skipped at `:312-314`.
- Empty HOME: `filepath.IsAbs("")` is false, so no relative path is ever probed and the function
  returns `nil` — matches the "must not resolve against cwd" test at `:801-807`.
- Relative `XDG_CONFIG_HOME`: ignored (`:294`), correctly falling back to `~/.config/devin` per the
  XDG spec's "relative paths are invalid, ignore them" rule; asserted at `:796-802`.
- Relative/empty `APPDATA` on Windows: `devin` stays `""` (`:297-300`) — fail-closed, no cwd probe.
- Absolute `XDG_CONFIG_HOME` correctly *overrides* (does not merge with) `~/.config` (`:294-296`) —
  spec-correct, but untested (minor 3).
- Windows vs Unix: `%AppData%\devin` on Windows, `~/.config/devin` + XDG elsewhere; matches the
  issue's path table exactly, including `windsurf` vs `windsurf-next`.
- JSON `null` root: `json.Unmarshal("null", &raw)` yields a nil map; `:58-60` restores an empty map
  before `raw[sectionKey]` assignment, which would otherwise panic on a nil-map write. Covered by
  `TestMergeJSONMCPEntry_NullRoot` (`:869-886`). Other non-object roots (array/string) still fail
  the parse and are reported instead of written — safe. `peekExistingJSONURL` (`:385-407`) reads a
  nil map harmlessly (map reads on nil are fine), so the peek path needs no guard.
- Existing `url` vs `serverUrl`: `mergeJSONMCPEntry:67-72` and `peekExistingJSONURL:402-405` use the
  same precedence (`url`, then `serverUrl`), so the D-06 overwrite prompt fires on a repeat run
  instead of silently rewriting. Idempotency holds: equal `{"serverUrl": base}` ⇒ `changed=false`
  ⇒ `promptAndWrite` reports "already configured" without an overwrite prompt.
- Two consecutive `init` runs in different projects produce the same bare URL, so the global entry
  is not thrashed project-to-project.

**2. Security (`mcp_client_config.go:96-136`)**

- `entryHasSecret` fails closed for: userinfo (`u.User != nil`), fragments (`u.Fragment != ""`),
  malformed query (`url.ParseQuery` error, which is how `%zz` is caught — `url.Parse` itself does
  not validate `RawQuery`), and any query key other than `workspace` (`:129-133`). `%74oken`
  decodes to `token` and is treated as a secret. All eight cases in the table test pass.
- False positives are the safe direction: a benign extra query param on a committed `.mcp.json`
  tightens it to `0600` (see info 4 for the one-way consequence).
- **chmod-before-write order is correct and closes the window.** `:101-105` chmods before `:106`
  writes. New file: `Chmod` returns `ENOENT` (ignored via `os.IsNotExist`, which also matches
  Windows `ERROR_FILE_NOT_FOUND`) and `os.WriteFile` then *creates* at `0600` — no readable window
  at all. Existing `0644` file with a secret: `Chmod 0600` happens before `O_TRUNC`, so the file is
  never briefly `0644` while holding the token.
- A `chmod` failure now aborts before the write (`:102-104`) rather than after — strictly better
  than the previous write-then-chmod ordering.
- TOML path gets the same treatment (`mergeCodexTOMLEntry:230`), so Codex did not regress.

**3. Privacy (`mcp_client_config.go:294-303`)**

- The entry is `{"serverUrl": baseURL}` with `baseURL = resolveMCPURL(...)` — no
  `buildWorkspaceURL`, so no `?workspace=` is written to a file shared by every project. Asserted by
  equality against the bare URL at `mcp_client_config_test.go:837-839`.
- Unrelated servers survive: `mergeJSONMCPEntry` mutates only `raw[sectionKey]["nano-brain"]`
  (`:61-79`) and round-trips everything else through a generic map. Asserted at `:823-826`
  (`other` entry preserved) and by the pre-existing `TestMergeJSONMCPEntry_PreservesUnrelatedKeys`.
- A declined overwrite leaves the file byte-identical (`:842-855`).

**4. Tests**

- Isolation: `isolateHome` (`:858-866`) redirects `HOME`, `USERPROFILE`, `XDG_CONFIG_HOME`, and
  `APPDATA` to temp dirs and is called by all eight wizard tests (`:605`, `:626`, `:648`, `:673`,
  `:701`, `:727`, `:752`, `:812`) — without it, an extra Windsurf prompt would shift the canned
  answer sequence and could write the developer's real `~/.codeium/...` file. I confirmed no other
  test reaches `promptMCPClientConfig`: `init_test.go` stubs `registerWorkspaceFn`
  (`init.go:36`, `init_test.go:58`), and the only production caller is `init_register.go:66`.
- The mode tests are genuinely meaningful: each case seeds a real `0644` file in a fresh
  `t.TempDir()` and asserts the resulting `Perm()`, covering both the "keep" and "tighten" branches.
- The new tests do cover the claimed edge cases: relative XDG, empty HOME, null root, `serverUrl`
  as `oldURL`, unrelated-server preservation, bare-URL (no workspace) and declined overwrite.
  Gaps are listed as minors 3 and 6.
- No `t.Skip`, `.only`, TODO/FIXME, or `panic(` was added by the diff.

**5. Docs (`docs/SETUP_AGENT.md:44`, `:289-300`)**

- The manual JSON shape matches the implementation exactly:
  `{"mcpServers": {"nano-brain": {"serverUrl": "http://localhost:3100/mcp"}}}` — same section key
  (`mcpServers`), same entry key (`serverUrl`), same value the wizard writes.
- It matches the issue's shape (issue #744 shows `serverUrl` for remote servers). The one deliberate
  deviation is that the issue's example carries `?workspace=<name-or-hash>` while the wizard writes
  the bare URL; that is correct for a global, project-shared file and is explicitly documented in
  step 8 (`:44`), consistent with the existing global-Codex rationale.
- Paths in the doc (`~/.codeium/windsurf`, `~/.codeium/windsurf-next`, `~/.config/devin`,
  `%AppData%\devin`) match `detect.go` and the issue.
- The "session harvest is not supported" note matches the issue's option 3 and its AES-GCM /
  embedded-key rationale.
- No TOC or other client list elsewhere needed updating (`grep -rn "Codex" docs/ README.md` returns
  only `SETUP_AGENT.md`).

**Other checks**

- `#725` is cited correctly: its item 2 is literally "only tighten permissions when the file actually
  contains a token; preserve existing mode otherwise" — the `writeMCPConfigFile` comment
  (`mcp_client_config.go:92-95`) is accurate.
- No unused identifiers: `detectWindsurfConfigPaths` (`:296`), `writeMCPConfigFile` (`:86`, `:230`),
  `entryHasSecret` (`:101`), and the `serverUrl` fallbacks (`:70-72`, `:403-405`) all have callers in
  the diff.
- Commit message is subject + body with no attribution footer.

## Summary

The change does what #744 asks and does it conservatively. Path detection is absolute-only and
fail-closed, the JSON merge preserves unrelated servers and handles a `null` root, the Windsurf
entry is written with the bare URL and no workspace binding, and the chmod-before-write ordering
genuinely prevents a credential from being readable under the old mode. Existing test suites still
pass (`go build ./...`, `go vet`, `go test -race -short ./cmd/nano-brain`), and the new tests are
isolated from the developer's real client configs.

The findings are non-blocking: one narrow Windows/Git-Bash detection gap (minor 1), one latent
nested-value hole in the `entryHasSecret` guarantee (minor 2), an untested absolute-XDG branch
(minor 3), stale comments that now contradict the code (minor 4), a pre-existing non-atomic
whole-file rewrite of a now user-shared global config (minor 5), and two small test gaps (minor 6).
None of them can corrupt a user's config, leak a credential, or bind a workspace into a global file.

## Resolution record

The author addressed the review findings before the branch was pushed:

- **Minor 1 (Windows `HOME`)** — `detect.go:287-289` now falls back to `USERPROFILE` when `HOME` is not absolute, so Git Bash `HOME=/c/Users/...` no longer hides Windsurf stable/Next.
- **Minor 2 (nested values)** — `entryHasSecret` now treats any string inside a nested `headers`/`env` table as a credential and recurses into deeper maps; `TestEntryHasSecret` covers both the URL and nested-map cases.
- **Minor 3 (absolute XDG)** — `TestDetectWindsurfConfigPaths` now creates an absolute `XDG_CONFIG_HOME/devin` and asserts it overrides `~/.config/devin`.
- **Minor 4 (stale comments)** — the two mode-test comments, the "three supported clients" comment, and the `oldURL` contract comment were updated to match the code.
- **Minor 5 (non-atomic rewrite)** — deferred: pre-existing `os.WriteFile` behaviour, not introduced by this change. Follow-up material for the config-hardening lane.
- **Minor 6 (test gaps)** — `TestPromptMCPClientConfig_MultipleWindsurfClients` covers two installed clients producing two prompts; `TestMergeJSONMCPEntry_ServerURLFallback` covers `url` winning over `serverUrl`.

Re-verified after the fixes: `go build ./...`, `go test -race -short ./...` (all packages), and the focused wizard/mode/secret tests all pass.
