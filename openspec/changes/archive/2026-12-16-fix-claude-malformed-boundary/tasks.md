## 1. Tests first (red)

- [x] 1.1 `TestParseClaudeTranscriptPlaceholders` (middle line, no-type line, 0xff line vs 0xff in string, malformed line then blank lines, malformed unterminated tail, valid unterminated tail, `parseJSONLFile` unchanged). Scenarios: Trailing incomplete line, Valid unterminated last line, Other parsers are unchanged
- [x] 1.2 `TestPlanMalformedAtWorkspaceMove`. Scenario: Malformed line at a workspace move
- [x] 1.3 `TestPlanMalformedInsideSingleOwnerRun`. Scenario: Malformed line inside a single-owner run
- [x] 1.4 `TestPlanMalformedBeforeFirstCwd`. Scenario: Malformed line before the first cwd
- [x] 1.5 `TestPlanOwnersPlaceholderEdgeCases`. Scenarios: Only placeholders remain, Placeholder without any real cwd, Message count excludes placeholders
- [x] 1.6 `TestInheritParentCwdsSkipsPlaceholder`. Scenario: Other parsers are unchanged
- [x] 1.7 Integration `claudecode_malformed_788_integration_test.go` (move, trailing tail stays whole, cwd-less doc unchanged)
- [x] 1.8 Capture the failing run on master in `.omc/state/788/red.txt`

## 2. Implementation

- [x] 2.1 `parseClaudeJSONL` takes a mode (`parseLenient`, `parseBoundaries`, `parseStrict`); add `parseClaudeTranscript`; `malformed` field; pending-tail rule
- [x] 2.2 `claudeUnattributedCwd` constant, used by placeholders and `inheritClaudeParentCwds`
- [x] 2.3 `harvestClaudeTranscript` uses `parseClaudeTranscript` and logs each placeholder's file and line
- [x] 2.4 `planOwners` placeholder handling (empty, legacy whole, fail closed without real cwd)
- [x] 2.5 Tests green in `.omc/state/788/green.txt`

## 2b. PR #801 review fixes

- [x] 2b.1 Undecided plans skip reconciliation (`planOwners` returns undecided; caller skips before `sessionDocs`, caches empty owners). Tests: signed whole doc survives an all-malformed rewrite; signed whole doc survives a cwd-less rewrite with a placeholder
- [x] 2b.2 Termination decided from scanned bytes (split func), `fileEndsWithNewline` removed. Test: newline appended to the file after the scanner reached EOF does not create a placeholder
- [x] 2b.3 `inheritClaudeParentCwds` stops inheriting after a child placeholder. Tests: unit, plus integration with a single-owner parent and more than 2 cwd-less child records after a malformed line

- [x] 2b.4 A transcript with a placeholder collects no obsolete owners. Tests: signed subagent summary survives a rewrite to a malformed first line plus cwd-less records; signed whole short session survives a rewrite where every record falls inside the boundary drop

## 3. Docs, gates, E2E, archive

- [x] 3.1 `internal/harvest/AGENTS.md`: malformed-line rule
- [x] 3.2 gofmt, vet, build, `-race -count=3 ./internal/harvest/`, short suite, integration suite, `git diff --check`
- [x] 3.3 E2E old vs new on `nanobrain_test`/`:3199`
- [x] 3.4 `openspec archive fix-claude-malformed-boundary -y` and validate
