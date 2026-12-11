-- +goose Up
CREATE TABLE pending_export_removals (
    path TEXT NOT NULL,
    workspace_hash TEXT NOT NULL REFERENCES workspaces(hash) ON DELETE CASCADE,
    session_id TEXT NOT NULL,
    filename_marker TEXT NOT NULL DEFAULT '',
    content_sha256 TEXT[] NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    stuck BOOLEAN NOT NULL DEFAULT false,
    last_error TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (path, filename_marker)
);
CREATE INDEX pending_export_removals_due ON pending_export_removals (next_attempt_at) WHERE NOT stuck;

-- +goose Down
DROP TABLE pending_export_removals;
