## Context

`ClaudeCodeDiscoveryHarvester` found one projects leaf per registered workspace and ran one `ClaudeCodeHarvester` per (leaf, workspace). A harvester skipped any transcript with 2+ distinct canonical cwds, and any single cwd that was not exactly its workspace root. Claude stores a transcript under the leaf of the directory the session started in, so a session that moved from workspace A to workspace B lives in A's leaf; B's harvester never looks there.

## Decisions

### 1. Attribution: deepest registered root
`cwdAttributor.ownerOf(cwd)` canonicalizes the cwd, then walks from the cwd up to the filesystem root. The first ancestor that is a registered workspace root decides the owner, which is the deepest root by construction. If two different workspaces are registered at that same physical root the cwd is ambiguous and attributes to none. A cwd inside no registered root attributes to none. Relative cwds attribute to none (they cannot be resolved against the daemon's own cwd). The attributor is built once per harvest cycle: roots are canonicalized once and indexed by case-folded path, so an ancestor is a map lookup instead of a scan over every registered workspace (a real database can hold hundreds), and answers are cached per cwd.

### 2. Canonicalization (reused, not new)
Roots and cwds are compared with the existing `sameFilesystemPath` / `canonicalFilesystemPath`:
- `filepath.Clean` removes trailing slashes and `/.` spellings.
- `EvalSymlinks` resolves symlinks, so a workspace registered through a symlink matches a transcript that recorded the real path, and the other way round.
- The result is NFC-normalized after symlink resolution, so NFC and NFD spellings of one directory are equal.
- On case-insensitive volumes (default macOS APFS) `EvalSymlinks` does not fold case, so when the strings differ and both paths exist `os.SameFile` is the ground truth. Walking ancestors means a deleted subdirectory still resolves through its nearest existing ancestor.
- The known residual edges of #762 (NFC conflation on normalization-sensitive filesystems, case-variant dedupe) stay out of scope; both fail closed or need adversarial layouts.

### 3. One harvester per leaf, persist to every owner
A transcript is read once per leaf. `planClaudeOwners` returns one plan per attributed workspace, and each plan is written under that workspace's hash (the document identity is already (source_path, workspace)). The other workspaces' segments are therefore persisted by the leaf harvest instead of being dropped. A leaf shared by several workspaces (encoded-leaf collision) is no longer harvested once per workspace.

### 4. Segments and records without cwd
A segment is a maximal run of consecutive records with the same owner, so a move between root and subdirectory stays one segment. A record with no cwd takes the owner of the record before it; leading records with no cwd take the owner of the first cwd-bearing record. A transcript with no cwd at all keeps the old rule: it belongs to the leaf's workspace, and is dropped when several workspaces share the leaf. Ambiguity (an owner that resolves to none, a duplicate root) always drops.

### 5. Boundary rule: K = 2 conversational records per side
At each transition between segments with different owners (including owner to none and none to owner) the last 2 user/assistant records of the earlier segment and the first 2 of the later one are dropped, together with non-conversational records between them. Non-conversational records are never rendered, so only user/assistant records count toward K.
Why 2: the working directory changes on the record that follows the `cd`. One tool round trip is an assistant record plus the user record carrying its result, so the turn that straddles the move is covered on both sides, while conversation that is clearly inside a workspace is kept. A cwd-less record next to a move attaches to the earlier segment and falls inside its window. A segment shorter than the window on both sides is dropped entirely. Owners left with no conversational record get no document. Raising K trades recall for safety; it is one constant (`claudeBoundaryRecords`).

### 6. Non-adjacent segments
When the transcript returns to a workspace (A, B, A) the segments of A are stored in order in one document with a visible `segment break` marker line where records were omitted. The marker names no workspace.

### 7. Provenance and audit
When a transcript is not stored whole, the raw document metadata gets `segmentation`: transcript name, `boundary_records`, one entry per persisted segment (`line_start`, `line_end`, `kept`, `boundary_dropped`) and `omitted` counts (`other_workspace`, `unattributed`). It never contains another workspace's path, name or hash. Each transcript logs records, owners, kept and dropped counts; each segmented document logs its omitted counts. The summarizer path has no metadata channel, so there provenance is the log only.

### 8. Re-parse avoidance
The old early skip (a document already exists) is only valid with one owner. Path-bound harvesters now remember transcripts they fully processed, keyed by path, size and mtime, in memory for the daemon's lifetime. A grown transcript is re-planned; owners that already have a document are skipped by the per-owner presence check, so existing documents are never overwritten and a new owner reached by the later records is added. After a restart each transcript is parsed once.

### 9. Measured basis for K, and accepted residuals
On 2477 cwd changes across local transcripts, 2414 (97.5%) first appear on a user record: the tool_result right after the assistant tool_use that ran the command, or the next user prompt. With K = 2 the tool_use that issued the move is therefore inside the dropped window on the earlier side. Residuals accepted: reads of absolute paths in another workspace with no cd are invisible to cwd attribution (as before); both owners' documents carry the same session id, which shows two workspaces shared a session but not where the other lives; a workspace registered at a high directory (for example the home directory) now owns unregistered projects below it that have no deeper root; a deleted session document is written back by the next harvest, as it was before this change.
A skip from the cache first confirms that every workspace the transcript was persisted to still has its document (a forced re-init deletes them without touching the transcript), so a reset is repaired on the next cycle and the disk summary backfill keeps running each cycle. The processed-file cache is keyed by a fingerprint of the registered workspace set (a new workspace clears it, so records dropped earlier are re-planned) and stamps the file before it is parsed (records appended during processing are picked up next cycle).

### 10. Ownership revisions: replace in place on a shape change, not on growth (review rounds 2 and 3)
Every stored document carries a `harvest-sig:<hash>` tag: the hash of the owner's segments as (first line, last line, content digest of the kept records), where the transcript's still-open last segment has no end line and is digested only up to its first kept record. When the harvester re-plans a transcript it compares each owner's signature with the stored one:
- equal: the document is left alone. A segment that merely grows keeps its signature, so an ordinary append is not re-summarized (unchanged from before);
- different: the document is replaced **in place**. The upsert keeps the document id, so saved ids and `supersedes` links still resolve, and the old chunks are deleted in the same transaction so removed text cannot stay searchable (the summarizer path now does this too);
- an owner that holds a signed document but no longer owns any record has it deleted.
A transcript kept whole carries the fixed signature `whole` and stays presence-based as it always was: the first stored copy wins (two profiles can hold different copies of one session id, `TestClaudeDiscovery_NonSharedProfilesSameSessionIDFirstWins`), so a whole document is replaced only when the plan stops being whole, never for its content. A signature that includes content catches a transcript rewritten in place with unchanged line ranges (a compaction, a redaction). The one case it cannot see is a rewrite that touches only the open last segment after its first kept record, which is indistinguishable from an append.

A document without a signature predates segmentation. On master a session was persisted only when its records had exactly one cwd and that cwd was the bound workspace root (a multi-cwd session was skipped), or when it had no cwd at all, or when no workspace path was bound. A nested child root is strictly deeper than the exact root, so it cannot own any record of such a document, and in the cwd-less and unbound cases the current planner also keeps the whole transcript for the bound workspace. A legacy document therefore never holds child-owned content, is treated as up to date while its plan is whole, and is deliberately not migrated or removed (`TestClaudeDiscoveryLegacyUnsignedParentDocumentIsLeftAlone` preseeds one of each kind).

Chosen over holding back a provisional tail because a tail hold would still lose the returning records and would delay every live session. The cost is that records near a not-yet-seen boundary are searchable in their own workspace until the next cycle sees the boundary.

### 11. Atomic reconciliation
All database work of one transcript is reconciled in two phases. Preparing runs every LLM call and decides, per owner, what to write, without touching the store. Committing then runs every database change in ONE transaction: each owner's document and chunk replacement (in place) and the deletion of owners that no longer own any record. This holds for summarized documents too: the summarizer exposes `PrepareSummary` (pipeline only) and `PersistPreparedInTx` (the same upsert and chunk replacement as `Save`, inside the caller's transaction). A failing write, whether the first or the second owner's, rolls everything back and leaves the previous state exactly as it was; the run is not remembered, so the next cycle retries. Disk side effects (exports, link extraction, chunk enqueueing) run only after the commit. Tests inject the failure with a Postgres trigger, in raw mode and on the production summary path (`TestSummarizedReconciliationIsAtomic`, `HarvestSummarizer` over a real `Persister`). A summarizer without transactional preparation is rejected before it can persist anything.

