Tracking: #722

## Why

Text and vectors are stored once and shared, and nothing deletes them when the last document or chunk that uses them is gone. On one real database 578,089 of 1.2M vectors and 591,472 text blobs (about 5 GB) are unused. The vectors also take up places in the shared search index.

## What Changes

- New command `nano-brain cleanup-orphan-storage [--dry-run]`.
- Migration `00036` adds an index on `embeddings.vector_id` and makes `intern_content_blob` lock the blob it returns.

## Capabilities

### New Capabilities

- `orphan-storage-cleanup`: deleting unused text and vectors.

## Impact

`internal/storage`, the CLI and one migration. The cleanup only runs when someone runs the command.

Not included, so #722 stays open: running it on a schedule, unused `graph_nodes` and `entity_dictionary` rows, and the `RemoveWorkspace` leftovers.
