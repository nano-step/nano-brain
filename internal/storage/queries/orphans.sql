-- name: CountOrphanVectors :one
SELECT count(*) FROM embedding_vectors v
WHERE NOT EXISTS (SELECT 1 FROM embeddings e WHERE e.vector_id = v.id);

-- name: CountOrphanBlobs :one
SELECT count(*) AS blobs, coalesce(sum(pg_column_size(b.content)), 0)::bigint AS bytes
FROM content_blobs b
WHERE NOT EXISTS (SELECT 1 FROM documents d WHERE d.blob_id = b.id)
  AND NOT EXISTS (SELECT 1 FROM chunks c WHERE c.blob_id = b.id)
  AND NOT EXISTS (SELECT 1 FROM embedding_vectors v JOIN embeddings e ON e.vector_id = v.id WHERE v.blob_id = b.id);

-- name: LockOrphanVectors :many
SELECT v.id FROM embedding_vectors v
WHERE v.id > sqlc.arg(after_id)
  AND NOT EXISTS (SELECT 1 FROM embeddings e WHERE e.vector_id = v.id)
ORDER BY v.id
LIMIT sqlc.arg(batch_size)
FOR UPDATE OF v SKIP LOCKED;

-- name: DeleteOrphanVectors :execrows
DELETE FROM embedding_vectors v
WHERE v.id = ANY(sqlc.arg(ids)::bigint[])
  AND NOT EXISTS (SELECT 1 FROM embeddings e WHERE e.vector_id = v.id);

-- A blob that still has a vector stays: deleting it would cascade to that vector.
-- name: LockOrphanBlobs :many
SELECT b.id FROM content_blobs b
WHERE b.id > sqlc.arg(after_id)
  AND NOT EXISTS (SELECT 1 FROM documents d WHERE d.blob_id = b.id)
  AND NOT EXISTS (SELECT 1 FROM chunks c WHERE c.blob_id = b.id)
  AND NOT EXISTS (SELECT 1 FROM embedding_vectors v WHERE v.blob_id = b.id)
ORDER BY b.id
LIMIT sqlc.arg(batch_size)
FOR UPDATE OF b SKIP LOCKED;

-- name: DeleteOrphanBlobs :execrows
DELETE FROM content_blobs b
WHERE b.id = ANY(sqlc.arg(ids)::bigint[])
  AND NOT EXISTS (SELECT 1 FROM documents d WHERE d.blob_id = b.id)
  AND NOT EXISTS (SELECT 1 FROM chunks c WHERE c.blob_id = b.id)
  AND NOT EXISTS (SELECT 1 FROM embedding_vectors v WHERE v.blob_id = b.id);
