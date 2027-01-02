-- +goose Up
-- The PageRank and entity boosts were removed (issue #826). These tables only
-- held data derived from chunks and graph edges.
DROP TABLE IF EXISTS chunk_entities;
DROP TABLE IF EXISTS entity_dictionary;
DROP TABLE IF EXISTS pagerank_scores;
DROP FUNCTION IF EXISTS intern_entity(TEXT, TEXT);

-- +goose Down
-- Restores the empty objects as they were after 00036.
CREATE TABLE pagerank_scores (
    workspace_hash TEXT NOT NULL,
    node_name      TEXT NOT NULL,
    score          DOUBLE PRECISION NOT NULL DEFAULT 0.0,
    computed_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_hash, node_name)
);
CREATE INDEX idx_pagerank_scores_workspace ON pagerank_scores(workspace_hash);

CREATE TABLE entity_dictionary (
    id SERIAL PRIMARY KEY,
    entity_name TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    CONSTRAINT uq_entity_dictionary_name_type UNIQUE (entity_name, entity_type)
);

CREATE TABLE chunk_entities (
    chunk_id UUID NOT NULL CONSTRAINT chunk_entities_chunk_id_fkey REFERENCES chunks(id) ON DELETE CASCADE,
    workspace_id INT NOT NULL CONSTRAINT chunk_entities_workspace_id_fkey REFERENCES workspace_ids(short_id) ON DELETE CASCADE,
    entity_id INT NOT NULL CONSTRAINT chunk_entities_entity_id_fkey REFERENCES entity_dictionary(id) ON DELETE CASCADE,
    PRIMARY KEY (chunk_id, entity_id)
);
CREATE INDEX idx_chunk_entities_ws_entity ON chunk_entities (workspace_id, entity_id);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION intern_entity(p_name TEXT, p_type TEXT) RETURNS INT AS $$
DECLARE
    v_id INT;
BEGIN
    SELECT id INTO v_id FROM entity_dictionary WHERE entity_name = p_name AND entity_type = p_type;
    IF v_id IS NOT NULL THEN
        RETURN v_id;
    END IF;
    INSERT INTO entity_dictionary (entity_name, entity_type)
    VALUES (p_name, p_type)
    ON CONFLICT (entity_name, entity_type) DO NOTHING
    RETURNING id INTO v_id;
    IF v_id IS NULL THEN
        SELECT id INTO v_id FROM entity_dictionary WHERE entity_name = p_name AND entity_type = p_type;
    END IF;
    RETURN v_id;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
