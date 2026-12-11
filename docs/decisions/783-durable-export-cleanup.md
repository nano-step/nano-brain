# Durable cleanup of obsolete session exports

Issue: #783. Lane: high-risk; change type: bug-fix.

The reconciliation transaction records obsolete exports before it commits.
Known paths are deduplicated by path; an unreadable directory instead produces
an unresolved entry keyed by folder and session filename marker. Each entry
retains the hashes of obsolete contents, so edited files are not deleted.
Workspace deletion cascades to the queue, and workspace reset clears it in
the reset transaction.

A server worker scans immediately and once per minute independently of the
harvester and summarizer. A failure retries with exponential backoff, capped
at ten attempts. The final failure leaves the row marked stuck and visible in
`/api/status`; no successful removal is inferred from a read error. The worker
locks the session against reconciliation and refuses to delete a file matching
the currently stored session content. Warnings follow the retry schedule.

Discovery is restricted to the current `summarization.output_dir` and the
workspace-hash folders. Legacy same-name folders remain untouched. Paths used
by an earlier output directory or `backfill-summaries --output-dir` were not
recorded and cannot be discovered automatically. To clean those, inspect the
old location manually, verify the workspace and session owner, and remove the
obsolete exports. A stuck entry remains visible until a workspace reset or
deletion; operators should resolve its reported path before resetting.
