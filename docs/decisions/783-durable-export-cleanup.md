# Durable cleanup of obsolete session exports

Issue: #783. Lane: high-risk; change type: bug-fix.

The reconciliation transaction records obsolete exports before it commits.
Known paths are deduplicated by path; an unreadable directory instead produces
an unresolved entry keyed by folder and session filename marker. Each entry
retains the hashes of obsolete contents, so edited files are not deleted.
Workspace deletion cascades to the queue, and workspace reset clears it in
the reset transaction.

A server worker scans immediately and once per minute independently of the
harvester and summarizer. Serve-only proxies do not run it because they may
share the database without sharing the export filesystem. A failure retries with exponential backoff, capped
at ten attempts. The final failure leaves the row marked stuck and visible in
`/api/status`; no successful removal is inferred from a read error. The worker
locks the session against reconciliation and refuses to delete a file matching
any currently stored document content in that workspace, including content
shared by a different session. A file-backed index row for the exact candidate
path is ignored, so an export cannot block its own deletion. This conservative check can keep an otherwise
obsolete export queued until the live document changes or is removed; it logs
a warning and eventually marks the row stuck rather than risking data loss.
Workspace-level advisory locks serialize cleanup against session reconciliation
and summary persistence. A per-workspace in-process mutex also covers the entire
disk write and cleanup read/remove sequence; backfill uses the same database
advisory lock in its separate process and rechecks that its document is current
before writing. Warnings follow the retry schedule.

Discovery is restricted to the current `summarization.output_dir` and the
workspace-hash folders, including folders named before a workspace rename.
Only an exact hash suffix is matched; an ambiguous registered hash prefix is
retained as unresolved and not removed. An unreadable root or candidate
folder is also recorded as unresolved for retry. Relative output directories are resolved to absolute
paths at startup. Legacy same-name folders remain untouched. Paths used
by an earlier output directory or `backfill-summaries --output-dir` were not
recorded and cannot be discovered automatically. To clean those, inspect the
old location manually, verify the workspace and session owner, and remove the
obsolete exports. A stuck entry remains visible until a workspace reset or
deletion; operators should resolve its reported path before resetting.

Follow-up: ambiguous 12-character workspace hash prefixes currently fail closed
and require manual resolution; this change does not redesign that identity scheme.
