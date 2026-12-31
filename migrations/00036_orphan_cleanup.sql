-- +goose Up
-- +goose NO TRANSACTION
-- Without this index, deleting one vector scans all of embeddings for its foreign key.
-- The drop clears an invalid index left behind by an interrupted run.
DROP INDEX CONCURRENTLY IF EXISTS idx_embeddings_vector_id;
CREATE INDEX CONCURRENTLY idx_embeddings_vector_id ON embeddings (vector_id);

-- FOR KEY SHARE keeps cleanup-orphan-storage from deleting a blob between this lookup
-- and the insert that references it. If the blob is already being deleted, the lookup
-- waits, finds nothing and inserts a new one (issue #722).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION intern_content_blob(p_content TEXT) RETURNS BIGINT AS $$
DECLARE
    v_sha BYTEA := sha256(convert_to(coalesce(p_content, ''), 'UTF8'));
    v_id BIGINT;
BEGIN
    LOOP
        SELECT id INTO v_id FROM content_blobs WHERE sha256_bytes = v_sha FOR KEY SHARE;
        IF v_id IS NOT NULL THEN
            RETURN v_id;
        END IF;
        INSERT INTO content_blobs (sha256_bytes, content)
        VALUES (v_sha, coalesce(p_content, ''))
        ON CONFLICT (sha256_bytes) DO NOTHING
        RETURNING id INTO v_id;
        IF v_id IS NOT NULL THEN
            RETURN v_id;
        END IF;
    END LOOP;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose Down
-- +goose NO TRANSACTION
-- Restores the 00030 body.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION intern_content_blob(p_content TEXT) RETURNS BIGINT AS $$
DECLARE
    v_sha BYTEA := sha256(convert_to(coalesce(p_content, ''), 'UTF8'));
    v_id BIGINT;
BEGIN
    SELECT id INTO v_id FROM content_blobs WHERE sha256_bytes = v_sha;
    IF v_id IS NOT NULL THEN
        RETURN v_id;
    END IF;
    INSERT INTO content_blobs (sha256_bytes, content)
    VALUES (v_sha, coalesce(p_content, ''))
    ON CONFLICT (sha256_bytes) DO NOTHING
    RETURNING id INTO v_id;
    IF v_id IS NULL THEN
        SELECT id INTO v_id FROM content_blobs WHERE sha256_bytes = v_sha;
    END IF;
    RETURN v_id;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

DROP INDEX CONCURRENTLY IF EXISTS idx_embeddings_vector_id;
