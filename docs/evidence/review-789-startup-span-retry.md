# Independent review of startup span repair (#789)

Reviewer: 7D67DA89 (graph and cache), 506F0AD9 (retry lifecycle)
Review Verdict: PASS

Both reviewers approved the watcher changes in `0214d9f`. The first round
found that cached files could keep retries pending forever with graph
indexing enabled and that individual repair failures could clear retries
too early. The revised tests cover both graph modes, failed extraction
and the difference between a failed delete and a successful zero-row delete.

The lifecycle reviewer withdrew a concern about missing admission after
restoring an indexed parent with a primed cache. The retry rebuilt the
admission set, extracted once and cleared pending state. A later tick did
no further work. A separate race test exercised the real watcher timer.
See [the smoke evidence](smoke-e2e-789-startup-span-retry.md) for its limits.
