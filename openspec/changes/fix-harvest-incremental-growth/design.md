## Context

`harvestClaudeTranscript` parses a transcript, splits it into one plan per owning workspace and commits every write in one transaction. `upToDate` compares plan signatures, which leave length out on purpose so that an append never re-runs the summarizer. Raw documents have no such cost, but follow the same rule.

Measured on 1,780 local transcripts (6.7 GB): no user or assistant record lacks a cwd, in main or subagent files. The cwd-less records are bookkeeping types that are never rendered. 1,044 of 1,066 subagents contain some, and each of those made the harvester parse the parent.

## Decisions

1. **Growth is decided by rendered length.** When the signature matches and the stored document is raw (tag `fallback`), it is rewritten only if the new rendering is longer than the stored one. Appended bookkeeping records render to nothing and cause no write. A shorter or equal copy never replaces a longer one, so the order is strict and cannot ping-pong. A signature change still replaces the document whatever its length, because ownership changed.
   - Rejected: adding length to the signature. Every document would be rewritten once, summaries would be re-run, and copies would alternate.
   - Rejected: byte offsets. They need stored state, and chunk boundaries near the tail move anyway.
2. **Summaries stay presence-based.** A raw document that exists because summarization failed keeps following its transcript as raw, with no new LLM call.
3. **Chunk reconciliation by content hash.** Inside the reconcile transaction: load (id, hash, index, lines), delete vanished ids, insert new hashes, and update the position only where it moved. A text that repeats in a document is one row (unique on document and hash) at its first position, so a later repeat does not move it. Only inserted ids are enqueued; a kept chunk that is still pending is found by the queue's own rescan.
4. **The replaced document blob is deleted.** `content_blobs` has no collector, and following growth would otherwise leave a full copy of the text behind per append. The old blob is removed in the same transaction when no document or chunk refers to it. Chunk blobs, and a document blob that has a vector, are left alone: deleting one cascades `content_blobs` to `embedding_vectors` to `embeddings`, and no index of `embeddings` leads with `vector_id`, so every deleted vector scans that table. Measured with 580,000 rows: 19 ms per vector with the table in memory, 462 ms when it had to be read, against 0.4 ms for a blob without a vector. Each append therefore leaves its replaced first and tail chunk texts behind. Collecting orphans is a separate change (#722).
5. **The parent is read only when it decides something**: a conversational record without a cwd, or a subagent with no cwd at all. Otherwise bookkeeping records stay in the segment around them, as they already do in main transcripts. The cache stamp then holds only the subagent file, so parent growth does not touch it.
6. **Unreadable parent.** A stored document whose recorded cwds (decision 9) all still belong to its workspace is kept as it is. Everything else is planned without the parent, as today: records that carry their own cwd are stored and the rest are dropped. That covers a subagent with nothing stored, a document without a record, and a document that holds records of a newly registered nested workspace. This is safe for isolation, makes them searchable now, and converges with one rewrite when the parent becomes readable. The outcome is cached under both stamps, so it is retried when either file changes. A file system error is not cached.
7. **Oversized line = malformed line.** The scanner discards it in 10 MB pieces and yields one placeholder. Its cwd is unknown, so it has to be a boundary (#788). The strict parent parse still fails on it.
   - Rejected: guessing from the line's prefix that it is harmless bookkeeping. A cwd later in the line would be missed.
   - Rejected: raising the cap. It only moves the failure and costs memory.
8. **Duplicate copies.** Discovery compares files with the same session id across all leaf directories and skips all but the largest, per main transcript and per subagent. Ties go to the first path. A copy that cannot be opened never wins over one that can.
9. **A shorter copy proves nothing.** The longest copy can disappear or be unlistable for a cycle, which leaves a prefix that knows nothing about later owners. Each document therefore records its source in its metadata: a hash of the file path, the file size, and the distinct cwds of its own records, plus the parent's cwds in the same workspace when a subagent needs its parent. Raw and summarized documents both carry it; it needs no migration and survives a restart. When the transcript at hand is another file and is smaller than the recorded one, the document is neither rewritten nor deleted. The other two reasons to get smaller are told apart like this:
   - *Rewrite in place*: the file is the recorded one, so it reconciles as before. The record follows a moved or replaced file with one metadata write, so this also holds after a move.
   - *Ownership change*: a recorded cwd no longer attributes to the document's workspace, typically because a nested workspace was registered. That document reconciles from whatever copy is left and may lose text that only the longer copy had, since isolation wins. Other owners' documents stay.
   - A document from an earlier version has no record until its transcript is next parsed, so losing the longer copy before that behaves as it did.
   - Rejected: comparing sizes only. A rewrite in place would never reconcile.
10. **Paced catch-up.** Measured offline against the same installation: the first cycle after an upgrade would insert about 157,000 chunks (209,000 stored before it), nearly all from truncated main sessions and from 121 subagents whose stored shape depended on their parent. A cycle therefore stops extending stored sessions once it has inserted 2,000 chunks, and the rest wait for later cycles, before being parsed. A session that is not stored yet is never deferred. At a 120 s interval that backlog clears in about 2.6 hours; later restarts have nothing to catch up on.
   - Rejected: a config option. Nothing else needs to tune it yet.

## Risks / Trade-offs

- The front matter holds `message_count`, so the first chunk changes on every append, along with the tail.
- An unchanged subagent that does need its parent can still lose its document when the parent starts to span workspaces. Isolation wins over stability there.
- During a catch-up, a change of ownership in a stored session can wait for a few cycles like any other update.
- After the longer copy is lost, new text in a shorter copy is not stored until that file outgrows the recorded size.
- With a summarizer configured, an unchanged cycle still loads the full text of every stored session, even when disk export is off. Only the presence check without a summarizer skips it.
- A parent that stays malformed for good freezes the stored documents of a subagent that needs it: later records of that subagent do not reach them. Workspaces without a document still get its own-cwd records. No such subagent was found in the transcripts measured above.
- An oversized line costs up to 2 conversational records on each side.
- A transcript rewritten in place to a shorter one with the same signature keeps the stored text, as before.

## Migration / Rollback

None. Reverting returns to first-copy-wins; the documents stay valid.
