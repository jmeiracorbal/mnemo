CREATE TABLE project_consolidations (
    source_id TEXT NOT NULL PRIMARY KEY REFERENCES projects(id),
    owner_id TEXT NOT NULL REFERENCES projects(id) CHECK (source_id != owner_id)
);

CREATE INDEX idx_project_consolidations_owner ON project_consolidations(owner_id);
