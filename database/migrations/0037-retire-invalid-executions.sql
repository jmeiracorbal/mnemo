CREATE TABLE retired_executions (
    project TEXT NOT NULL REFERENCES projects(id),
    execution_key TEXT NOT NULL,
    retired_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (project, execution_key)
);

ALTER TABLE processed_events ADD COLUMN disposition TEXT NOT NULL DEFAULT 'applied' CHECK (disposition IN ('applied', 'discarded'));
