-- +goose Up

-- +goose StatementBegin
DO $$
BEGIN
    IF to_regtype('halfvec') IS NULL THEN
        RAISE EXCEPTION 'nano-brain migration 00030 requires pgvector >= 0.7.0 (halfvec type missing). Upgrade pgvector (e.g. pgvector/pgvector:pg17) and run: ALTER EXTENSION vector UPDATE;';
    END IF;
END $$;
-- +goose StatementEnd

-- Goose holds these locks through cutover. Freeze all sources before copying
-- workspace IDs, but allow ordinary SELECTs until the legacy tables are dropped.
LOCK TABLE workspaces, documents, chunks, embeddings, chunk_entities, graph_edges
    IN SHARE ROW EXCLUSIVE MODE;

CREATE TABLE IF NOT EXISTS workspace_ids (
    short_id SERIAL PRIMARY KEY,
    workspace_hash TEXT NOT NULL UNIQUE REFERENCES workspaces(hash) ON DELETE CASCADE
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION sync_workspace_id() RETURNS trigger AS $$
BEGIN
    INSERT INTO workspace_ids (workspace_hash)
    VALUES (NEW.hash)
    ON CONFLICT (workspace_hash) DO NOTHING;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_workspaces_sync_id
    AFTER INSERT ON workspaces
    FOR EACH ROW
    EXECUTE FUNCTION sync_workspace_id();

INSERT INTO workspace_ids (workspace_hash)
SELECT hash FROM workspaces
ON CONFLICT (workspace_hash) DO NOTHING;

ANALYZE workspace_ids;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION resolve_workspace_short_id(p_hash TEXT) RETURNS INT AS $$
    SELECT short_id FROM workspace_ids WHERE workspace_hash = p_hash;
$$ LANGUAGE sql STABLE;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION ensure_workspace_short_id(p_hash TEXT) RETURNS INT AS $$
DECLARE
    v_id INT;
BEGIN
    SELECT short_id INTO v_id FROM workspace_ids WHERE workspace_hash = p_hash;
    IF v_id IS NOT NULL THEN
        RETURN v_id;
    END IF;
    INSERT INTO workspaces (hash, name, path)
    VALUES (p_hash, p_hash, '')
    ON CONFLICT (hash) DO NOTHING;
    INSERT INTO workspace_ids (workspace_hash)
    VALUES (p_hash)
    ON CONFLICT (workspace_hash) DO NOTHING
    RETURNING short_id INTO v_id;
    IF v_id IS NULL THEN
        SELECT short_id INTO v_id FROM workspace_ids WHERE workspace_hash = p_hash;
    END IF;
    RETURN v_id;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TABLE IF NOT EXISTS content_blobs (
    id BIGSERIAL PRIMARY KEY,
    sha256_bytes BYTEA NOT NULL UNIQUE,
    content TEXT NOT NULL
);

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

CREATE TABLE IF NOT EXISTS embedding_vectors (
    id BIGSERIAL PRIMARY KEY,
    blob_id BIGINT NOT NULL REFERENCES content_blobs(id) ON DELETE CASCADE,
    provider TEXT NOT NULL DEFAULT 'ollama',
    model TEXT NOT NULL DEFAULT '',
    embedding halfvec(768) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT uq_embedding_vectors_blob_provider_model UNIQUE (blob_id, provider, model)
);

CREATE TABLE IF NOT EXISTS graph_nodes (
    id BIGSERIAL PRIMARY KEY,
    node_key TEXT NOT NULL UNIQUE,
    bare_symbol TEXT GENERATED ALWAYS AS (split_part(node_key, '::', 2)) STORED,
    is_js_ts_qualified BOOLEAN GENERATED ALWAYS AS (
        node_key ~ '^(?:(?:[^/]+/)*[^/]+\.(?:js|jsx|mjs|cjs|ts|tsx|mts|cts))::'
    ) STORED
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION intern_graph_node(p_key TEXT) RETURNS BIGINT AS $$
DECLARE
    v_id BIGINT;
BEGIN
    SELECT id INTO v_id FROM graph_nodes WHERE node_key = p_key;
    IF v_id IS NOT NULL THEN
        RETURN v_id;
    END IF;
    INSERT INTO graph_nodes (node_key)
    VALUES (p_key)
    ON CONFLICT (node_key) DO NOTHING
    RETURNING id INTO v_id;
    IF v_id IS NULL THEN
        SELECT id INTO v_id FROM graph_nodes WHERE node_key = p_key;
    END IF;
    RETURN v_id;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TABLE IF NOT EXISTS entity_dictionary (
    id SERIAL PRIMARY KEY,
    entity_name TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    CONSTRAINT uq_entity_dictionary_name_type UNIQUE (entity_name, entity_type)
);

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

-- +goose StatementBegin
DO $$
BEGIN
    RAISE NOTICE '00030: interning content';
    INSERT INTO content_blobs (sha256_bytes, content)
    SELECT DISTINCT ON (sha) sha, content
    FROM (
        SELECT sha256(convert_to(coalesce(content, ''), 'UTF8')) AS sha, coalesce(content, '') AS content FROM documents
        UNION ALL
        SELECT sha256(convert_to(coalesce(content, ''), 'UTF8')) AS sha, coalesce(content, '') AS content FROM chunks
    ) src
    ON CONFLICT (sha256_bytes) DO NOTHING;
    ANALYZE content_blobs;

    RAISE NOTICE '00030: interning vectors and dictionaries';
    INSERT INTO embedding_vectors (blob_id, provider, model, embedding, created_at)
    SELECT DISTINCT ON (cb.id, e.provider, e.model)
        cb.id, e.provider, e.model, e.embedding::halfvec(768), e.created_at
    FROM embeddings e
    JOIN chunks c ON c.id = e.chunk_id
    JOIN content_blobs cb ON cb.sha256_bytes = sha256(convert_to(coalesce(c.content, ''), 'UTF8'))
    WHERE e.embedding IS NOT NULL
    ORDER BY cb.id, e.provider, e.model, e.updated_at DESC
    ON CONFLICT (blob_id, provider, model) DO NOTHING;
    ANALYZE embedding_vectors;

    INSERT INTO graph_nodes (node_key)
    SELECT DISTINCT node_key FROM (
        SELECT source_node AS node_key FROM graph_edges
        UNION
        SELECT target_node AS node_key FROM graph_edges
        UNION
        SELECT source_file AS node_key FROM graph_edges
    ) gn
    ON CONFLICT (node_key) DO NOTHING;
    ANALYZE graph_nodes;

    INSERT INTO entity_dictionary (entity_name, entity_type)
    SELECT DISTINCT entity_name, entity_type FROM chunk_entities
    ON CONFLICT (entity_name, entity_type) DO NOTHING;
    ANALYZE entity_dictionary;

    -- Stage only the surviving keys, not a second copy of each document.
    CREATE TEMP TABLE _mig30_documents ON COMMIT DROP AS
    SELECT d.id, cb.id AS blob_id
    FROM documents d
    JOIN content_blobs cb ON cb.sha256_bytes = sha256(convert_to(coalesce(d.content, ''), 'UTF8'))
    JOIN workspaces w ON w.hash = d.workspace_hash;
    ALTER TABLE _mig30_documents ADD PRIMARY KEY (id);
    ANALYZE _mig30_documents;
END $$;
-- +goose StatementEnd

CREATE TABLE _new_documents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_hash TEXT NOT NULL CONSTRAINT documents_workspace_hash_fkey REFERENCES workspaces(hash) ON DELETE CASCADE,
    content_hash TEXT NOT NULL,
    blob_id BIGINT NOT NULL CONSTRAINT documents_blob_id_fkey REFERENCES content_blobs(id),
    title TEXT NOT NULL DEFAULT '',
    source_path TEXT NOT NULL DEFAULT '',
    collection TEXT NOT NULL DEFAULT 'default',
    tags TEXT[] DEFAULT '{}',
    metadata JSONB DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    supersedes_id UUID CONSTRAINT documents_supersedes_id_fkey REFERENCES _new_documents(id) ON DELETE SET NULL,
    mod_time TIMESTAMPTZ,
    file_size BIGINT
);

CREATE TABLE _new_chunks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id UUID NOT NULL CONSTRAINT chunks_document_id_fkey REFERENCES _new_documents(id) ON DELETE CASCADE,
    workspace_hash TEXT NOT NULL CONSTRAINT chunks_workspace_hash_fkey REFERENCES workspaces(hash) ON DELETE CASCADE,
    content_hash TEXT NOT NULL,
    blob_id BIGINT NOT NULL CONSTRAINT chunks_blob_id_fkey REFERENCES content_blobs(id),
    chunk_index INT NOT NULL DEFAULT 0,
    start_line INT,
    end_line INT,
    metadata JSONB DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    embed_status TEXT NOT NULL DEFAULT 'pending'
        CONSTRAINT chunks_embed_status_check CHECK (embed_status IN ('pending', 'embedded', 'embed_failed')),
    search_vector TSVECTOR,
    symbol_name TEXT,
    symbol_kind TEXT,
    language TEXT,
    line_start INT,
    line_end INT,
    chunk_type TEXT NOT NULL DEFAULT 'raw',
    embedding_strategy TEXT NOT NULL DEFAULT 'raw_code',
    summary TEXT,
    summary_hash TEXT,
    graph_context_hash TEXT,
    CONSTRAINT uq_chunks_document_content_hash UNIQUE (document_id, content_hash)
);

