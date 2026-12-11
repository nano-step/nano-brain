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
On 2477 cwd changes across local transcripts, 2414 (97.5%) first appear on a user record: the tool_result right after the assistant tool_use that ran the command, or the next user prompt. With K = 2 the tool_use that issued the move is therefore inside the dropped window on the earlier side. Residuals accepted: reads of absolute paths in another workspace with no cd are invisible to cwd attribution (as before); both owners' documents carry the same session id, which shows two workspaces shared a session but not where the other lives; a workspace registered at a high directory (for example the home directory) now owns unregistered projects below it that have no deeper root; documents already stored are never rewritten, so records a parent workspace received before a nested child workspace was registered stay in the parent; two same-named workspaces that both own one transcript share a summary disk-export folder name (a summarize layout limit, out of scope here).
A skip from the cache first confirms that every workspace the transcript was persisted to still has its document (a forced re-init deletes them without touching the transcript), so a reset is repaired on the next cycle and the disk summary backfill keeps running each cycle. The processed-file cache is keyed by a fingerprint of the registered workspace set (a new workspace clears it, so records dropped earlier are re-planned) and stamps the file before it is parsed (records appended during processing are picked up next cycle).

## Rejected
- Dropping segments that belong to another workspace (the sanctioned fallback): rejected because the leaf harvest already has the records and the registered list, and B's history would otherwise stay unreachable.
- Boundary by time or by turn id: Claude records carry neither a reliable turn id nor a reliable cwd-change event.
- Storing the cwd of each segment in metadata: it would leak the other workspace's location.
