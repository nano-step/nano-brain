-- +goose Up
-- Disk exports of summaries that were replaced or deleted by the Claude
-- harvester. A row stays until the export is gone, so a removal that fails or
-- is skipped (disk export disabled) is retried on later cycles instead of being
-- forgotten once the document row is deleted (#764).
CREATE TABLE pending_export_removals (
    id             BIGSERIAL PRIMARY KEY,
    workspace_hash TEXT NOT NULL,
    workspace_name TEXT NOT NULL DEFAULT '',
    source         TEXT NOT NULL,
    title          TEXT NOT NULL,
    content_sha256 TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (workspace_hash, source, title, content_sha256)
);

-- +goose Down
DROP TABLE IF EXISTS pending_export_removals;