### 12. Disk exports are isolated by workspace identity; cleanup is best effort
This section records the original #780 design. The #783 update below supersedes its cleanup and retry behavior.
The export folder is `<name-slug>-<hash12>` and the file name ends in `--<hash12>`, so same-named workspaces, and several owners of one session, never share a path (before, the folder was the name slug alone and the collision suffix hashed only the session id, so a third owner overwrote the second). Normal writes and `backfill-summaries` both go through `BuildDiskPath`.

**Legacy folders (name slug only) are never touched**: not written, moved or deleted, because several same-named workspaces may have shared one, so no file in it is provably this workspace's. The earlier plan to delete byte-identical files there is dropped.

When a stored document (a summary or a raw document) is replaced or deleted by a reconciliation, the harvester tries to remove its export file **after the transaction commits**, never inside it. Only files in that workspace's own new-layout folder whose name carries the source and title and whose SHA-256 equals the replaced content are removed. Edited files and other workspaces' exports are never touched. A file that is already gone is not an error. Every file that cannot be removed (unreadable, permission denied, removal error, disk export disabled) is logged as a WARN naming the full leftover path, the owning workspace hash and the reason, and the harvest carries on: a failed removal never fails or rolls back anything.

**Update for #783:** Durable cleanup replaces the best-effort behavior described above. See [the cleanup decision](../../../docs/decisions/783-durable-export-cleanup.md) for the queue, retry lifecycle, and handling of unreadable folders. Discovery covers the currently configured output directory only. Historical custom `backfill-summaries --output-dir` locations and former output directories were not recorded and cannot be discovered automatically; inspect those locations and manually remove files after verifying the workspace and session owner.

