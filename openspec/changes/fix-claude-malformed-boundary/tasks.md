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

## 3. Docs, gates, E2E, archive

- [x] 3.1 `internal/harvest/AGENTS.md`: malformed-line rule
- [x] 3.2 gofmt, vet, build, `-race -count=3 ./internal/harvest/`, short suite, integration suite, `git diff --check`
- [ ] 3.3 E2E old vs new on `nanobrain_test`/`:3199`
- [ ] 3.4 `openspec archive fix-claude-malformed-boundary -y` and validate
