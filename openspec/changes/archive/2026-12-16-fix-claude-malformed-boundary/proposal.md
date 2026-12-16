## Why

Issue #788. The Claude transcript harvester skips any line that is not valid JSON (`parseClaudeJSONL`, `internal/harvest/claudecode.go`). Multi-cwd segmentation (#764) only sees the records that survive, and a record without a cwd stays with the previous owner. So if a malformed line is the record where the cwd moved to another workspace, and the records after it carry no cwd, the move disappears and those records are attributed to the previous workspace.

Measured on 1,433 local transcripts (1.2M records): 1 file has malformed complete lines (2 lines), and no user/assistant record lacks a cwd, so the misattribution did not happen in that data. This is a fail-closed hardening fix for an input the harvester already sees, kept as small as possible.

## What Changes

- The harvester's transcript parse keeps a placeholder for each malformed complete line (a line that is not valid JSON, or valid JSON with no `type`), at its position, instead of dropping it silently. The placeholder attributes to no workspace, so it is a segment boundary on both sides and the existing K=2 drop applies to the neighbours.
- Records without a cwd that follow a placeholder stay unattributed until the next record that carries a cwd, instead of inheriting the owner from before the bad line.
- A final line with no terminating newline that fails to parse is still treated as an incomplete write: no placeholder, and it is read again once the file changes.
- Each malformed line is logged once per parse with the file and the line number.
- Placeholders are never rendered and never count as conversation or toward `message_count`.
- A transcript with nothing left once placeholders are removed is skipped, as today.
- A transcript with a placeholder but no record that carries a real cwd fails closed: nothing is written for it, because the bad line may have held the only cwd.

## Capabilities

### New Capabilities

### Modified Capabilities
- `claude-harvest-attribution`: adds one requirement for malformed lines. The base requirements from #764 are still in the unarchived change `feat-764-multi-cwd-segmentation`, so the delta uses ADDED Requirements.

## Impact

- Code: `internal/harvest/claudecode.go` (parse) and `internal/harvest/claudecode_segments.go` (segmentation). No schema, API, MCP or config change.
- `ClaudeSource.Read` and `parseClaudeParentStrict` keep their current behaviour; only the harvester's transcript parse emits placeholders.
- Existing documents: a transcript that has a malformed line in the middle of a single-owner run gets a new plan signature (segmented instead of whole), so on its next harvest its document is replaced in place through the existing reconciliation. Measured on local data that is 1 transcript.

## Non-goals

- Refreshing whole transcripts that were stored before they finished growing. Whole documents are presence-based by design (`upToDate`); that is separate from #788.
- Content markers or provenance tags for incomplete tails (the earlier prototype). Not needed for this fix.
