CREATE TABLE durable_delivery_failures (
    kind TEXT NOT NULL CHECK (kind IN ('event', 'command')),
    delivery_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    operation TEXT NOT NULL,
    project_id TEXT NOT NULL,
    execution_key TEXT NOT NULL,
    classification TEXT NOT NULL CHECK (classification IN ('permanent', 'dependency', 'transient')),
    reason TEXT NOT NULL,
    error_code TEXT NOT NULL DEFAULT '',
    attempts INTEGER NOT NULL DEFAULT 1,
    first_seen_at TEXT NOT NULL DEFAULT (datetime('now')),
    last_seen_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (kind, delivery_id, fingerprint)
);
