# Review of #722, cleanup-orphan-storage

Reviewer: separate code-reviewer agent
Review Verdict: PASS

The first pass failed the change. It found no way to delete a live row on a migrated database, but the command didn't check that migration 36 was applied. The second pass covered the fixes and passed.

In the first pass, the reviewer ran six writers against two cleaners for 20 seconds. No embedding was lost and there were no deadlocks. With the lock removed from `intern_content_blob`, 334 document writes failed in the same test.

Left open after the second pass: no automated test covers the refusal below migration 36, only the smoke run. The reviewer's note on the `REINDEX` advice was applied afterwards, in the printed text and `design.md`.
