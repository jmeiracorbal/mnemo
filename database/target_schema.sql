CREATE TABLE schema_migrations (
    version TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    checksum TEXT NOT NULL,
    dirty INTEGER NOT NULL DEFAULT 0,
    applied_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE agents (
    id TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'agent',
    is_deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE source_kinds (
    id TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE tools (
    id TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE models (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE mcp_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    version TEXT NOT NULL DEFAULT '',
    transport TEXT NOT NULL DEFAULT '',
    is_deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE provenance_contexts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    agent_id TEXT NOT NULL DEFAULT 'unknown' REFERENCES agents(id),
    source_kind_id TEXT NOT NULL DEFAULT 'unknown' REFERENCES source_kinds(id),
    tool_id TEXT NOT NULL DEFAULT 'unknown' REFERENCES tools(id),
    model_id TEXT NOT NULL DEFAULT 'unknown' REFERENCES models(id),
    mcp_client_id TEXT NOT NULL DEFAULT 'none' REFERENCES mcp_clients(id),
    is_deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE(agent_id, source_kind_id, tool_id, model_id, mcp_client_id)
);

CREATE TABLE projects (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE project_consolidations (
    source_id TEXT NOT NULL PRIMARY KEY REFERENCES projects(id),
    owner_id TEXT NOT NULL REFERENCES projects(id) CHECK (source_id != owner_id)
);

CREATE INDEX idx_project_consolidations_owner ON project_consolidations(owner_id);

CREATE TABLE pruned_projects (
    project_id TEXT NOT NULL PRIMARY KEY REFERENCES projects(id),
    pruned_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    project TEXT NOT NULL REFERENCES projects(id),
    directory TEXT NOT NULL,
    started_at TEXT NOT NULL DEFAULT (datetime('now')),
    ended_at TEXT,
    summary TEXT,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    provenance_id INTEGER REFERENCES provenance_contexts(id),
    last_compact_at TEXT,
    updated_at TEXT,
    mcp_pid INTEGER,
    mcp_instance_id TEXT
);

CREATE TABLE execution_sessions (
    project TEXT NOT NULL REFERENCES projects(id),
    execution_key TEXT NOT NULL,
    session_id TEXT NOT NULL REFERENCES sessions(id),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (project, execution_key),
    UNIQUE (session_id)
);

CREATE TABLE retired_executions (
    project TEXT NOT NULL REFERENCES projects(id),
    execution_key TEXT NOT NULL,
    retired_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (project, execution_key)
);

CREATE TABLE processed_events (
    id TEXT PRIMARY KEY,
    event_type TEXT NOT NULL,
    project TEXT NOT NULL REFERENCES projects(id),
    execution_key TEXT NOT NULL,
    processed_at TEXT NOT NULL DEFAULT (datetime('now')),
    disposition TEXT NOT NULL DEFAULT 'applied' CHECK (disposition IN ('applied', 'discarded'))
);

CREATE TABLE processed_mcp_commands (
    id TEXT PRIMARY KEY,
    action TEXT NOT NULL,
    result_json TEXT NOT NULL,
    processed_at TEXT NOT NULL DEFAULT (datetime('now')),
    request_hash TEXT NOT NULL DEFAULT ''
);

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

CREATE TABLE observations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    sync_id TEXT,
    session_id TEXT NOT NULL,
    type TEXT NOT NULL,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    tool_name TEXT,
    scope TEXT NOT NULL DEFAULT 'project',
    topic_key TEXT,
    normalized_hash TEXT,
    revision_count INTEGER NOT NULL DEFAULT 1,
    duplicate_count INTEGER NOT NULL DEFAULT 1,
    last_seen_at TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now')),
    is_deleted INTEGER NOT NULL DEFAULT 0,
    provenance_id INTEGER REFERENCES provenance_contexts(id),
    FOREIGN KEY (session_id) REFERENCES sessions(id)
);

CREATE TABLE user_prompts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    sync_id TEXT,
    session_id TEXT NOT NULL,
    content TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    is_deleted INTEGER NOT NULL DEFAULT 0,
    provenance_id INTEGER REFERENCES provenance_contexts(id),
    FOREIGN KEY (session_id) REFERENCES sessions(id)
);

CREATE TABLE observation_tags (
    observation_id INTEGER NOT NULL REFERENCES observations(id) ON DELETE CASCADE,
    tag TEXT NOT NULL,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (observation_id, tag)
);

CREATE TABLE session_tags (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    tag TEXT NOT NULL,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (session_id, tag)
);

CREATE TABLE observation_reviews (
    observation_id INTEGER PRIMARY KEY REFERENCES observations(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    superseded_by INTEGER REFERENCES observations(id),
    reviewed_at TEXT,
    is_deleted INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE VIRTUAL TABLE observations_fts USING fts5(
    title,
    content,
    tool_name,
    type,
    content='observations',
    content_rowid='id'
);

CREATE VIRTUAL TABLE user_prompts_fts USING fts5(
    content,
    content='user_prompts',
    content_rowid='id'
);

CREATE INDEX idx_obs_session ON observations(session_id);
CREATE INDEX idx_obs_type ON observations(type);
CREATE INDEX idx_obs_created ON observations(created_at DESC);
CREATE INDEX idx_obs_scope ON observations(scope);
CREATE INDEX idx_obs_sync_id ON observations(sync_id);
CREATE UNIQUE INDEX ux_observations_sync_id ON observations(sync_id) WHERE sync_id IS NOT NULL AND sync_id <> '';
CREATE INDEX idx_obs_topic ON observations(topic_key, scope, updated_at DESC);
CREATE INDEX idx_obs_is_deleted ON observations(is_deleted);
CREATE INDEX idx_obs_dedupe ON observations(normalized_hash, scope, type, title, created_at DESC);
CREATE INDEX idx_obs_provenance ON observations(provenance_id);
CREATE INDEX idx_prompts_session ON user_prompts(session_id);
CREATE INDEX idx_prompts_created ON user_prompts(created_at DESC);
CREATE INDEX idx_prompts_sync_id ON user_prompts(sync_id);
CREATE UNIQUE INDEX ux_user_prompts_sync_id ON user_prompts(sync_id) WHERE sync_id IS NOT NULL AND sync_id <> '';
CREATE INDEX idx_prompts_provenance ON user_prompts(provenance_id);
CREATE INDEX idx_sessions_provenance ON sessions(provenance_id);
CREATE INDEX idx_execution_sessions_session ON execution_sessions(session_id);
CREATE INDEX idx_processed_events_project ON processed_events(project, processed_at DESC);
CREATE INDEX idx_processed_mcp_commands_processed_at ON processed_mcp_commands(processed_at DESC);
CREATE INDEX idx_sessions_open_mcp_instance ON sessions(project, mcp_instance_id) WHERE mcp_instance_id IS NOT NULL AND ended_at IS NULL AND is_deleted = 0;
CREATE INDEX idx_provenance_agent ON provenance_contexts(agent_id);
CREATE INDEX idx_provenance_source ON provenance_contexts(source_kind_id);
CREATE INDEX idx_provenance_tool ON provenance_contexts(tool_id);
CREATE INDEX idx_provenance_model ON provenance_contexts(model_id);
CREATE INDEX idx_provenance_mcp_client ON provenance_contexts(mcp_client_id);
CREATE INDEX idx_review_state ON observation_reviews(state);
CREATE INDEX idx_review_superseded_by ON observation_reviews(superseded_by);
CREATE INDEX idx_obs_tags_obs ON observation_tags(observation_id);
CREATE INDEX idx_obs_tags_tag ON observation_tags(tag);
CREATE INDEX idx_ses_tags_ses ON session_tags(session_id);

CREATE TRIGGER obs_fts_insert AFTER INSERT ON observations
WHEN new.is_deleted = 0 BEGIN
    INSERT INTO observations_fts(rowid, title, content, tool_name, type)
    VALUES (new.id, new.title, new.content, new.tool_name, new.type);
END;

CREATE TRIGGER obs_fts_delete AFTER DELETE ON observations
WHEN old.is_deleted = 0 BEGIN
    INSERT INTO observations_fts(observations_fts, rowid, title, content, tool_name, type)
    VALUES ('delete', old.id, old.title, old.content, old.tool_name, old.type);
END;

CREATE TRIGGER obs_fts_update AFTER UPDATE ON observations BEGIN
    INSERT INTO observations_fts(observations_fts, rowid, title, content, tool_name, type)
    SELECT 'delete', old.id, old.title, old.content, old.tool_name, old.type
    WHERE old.is_deleted = 0;
    INSERT INTO observations_fts(rowid, title, content, tool_name, type)
    SELECT new.id, new.title, new.content, new.tool_name, new.type
    WHERE new.is_deleted = 0;
END;

CREATE TRIGGER user_prompt_fts_insert AFTER INSERT ON user_prompts
WHEN new.is_deleted = 0 BEGIN
    INSERT INTO user_prompts_fts(rowid, content)
    VALUES (new.id, new.content);
END;

CREATE TRIGGER user_prompt_fts_delete AFTER DELETE ON user_prompts
WHEN old.is_deleted = 0 BEGIN
    INSERT INTO user_prompts_fts(user_prompts_fts, rowid, content)
    VALUES ('delete', old.id, old.content);
END;

CREATE TRIGGER user_prompt_fts_update AFTER UPDATE ON user_prompts BEGIN
    INSERT INTO user_prompts_fts(user_prompts_fts, rowid, content)
    SELECT 'delete', old.id, old.content
    WHERE old.is_deleted = 0;
    INSERT INTO user_prompts_fts(rowid, content)
    SELECT new.id, new.content
    WHERE new.is_deleted = 0;
END;

CREATE TABLE extension_schemas (
    namespace TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    definition TEXT NOT NULL,
    PRIMARY KEY (namespace, version)
);

CREATE TABLE observation_extension_fields (
    observation_id INTEGER NOT NULL REFERENCES observations(id) ON DELETE CASCADE,
    namespace TEXT NOT NULL,
    version INTEGER NOT NULL,
    field_name TEXT NOT NULL,
    field_value TEXT NOT NULL,
    is_indexed INTEGER NOT NULL CHECK (is_indexed IN (0, 1)),
    is_unique INTEGER NOT NULL CHECK (is_unique IN (0, 1) AND is_unique <= is_indexed),
    PRIMARY KEY (observation_id, namespace, field_name),
    FOREIGN KEY (namespace, version) REFERENCES extension_schemas(namespace, version)
);

CREATE INDEX idx_observation_extension_lookup
ON observation_extension_fields(namespace, version, field_name, field_value, observation_id)
WHERE is_indexed = 1;

CREATE UNIQUE INDEX idx_observation_extension_unique
ON observation_extension_fields(namespace, field_name, field_value)
WHERE is_unique = 1;
