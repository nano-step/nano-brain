## Context

`harvestClaudeTranscript` parses a transcript with `parseJSONLFile` (lenient), optionally inherits cwds for a subagent child from its parent (`inheritClaudeParentCwds`, #765), then `planOwners` sends path-bound harvests through `planClaudeOwners`. That function segments by `cwdAttributor.ownerOf(cwd)`, where owner `""` means no workspace. Records with an empty cwd keep the current owner. `boundaryDropped` drops 2 conversational records on each side of every segment change. A relative cwd (the subagent sentinel `"unattributed"`) always resolves to owner `""`.

## Goals / Non-Goals

Goals: a malformed complete line is a boundary in both directions, cwd-less records after it fail closed, a trailing incomplete line is retried later, and the change stays small. Non-goals: see proposal.

## Decisions

1. **Placeholder record, harvester parse only.** Add `parseClaudeTranscript(path string) ([]claudeCodeMessage, error)` = `parseClaudeJSONL(path, parseBoundaries)`. `parseClaudeJSONL` takes a mode instead of `strict bool`: `parseLenient` (used by `parseJSONLFile`, unchanged behaviour), `parseBoundaries` (new) and `parseStrict` (used by `parseClaudeParentStrict`, unchanged). In `parseBoundaries`, a line that fails `json.Unmarshal` or has an empty `type` becomes `claudeCodeMessage{Cwd: claudeUnattributedCwd, line: lineNo, malformed: true}`, with a new unexported field `malformed bool`. `harvestClaudeTranscript` switches to `parseClaudeTranscript`; `ClaudeSource.Read` keeps `parseJSONLFile`, so its first-cwd lookup never sees the sentinel.
   - Rejected: a placeholder in `parseJSONLFile` for everyone. `ClaudeSource.Read` takes the first record with a cwd as the session cwd and would read the sentinel.
   - Rejected: dropping the whole transcript. It loses a 17k-line transcript for one bad line, which is the one measured case.
2. **Reuse the existing sentinel.** Add `const claudeUnattributedCwd = "unattributed"` and use it both here and in `inheritClaudeParentCwds`, which already writes that literal. As a relative path it resolves to owner `""` in `ownerOf`, so `segmentClaudeTranscript` and `boundaryDropped` need no change for the boundary itself. Because the placeholder carries a cwd, `cur` becomes `""` at the placeholder and the cwd-less records after it stay unattributed until the next record with a real cwd. Because it carries a cwd, the subagent `needsParent` check and `inheritClaudeParentCwds` do not overwrite it.
3. **Trailing incomplete line, decided from the bytes read.** The scanner uses a split function that wraps `bufio.ScanLines` and records whether each token ended with `\n` (the advance includes the delimiter). A failed parse is held as `pending` together with that flag; the next non-blank line commits it as a placeholder (a whitespace-only line is a failed line, so it commits the previous one and becomes the new pending). Empty lines do not commit or clear it. After the loop a pending failure is committed only if its own token was terminated. The file is never read a second time to decide this, so a writer finishing the line after the scanner reached EOF cannot turn a partial token into a placeholder (PR #801 review). The strict parent mode keeps its current stat-based checks.
4. **Undecided ownership skips reconciliation.** `planOwners` returns `(plans []claudeOwnerPlan, undecided bool)`. It first computes `real`, the records without `malformed`.
   - `len(real) == 0`: undecided.
   - `workspacePath == ""` (legacy whole mode): the whole plan built from `real`.
   - The `hasCwd` scan runs over `real`. With no real cwd and any placeholder: log a `Warn`, undecided (the bad line may have held the only cwd). With no real cwd and no placeholder: today's rule, using `real`.
   - Otherwise `planClaudeOwners(sessionID, msgs, attributor)` with placeholders in place.
   `harvestClaudeTranscript` returns `skipped` for an undecided transcript before `sessionDocs` and reconciliation, so it never writes or deletes anything, including signed whole documents stored from this file or from another profile's copy with the same session id (PR #801 review). It records the stamp with no owners in the processed-file cache, so an unchanged file is not parsed and logged again every cycle. The existing ambiguous-leaf branch (`failClosedWithoutCwd`) keeps its current behaviour.
4b. **A transcript with a placeholder never deletes a document.** When any parsed record is a placeholder, `harvestClaudeTranscript` writes its plans as usual but collects no obsolete owners. A bad line is uncertain evidence, so it may add or replace documents but never remove one. This covers a short session whose only records fall inside the boundary drop, and a subagent child whose surviving records only carry the unattributed sentinel; in both cases planning yields no owner and the old signed document would otherwise be removed (PR #801 review, second round). The cost is that an ownership change seen while a transcript has a bad line leaves the old owner's document until the file is clean.
4a. **Subagent inheritance stops at a placeholder.** In `inheritClaudeParentCwds`, after a child placeholder, cwd-less child records get `claudeUnattributedCwd` instead of the parent's cwd until a later child record carries a real cwd (PR #801 review).
5. **No render or count change needed.** A placeholder has an empty `Type`, so `isConversational`, `renderClaudeCodeMarkdown` (switch on `user`/`assistant`) and message counts ignore it. It sits in an owner `""` segment, so it never reaches a plan and never enters a segment digest.
6. **Cache stays on.** For a complete malformed line the plan is deterministic for a given file stamp, so caching it is correct, and re-parsing every cycle would repeat the same work. The issue suggested not caching; this is the stated reason for keeping it.
7. **Logging.** The parser stays logger-free. `harvestClaudeTranscript` logs one `Warn` per placeholder with `file` and `line` right after the parse. Measured at 2 lines in total locally, so no rate limit is needed. The harvester already skips unchanged files through the cache, so it does not repeat every cycle.

## Risks / Trade-offs

- A single-owner transcript with a malformed line becomes segmented: up to 2 conversational records on each side of the bad line (4 in total) are dropped from the document and its provenance records it.
- PR #801 review found two cases where the first version deleted stored documents (decision 4) and one race at the tail check (decision 3); both are fixed by not reconciling undecided transcripts and by not re-reading the file.
- A placeholder as the last complete line closes the previous owner's segment, so it gets a full digest. If the same owner later appends, that segment is open again and the signature changes once, which rewrites the document once with the same kept content. Self-limiting. Accepted, since the issue asks for exactly that.
- A malformed line before the first real cwd turns the leading cwd-less records into owner `""`. They are non-conversational in practice, so nothing persisted changes.
- Mixed-version rollout: the plan signature changes only for transcripts with malformed lines, and reconciliation replaces the document in place.

## Migration / Rollback

No migration. Rollback is a revert. A transcript that was re-planned as segmented goes back to whole on its next harvest after the revert, through the same reconciliation.

## Test Strategy

Unit tests in `internal/harvest` (package-internal, beside `claudecode_segments_test.go`, reusing `rec`/`recs`/`twoWorkspaces`/`planFor`):
- `TestParseClaudeTranscriptPlaceholders` (fixtures in `t.TempDir`): a malformed middle line becomes a placeholder with its line number; a valid JSON line without `type` becomes one too; a raw 0xff line is a placeholder while 0xff inside a JSON string stays a record; a malformed line followed only by blank lines and a final `\n` is a placeholder; a malformed unterminated last line yields none; a valid unterminated last line is kept as a record; `parseJSONLFile` on the same fixtures still skips bad lines and emits no placeholder.
- `TestPlanMalformedAtWorkspaceMove`: A records, placeholder, cwd-less user/assistant records, B records. A gets nothing after the placeholder, B gets nothing from before it, and K=2 drops on both sides.
- `TestPlanMalformedInsideSingleOwnerRun`: 10 A records with a placeholder at 6. Records outside K=2 on each side are kept, the plan is segmented and provenance counts the drops.
- `TestPlanMalformedBeforeFirstCwd`: cwd-less records, placeholder, then A records. The leading records are not in A's plan.
- `TestPlanOwnersPlaceholderEdgeCases`: all placeholders gives nil; cwd-less records plus a placeholder gives nil; cwd-less records without a placeholder keep the current whole plan; legacy mode (`workspacePath == ""`) returns a whole plan without placeholders, so `len(plan.msgs)` excludes them.
- `TestInheritParentCwdsSkipsPlaceholder`: a subagent child placeholder keeps the sentinel and is not given the parent cwd.

Integration test `internal/harvest/claudecode_malformed_788_integration_test.go`, using `newSegFixture` (`claudecode_segmentation_integration_test.go`) with a raw-bytes writer:
- Malformed line at an A to B move followed by cwd-less records: alpha's document contains none of the post-placeholder records and beta's contains none of alpha's.
- Single-owner transcript with a malformed unterminated last line: stored whole (no provenance metadata), so the trailing line is not a boundary. Then the rest of the line is appended with `\n`, and the next harvest parses the file again (the processed-file stamp changed) and finds no placeholder.
- Cwd-less transcript stored whole, then a malformed line is appended with `\n`: the next harvest writes nothing and the stored document is unchanged.
