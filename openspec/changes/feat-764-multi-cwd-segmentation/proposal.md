## Why

Claude and CCS transcripts that contain more than one cwd are skipped for every workspace by the fail-closed rule from #756. In a real inventory that is 123 of 209 transcripts (58.9%, see `docs/evidence/feat-745-real-ccs-e2e.md`), so more than half of the session history is lost. Most of the extra cwds are subdirectories of the same project, reached through `/cd` or tool working-directory changes (#764).

## What Changes

- A cwd inside a registered workspace's root tree attributes to that workspace; the deepest registered root wins; a cwd inside no registered workspace attributes to none.
- A transcript is cut into segments (maximal runs of consecutive records with the same owner). Each segment is persisted only into the workspace it attributes to, including a workspace other than the one that owns the leaf directory.
- Records without a cwd attach to the previous segment, or to the first segment at the start of a transcript.
- At every transition between two different owners the last 2 and first 2 conversational records on either side are dropped. Moves between cwds of the same workspace are not transitions.
- Persisted documents carry provenance (line ranges, kept and dropped counts) in metadata when the transcript was not stored whole, and every transcript logs its counts.
- The privacy baseline stays: uncertain attribution drops the records. A transcript whose cwds all attribute to none persists nothing.

## Capabilities

### Modified Capabilities
- `claude-harvest-attribution`: multi-cwd transcripts are segmented per workspace instead of skipped

## Impact

- `internal/harvest/claudecode.go`, `internal/harvest/claudecode_discovery.go`, new `internal/harvest/claudecode_segments.go`.
- Risk (high-risk lane, privacy): data attributed to the wrong workspace. Mitigated by persisting a record only to the owner its own cwd resolves to, dropping around transitions, treating ambiguous roots as none, and keeping other workspaces' paths out of metadata.
- Behavior change on purpose: a transcript whose single cwd is a subdirectory of a workspace root is now harvested (it was skipped as a mismatch).
- Out of scope, follow-up: nested subagent transcripts (#765); discovering projects leaves of subdirectories that are not themselves registered workspaces; the filesystem-identity hardening in #762.
