## Discovery

Inspect only `<leaf>/<parent>/subagents/*.jsonl` for parent transcript files present directly in the leaf. Do not recurse, follow directory symlinks, or inspect unrelated nested JSONL artifacts. Inspect at most 1,000 directory entries per parent and report truncation. Entries past the bound are not guaranteed to be harvested.

## Attribution

Subagent records with a cwd use the existing deepest-root attribution. For a record without a cwd, use the parent's attribution at that record's timestamp when it can be established; if timing or ownership is ambiguous, drop it. Where all parent records attribute to the same registered owner, that owner is unambiguous even without timestamps. Apply the existing segmentation and K=2 boundary exclusion to the resulting ownership sequence.

Parent records in a boundary exclusion window cannot supply inherited ownership; equal timestamps inherit no owner if any parent record at that instant is excluded. Invalid or unordered timestamps prevent timeline attribution, but do not invalidate an otherwise unique parent owner. If the parent cannot be parsed, explicitly attributed child records remain eligible and cwd-less records are dropped; that failure is not cached.

## Identity and provenance

Identity is `summary://claude/<parent>/subagent/<agent-id>`, independent of the parent document and stable across scans. Store parent session and agent identifiers in metadata and tags. Reconciliation and cache invalidation must account for both the child and parent file stamps.

## Volume

Subagents use raw fallback to avoid unbounded extra provider calls; the existing transactional writer remains responsible for their documents. The bounded discovery is on whenever Claude harvesting is enabled; there is no separate switch. A synthetic 10,000-record, 11 MB JSONL sample parsed at 156.76 MB/s on an Apple M1 Max (`go test ./internal/harvest -run '^$' -bench '^BenchmarkClaudeSubagentParse$' -benchtime=3x`). At that measured parser rate, 901 MB is about 5.75 seconds of CPU parsing in isolation; this is not an end-to-end estimate and excludes parent rereads, storage, indexing, and I/O variability. Raw mode makes zero summarizer calls for subagents.
