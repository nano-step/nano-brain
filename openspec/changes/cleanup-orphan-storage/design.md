## Decisions

1. **A command, not a background job.** Deleting can't be undone, and an upgrade shouldn't start deleting gigabytes on its own. A schedule can be added once the command has proved itself.
2. **Lock first, delete in a second statement.** `embeddings.vector_id` cascades on delete. With one `DELETE`, a vector that the server links again at the same moment could take its new embedding with it, and the chunk would stay marked as embedded. The lock keeps new links out, and the second statement sees links committed before the lock. Rows that are already locked are skipped.
3. **`intern_content_blob` takes `FOR KEY SHARE`.** Without it, a blob can be deleted between the lookup and the insert that uses it, and the insert fails on its foreign key.
4. **Index on `embeddings.vector_id`.** The foreign key check needs it. Otherwise each deleted vector scans the whole table.
5. **Vectors before blobs.** Blobs that still have a vector are skipped, so deleting a blob never cascades.
6. **Batches of 1,000**, each in its own transaction. A stopped run keeps what it has done.

## Risks

- An unused vector is also a cache. If the same text comes back, it is embedded again.
- Postgres reuses the space after a vacuum but doesn't shrink the files. With 30,000 random vectors and half of them deleted, vacuum took 158 seconds and rebuilding the HNSW index took 19, so the command suggests a `REINDEX`. That wasn't measured on a larger table. A build that outgrows `maintenance_work_mem` gets much slower, and parallel workers can run out of shared memory in a container.
- The command needs migration `00036`, which the server applies on start. Without it, it only counts and refuses to delete.
