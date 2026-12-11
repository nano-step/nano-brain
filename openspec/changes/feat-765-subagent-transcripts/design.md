## Discovery

Inspect only `<leaf>/<parent>/subagents/agent-*.jsonl` for parent transcript files present directly in the leaf. Do not recurse, follow directory symlinks, or inspect unrelated nested JSONL artifacts. Inspect at most 1,000 directory entries per parent and report truncation. Entries past the bound are not guaranteed to be harvested.

## Attribution

Subagent records with a cwd use the existing deepest-root attribution. A cwd-less record inherits only if the complete parsed parent has exactly one unambiguous registered owner across all its records. Otherwise it is unattributed and dropped; timestamps never establish ownership. Apply the existing segmentation and K=2 boundary exclusion to the resulting ownership sequence.

Parent attribution uses a strict parser: malformed records, incomplete trailing lines, unrecognized records without a type, and read errors fail closed and prevent caching, while explicitly attributed child records remain eligible. A live parent is single-owner only over its parsed prefix; its file stamp invalidates the child cache when it grows, so reconciliation removes or replaces an inherited child document if the parent becomes ambiguous. A completely cwd-less parent is treated as uncertain.

## Identity and provenance

Identity is `summary://claude/<parent>/subagent/<agent-id>`, independent of the parent document and stable across scans. Store parent session and agent identifiers in metadata and tags. Reconciliation and cache invalidation must account for both the child and parent file stamps.

## Volume

Subagents use raw fallback to avoid unbounded extra provider calls; the existing transactional writer remains responsible for their documents. The bounded discovery is on whenever Claude harvesting is enabled; there is no separate switch. A synthetic 10,000-record, 11 MB JSONL sample parsed at 156.76 MB/s on an Apple M1 Max (`go test ./internal/harvest -run '^$' -bench '^BenchmarkClaudeSubagentParse$' -benchtime=3x`). At that measured parser rate, 901 MB is about 5.75 seconds of CPU parsing in isolation; this is not an end-to-end estimate and excludes parent rereads, storage, indexing, and I/O variability. Raw mode makes zero summarizer calls for subagents.
