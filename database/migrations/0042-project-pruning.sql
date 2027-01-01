CREATE TABLE pruned_projects (
    project_id TEXT NOT NULL PRIMARY KEY REFERENCES projects(id),
    pruned_at TEXT NOT NULL DEFAULT (datetime('now'))
);