An export may remain temporarily after an ownership change while a queued retry is pending. Repeated failures remain visible as stuck entries and warnings identify the path and workspace.

### 13. Identity decides directory equality
`sameFilesystemPath` no longer accepts canonical-string equality alone. When both paths exist `os.SameFile` decides in both directions, so two distinct directories whose names differ only in Unicode normalization (ext4) do not match (#762). When either path is missing, only a byte-identical resolved spelling matches and everything else fails closed.

The attributor follows the same rule: roots are indexed, and ancestors looked up, under an NFC + lower-case key that only finds candidates; every candidate is confirmed with `sameFilesystemPath` fed the original resolved spelling (`resolveWithMissingTail` keeps the spelling the filesystem returned). Before, the walk normalized the cwd to NFC first, so on Linux a cwd under an existing NFD directory could be attributed to a distinct NFC workspace. `TestCwdAttributorNFCAndNFDDirectoriesAreDistinct` creates both directories and runs on Linux (it skips on macOS, whose APFS folds the two spellings into one directory); the companion test covers the folding case.

## Rejected
- Dropping segments that belong to another workspace (the sanctioned fallback): rejected because the leaf harvest already has the records and the registered list, and B's history would otherwise stay unreachable.
- Boundary by time or by turn id: Claude records carry neither a reliable turn id nor a reliable cwd-change event.
- Storing the cwd of each segment in metadata: it would leak the other workspace's location.