CREATE TABLE _new_embeddings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    chunk_id UUID NOT NULL CONSTRAINT embeddings_chunk_id_key UNIQUE
        CONSTRAINT embeddings_chunk_id_fkey REFERENCES _new_chunks(id) ON DELETE CASCADE,
    workspace_id INT NOT NULL CONSTRAINT embeddings_workspace_id_fkey REFERENCES workspace_ids(short_id) ON DELETE CASCADE,
    vector_id BIGINT NOT NULL CONSTRAINT embeddings_vector_id_fkey REFERENCES embedding_vectors(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE _new_chunk_entities (
    chunk_id UUID NOT NULL CONSTRAINT chunk_entities_chunk_id_fkey REFERENCES _new_chunks(id) ON DELETE CASCADE,
    workspace_id INT NOT NULL CONSTRAINT chunk_entities_workspace_id_fkey REFERENCES workspace_ids(short_id) ON DELETE CASCADE,
    entity_id INT NOT NULL CONSTRAINT chunk_entities_entity_id_fkey REFERENCES entity_dictionary(id) ON DELETE CASCADE,
    PRIMARY KEY (chunk_id, entity_id)
);

CREATE TABLE _new_graph_edges (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id INT NOT NULL CONSTRAINT graph_edges_workspace_id_fkey REFERENCES workspace_ids(short_id) ON DELETE CASCADE,
    source_node_id BIGINT NOT NULL CONSTRAINT graph_edges_source_node_id_fkey REFERENCES graph_nodes(id),
    target_node_id BIGINT NOT NULL CONSTRAINT graph_edges_target_node_id_fkey REFERENCES graph_nodes(id),
    edge_type TEXT NOT NULL
        CONSTRAINT graph_edges_edge_type_check CHECK (edge_type IN ('contains', 'imports', 'calls', 'references', 'http', 'middleware', 'integration', 'reconcile')),
    source_file_id BIGINT NOT NULL CONSTRAINT graph_edges_source_file_id_fkey REFERENCES graph_nodes(id),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT _new_uq_graph_edge UNIQUE (workspace_id, source_node_id, target_node_id, edge_type)
);

-- +goose StatementBegin
DO $$
BEGIN
    RAISE NOTICE '00030: copying documents';
    INSERT INTO _new_documents (
        id, workspace_hash, content_hash, blob_id, title, source_path, collection,
        tags, metadata, created_at, updated_at, supersedes_id, mod_time, file_size
    )
    SELECT d.id, d.workspace_hash, d.content_hash, m.blob_id, d.title, d.source_path, d.collection,
           d.tags, d.metadata, d.created_at, d.updated_at, predecessor.id, d.mod_time, d.file_size
    FROM documents d
    JOIN _mig30_documents m ON m.id = d.id
    LEFT JOIN _mig30_documents predecessor ON predecessor.id = d.supersedes_id;
    ANALYZE _new_documents;

    RAISE NOTICE '00030: copying chunks';
    INSERT INTO _new_chunks (
        id, document_id, workspace_hash, content_hash, blob_id, chunk_index, start_line, end_line,
        metadata, created_at, embed_status, search_vector, symbol_name, symbol_kind,
        language, line_start, line_end, chunk_type, embedding_strategy, summary,
        summary_hash, graph_context_hash
    )
    SELECT DISTINCT ON (c.document_id, c.content_hash)
           c.id, c.document_id, c.workspace_hash, c.content_hash, cb.id, c.chunk_index,
           c.start_line, c.end_line, c.metadata, c.created_at, c.embed_status, c.search_vector,
           c.symbol_name, c.symbol_kind, c.language, c.line_start, c.line_end,
           c.chunk_type, c.embedding_strategy, c.summary, c.summary_hash, c.graph_context_hash
    FROM chunks c
    JOIN content_blobs cb ON cb.sha256_bytes = sha256(convert_to(coalesce(c.content, ''), 'UTF8'))
    JOIN _mig30_documents md ON md.id = c.document_id
    ORDER BY c.document_id, c.content_hash, c.created_at DESC;
    ANALYZE _new_chunks;

    RAISE NOTICE '00030: copying embeddings, entities and edges';
    INSERT INTO _new_embeddings (id, chunk_id, workspace_id, vector_id, created_at, updated_at)
    SELECT e.id, e.chunk_id, wi.short_id, ev.id, e.created_at, e.updated_at
    FROM embeddings e
    JOIN _new_chunks mc ON mc.id = e.chunk_id
    JOIN workspace_ids wi ON wi.workspace_hash = mc.workspace_hash
    JOIN embedding_vectors ev ON ev.blob_id = mc.blob_id AND ev.provider = e.provider AND ev.model = e.model;

    INSERT INTO _new_chunk_entities (chunk_id, workspace_id, entity_id)
    SELECT DISTINCT ce.chunk_id, wi.short_id, ed.id
    FROM chunk_entities ce
    JOIN _new_chunks mc ON mc.id = ce.chunk_id
    JOIN workspace_ids wi ON wi.workspace_hash = mc.workspace_hash
    JOIN entity_dictionary ed ON ed.entity_name = ce.entity_name AND ed.entity_type = ce.entity_type;

    INSERT INTO _new_graph_edges (
        id, workspace_id, source_node_id, target_node_id, edge_type, source_file_id, metadata, created_at
    )
    SELECT DISTINCT ON (wi.short_id, sn.id, tn.id, ge.edge_type)
           ge.id, wi.short_id, sn.id, tn.id, ge.edge_type, sf.id, ge.metadata, ge.created_at
    FROM graph_edges ge
    JOIN workspace_ids wi ON wi.workspace_hash = ge.workspace_hash
    JOIN graph_nodes sn ON sn.node_key = ge.source_node
    JOIN graph_nodes tn ON tn.node_key = ge.target_node
    JOIN graph_nodes sf ON sf.node_key = ge.source_file
    ORDER BY wi.short_id, sn.id, tn.id, ge.edge_type, ge.created_at DESC;
    RAISE NOTICE '00030: building secondary indexes';
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX _new_uq_documents_source_path_workspace
    ON _new_documents (source_path, workspace_hash) WHERE source_path <> '';
CREATE INDEX _new_idx_documents_workspace_hash ON _new_documents (workspace_hash);
CREATE INDEX idx_documents_blob_id ON _new_documents (blob_id);
CREATE INDEX _new_idx_documents_created_at ON _new_documents (created_at);
CREATE INDEX _new_idx_documents_updated_at ON _new_documents (updated_at);
CREATE INDEX _new_idx_documents_supersedes_id ON _new_documents (supersedes_id);
CREATE INDEX _new_idx_documents_tags ON _new_documents USING gin (tags);

CREATE INDEX _new_idx_chunks_document_id ON _new_chunks (document_id);
CREATE INDEX _new_idx_chunks_workspace_hash ON _new_chunks (workspace_hash);
CREATE INDEX idx_chunks_blob_id ON _new_chunks (blob_id);
CREATE INDEX _new_idx_chunks_embed_status ON _new_chunks (embed_status, created_at)
    WHERE embed_status IN ('pending', 'embed_failed');
CREATE INDEX _new_idx_chunks_search_vector ON _new_chunks USING gin (search_vector);
CREATE INDEX _new_idx_chunks_symbol_name ON _new_chunks (symbol_name) WHERE symbol_name IS NOT NULL;

-- +goose StatementBegin
DO $$
BEGIN
    RAISE NOTICE '00030: building HNSW index';
END $$;
-- +goose StatementEnd
CREATE INDEX idx_embedding_vectors_hnsw ON embedding_vectors
    USING hnsw (embedding halfvec_cosine_ops) WITH (m = 16, ef_construction = 64);
CREATE INDEX idx_embeddings_ws_vector ON _new_embeddings (workspace_id, vector_id);

CREATE INDEX idx_chunk_entities_ws_entity ON _new_chunk_entities (workspace_id, entity_id);

CREATE INDEX idx_graph_nodes_bare_symbol ON graph_nodes (bare_symbol) WHERE bare_symbol <> '';
CREATE INDEX _new_idx_graph_edges_target ON _new_graph_edges (workspace_id, target_node_id, edge_type);
CREATE INDEX _new_idx_graph_edges_source ON _new_graph_edges (workspace_id, source_node_id, edge_type);
CREATE INDEX _new_idx_graph_edges_file ON _new_graph_edges (workspace_id, source_file_id);

-- +goose StatementBegin
DO $$
DECLARE
    caller_timeout text := current_setting('lock_timeout');
    -- With lock_timeout disabled, cap cutover retries at five minutes:
    -- the direct blocker check below cannot detect indirect wait cycles.
    deadline timestamptz := clock_timestamp() + COALESCE(
        NULLIF(caller_timeout::interval, interval '0'), interval '5 minutes');
    -- Retry before PostgreSQL picks a deadlock victim for opposite-order reads.
    slice_ms integer := GREATEST(1, LEAST(200,
        EXTRACT(EPOCH FROM current_setting('deadlock_timeout')::interval) * 1000 / 5));
    target regclass;
    remaining_ms bigint;
BEGIN
    RAISE NOTICE '00030: switching to normalized tables';
    LOOP
        BEGIN
            -- Queue ahead of incoming reads, including on the FK target.
            -- PostgreSQL applies lock_timeout separately to each acquisition.
            FOREACH target IN ARRAY ARRAY['workspaces', 'documents', 'chunks',
                    'embeddings', 'chunk_entities', 'graph_edges']::regclass[] LOOP
                remaining_ms := CEIL(EXTRACT(EPOCH FROM deadline - clock_timestamp()) * 1000);
                IF remaining_ms <= 0 THEN
                    RAISE lock_not_available USING MESSAGE = '00030: cutover lock timeout';
                END IF;
                PERFORM set_config('lock_timeout', LEAST(slice_ms, remaining_ms)::text, true);
                EXECUTE format('LOCK TABLE %s IN ACCESS EXCLUSIVE MODE', target);
            END LOOP;
            PERFORM set_config('lock_timeout', caller_timeout, true);
            EXIT;
        EXCEPTION WHEN lock_not_available THEN
            -- Partial upgrades are gone. A reader waiting on our outer writer
            -- barrier still cannot finish, so retrying that cycle cannot help.
            IF clock_timestamp() >= deadline OR EXISTS (
                SELECT FROM pg_locks
                WHERE relation = target AND granted AND pid <> pg_backend_pid()
                  AND pg_backend_pid() = ANY(pg_blocking_pids(pid))
            ) THEN
                RAISE;
            END IF;
        END;
        -- Give opposite-order readers a chance to finish before requeuing.
        PERFORM pg_sleep(LEAST(0.01, EXTRACT(EPOCH FROM deadline - clock_timestamp())));
    END LOOP;
END $$;
-- +goose StatementEnd

DROP TABLE chunk_entities, embeddings, chunks, documents, graph_edges;
ALTER TABLE _new_documents RENAME TO documents;
ALTER TABLE _new_chunks RENAME TO chunks;
ALTER TABLE _new_embeddings RENAME TO embeddings;
ALTER TABLE _new_chunk_entities RENAME TO chunk_entities;
ALTER TABLE _new_graph_edges RENAME TO graph_edges;

-- Renaming a constraint-backed index also renames its constraint.
ALTER INDEX _new_documents_pkey RENAME TO documents_pkey;
ALTER INDEX _new_chunks_pkey RENAME TO chunks_pkey;
ALTER INDEX _new_embeddings_pkey RENAME TO embeddings_pkey;
ALTER INDEX _new_chunk_entities_pkey RENAME TO chunk_entities_pkey;
ALTER INDEX _new_graph_edges_pkey RENAME TO graph_edges_pkey;
ALTER INDEX _new_uq_graph_edge RENAME TO uq_graph_edge;
ALTER INDEX _new_uq_documents_source_path_workspace RENAME TO uq_documents_source_path_workspace;
ALTER INDEX _new_idx_documents_workspace_hash RENAME TO idx_documents_workspace_hash;
ALTER INDEX _new_idx_documents_created_at RENAME TO idx_documents_created_at;
ALTER INDEX _new_idx_documents_updated_at RENAME TO idx_documents_updated_at;
ALTER INDEX _new_idx_documents_supersedes_id RENAME TO idx_documents_supersedes_id;
ALTER INDEX _new_idx_documents_tags RENAME TO idx_documents_tags;
ALTER INDEX _new_idx_chunks_document_id RENAME TO idx_chunks_document_id;
ALTER INDEX _new_idx_chunks_workspace_hash RENAME TO idx_chunks_workspace_hash;
ALTER INDEX _new_idx_chunks_embed_status RENAME TO idx_chunks_embed_status;
ALTER INDEX _new_idx_chunks_search_vector RENAME TO idx_chunks_search_vector;
ALTER INDEX _new_idx_chunks_symbol_name RENAME TO idx_chunks_symbol_name;
ALTER INDEX _new_idx_graph_edges_target RENAME TO idx_graph_edges_target;
ALTER INDEX _new_idx_graph_edges_source RENAME TO idx_graph_edges_source;
ALTER INDEX _new_idx_graph_edges_file RENAME TO idx_graph_edges_file;

CREATE VIEW document_views AS
SELECT d.id, d.workspace_hash, d.content_hash, d.title, cb.content, d.source_path,
       d.collection, d.tags, d.metadata, d.created_at, d.updated_at,
       d.supersedes_id, d.mod_time, d.file_size
FROM documents d
JOIN content_blobs cb ON cb.id = d.blob_id;

CREATE VIEW chunk_views AS
SELECT c.id, c.document_id, c.workspace_hash, c.content_hash, cb.content,
       c.chunk_index, c.start_line, c.end_line, c.metadata, c.created_at,
       c.embed_status, c.search_vector, c.symbol_name, c.symbol_kind, c.language,
       c.line_start, c.line_end, c.chunk_type, c.embedding_strategy,
       c.summary, c.summary_hash, c.graph_context_hash
FROM chunks c
JOIN content_blobs cb ON cb.id = c.blob_id;

CREATE VIEW graph_edge_views AS
SELECT ge.id, wi.workspace_hash, sn.node_key AS source_node, tn.node_key AS target_node,
       ge.edge_type, sf.node_key AS source_file, ge.metadata, ge.created_at
FROM graph_edges ge
JOIN workspace_ids wi ON wi.short_id = ge.workspace_id
JOIN graph_nodes sn ON sn.id = ge.source_node_id
JOIN graph_nodes tn ON tn.id = ge.target_node_id
JOIN graph_nodes sf ON sf.id = ge.source_file_id;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION ensure_default_blob_id() RETURNS trigger AS $$
BEGIN
    IF NEW.blob_id IS NULL OR NEW.blob_id = 0 THEN
        NEW.blob_id := intern_content_blob('');
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_documents_default_blob
    BEFORE INSERT ON documents
    FOR EACH ROW
    EXECUTE FUNCTION ensure_default_blob_id();

CREATE TRIGGER trg_chunks_default_blob
    BEFORE INSERT ON chunks
    FOR EACH ROW
    EXECUTE FUNCTION ensure_default_blob_id();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION chunks_search_vector_update() RETURNS trigger AS $$
DECLARE
    doc_title text;
    chunk_text text;
BEGIN
    IF pg_trigger_depth() > 1 AND NEW.search_vector IS NOT NULL THEN
        RETURN NEW;
    END IF;
    SELECT title INTO doc_title FROM documents WHERE id = NEW.document_id;
    SELECT content INTO chunk_text FROM content_blobs WHERE id = NEW.blob_id;
    NEW.search_vector :=
        setweight(to_tsvector(get_tsvector_config(), coalesce(doc_title, '')), 'A') ||
        setweight(to_tsvector(get_tsvector_config(), coalesce(chunk_text, '')), 'B');
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_chunks_search_vector
    BEFORE INSERT OR UPDATE OF blob_id ON chunks
    FOR EACH ROW
    EXECUTE FUNCTION chunks_search_vector_update();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION documents_title_propagate() RETURNS trigger AS $$
BEGIN
    IF NEW.title IS DISTINCT FROM OLD.title THEN
        UPDATE chunks c
        SET search_vector =
            setweight(to_tsvector(get_tsvector_config(), coalesce(NEW.title, '')), 'A') ||
            setweight(to_tsvector(get_tsvector_config(), coalesce(cb.content, '')), 'B')
        FROM content_blobs cb
        WHERE c.document_id = NEW.id AND cb.id = c.blob_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_documents_title_propagate
    AFTER UPDATE OF title ON documents
    FOR EACH ROW
    EXECUTE FUNCTION documents_title_propagate();

-- +goose Down

DROP VIEW IF EXISTS graph_edge_views;
DROP VIEW IF EXISTS chunk_views;
DROP VIEW IF EXISTS document_views;
DROP FUNCTION IF EXISTS intern_entity(TEXT, TEXT);
DROP FUNCTION IF EXISTS intern_graph_node(TEXT);
DROP FUNCTION IF EXISTS intern_content_blob(TEXT);
DROP FUNCTION IF EXISTS ensure_workspace_short_id(TEXT);
DROP FUNCTION IF EXISTS resolve_workspace_short_id(TEXT);
