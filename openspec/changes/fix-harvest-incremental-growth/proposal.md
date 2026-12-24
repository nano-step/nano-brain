Tracking: none; found while profiling a live daemon.

## Why

The Claude/CCS harvester stores the first copy of a transcript it sees and never updates it. A live session is therefore searchable only up to the moment it was first harvested. Measured on one installation: 52 of 70 whole sessions had less than 90% of their lines indexed.

Three more faults share the same code path:

- A subagent is re-parsed whenever its parent grows. If the parent changes while it is being parsed, the subagent is re-planned without it and its document is rewritten, then rewritten back on the next cycle.
- Every rewrite deletes and re-inserts all chunks, so unchanged text gets new chunk ids and is queued for embedding again.
- A transcript with a line over 10 MB fails with "token too long" and is read again, and fails again, on every cycle.

## What Changes

- A stored raw (not LLM-summarized) document follows its transcript as it grows.
- A raw write reconciles chunks by content hash: unchanged chunks keep their id and embedding, only new ones are inserted and only vanished ones are deleted.
- A subagent depends on its parent only when it has conversational records without a cwd, or no cwd at all. If the parent cannot be read consistently, a stored subagent document is kept while its workspace still owns its records.
- A line over 10 MB is handled like a malformed line: an unattributed boundary, never loaded whole.
- When one session id has several copies, only the longest readable file is harvested, and losing it never deletes or shortens what it stored.

LLM-summarized documents keep today's behaviour: an append does not run the summarizer again.

## Capabilities

### New Capabilities

### Modified Capabilities
- `claude-harvest-attribution`: adds requirements for growth, subagent stability, oversized lines and duplicate copies.

## Impact

- Code: `internal/harvest/claudecode.go`, `claudecode_segments.go`, `claudecode_subagents.go`, `claudecode_discovery.go`. No schema, API, MCP or config change; session documents get a `source_file` metadata key.
- Existing truncated documents catch up over the cycles after an upgrade, at a fixed number of chunks per cycle, because the processed-file cache is in memory only.
- Lane: normal, bug-fix.

## Non-goals

- Refreshing LLM summaries.
- The OpenCode and Pi harvesters, which have their own copies of the write path.
- Collecting `content_blobs` rows orphaned by other writers.
