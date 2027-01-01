-- name: ListProjectPruneNamespaces :many
SELECT source_id FROM project_consolidations WHERE owner_id = ? ORDER BY source_id;

-- name: MarkProjectPruned :exec
INSERT INTO pruned_projects (project_id) VALUES (?);

-- name: ProjectPruned :one
SELECT EXISTS(SELECT 1 FROM pruned_projects WHERE project_id = ?);

-- name: GetProjectPruneNamespace :one
SELECT p.id, p.name, p.is_deleted, p.created_at
FROM projects p
WHERE p.id = sqlc.arg('namespace_id');

-- name: ListProjectPruneSessions :many
SELECT s.id, s.project, s.directory, s.started_at, s.ended_at, s.summary, s.is_deleted, s.provenance_id, s.last_compact_at, s.updated_at, s.mcp_pid, s.mcp_instance_id
FROM sessions s
WHERE s.project = sqlc.arg('namespace_id')
ORDER BY s.id;

-- name: ListProjectPruneObservations :many
SELECT o.id, o.sync_id, o.session_id, o.type, o.title, o.content, o.tool_name, o.scope, o.topic_key, o.normalized_hash, o.revision_count, o.duplicate_count, o.last_seen_at, o.created_at, o.updated_at, o.is_deleted, o.provenance_id
FROM observations o
WHERE o.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id'))
ORDER BY o.id;

-- name: ListProjectPrunePrompts :many
SELECT p.id, p.sync_id, p.session_id, p.content, p.created_at, p.is_deleted, p.provenance_id
FROM user_prompts p
WHERE p.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id'))
ORDER BY p.id;

-- name: ListProjectPruneExecutions :many
SELECT e.project, e.execution_key, e.session_id, e.created_at
FROM execution_sessions e
WHERE e.project = sqlc.arg('namespace_id')
ORDER BY e.project, e.execution_key;

-- name: ListProjectPruneRetiredExecutions :many
SELECT r.project, r.execution_key, r.retired_at
FROM retired_executions r
WHERE r.project = sqlc.arg('namespace_id')
ORDER BY r.project, r.execution_key;

-- name: ListProjectPruneObservationTags :many
SELECT t.observation_id, t.tag, t.is_deleted
FROM observation_tags t
WHERE t.observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id')))
ORDER BY t.observation_id, t.tag;

-- name: ListProjectPruneSessionTags :many
SELECT t.session_id, t.tag, t.is_deleted
FROM session_tags t
WHERE t.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id'))
ORDER BY t.session_id, t.tag;

-- name: ListProjectPruneReviews :many
SELECT r.observation_id, r.state, r.reason, r.superseded_by, r.reviewed_at, r.is_deleted, r.updated_at
FROM observation_reviews r
WHERE r.observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id')))
   OR (r.is_deleted = 0 AND r.superseded_by IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id'))))
ORDER BY r.observation_id;

-- name: ListProjectPruneExtensions :many
SELECT e.observation_id, e.namespace, e.version, e.field_name, e.field_value, e.is_indexed, e.is_unique
FROM observation_extension_fields e
WHERE e.observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id')))
ORDER BY e.observation_id, e.namespace, e.field_name;

-- name: RetireProjectExecutions :exec
INSERT INTO retired_executions (project, execution_key)
SELECT execution_sessions.project, execution_sessions.execution_key FROM execution_sessions WHERE execution_sessions.project = sqlc.arg('namespace_id');

-- name: DeleteProjectExecutionBindings :execrows
DELETE FROM execution_sessions WHERE project = sqlc.arg('namespace_id');

-- name: PruneProjectObservations :execrows
UPDATE observations SET is_deleted = 1, updated_at = datetime('now')
WHERE is_deleted = 0 AND session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id'));

-- name: PruneProjectPrompts :execrows
UPDATE user_prompts SET is_deleted = 1
WHERE is_deleted = 0 AND session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id'));

-- name: PruneProjectSessionTags :exec
UPDATE session_tags SET is_deleted = 1
WHERE is_deleted = 0 AND session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id'));

-- name: PruneProjectObservationTags :exec
UPDATE observation_tags SET is_deleted = 1
WHERE is_deleted = 0 AND observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id')));

-- name: PruneProjectReviews :exec
UPDATE observation_reviews SET is_deleted = 1, updated_at = datetime('now')
WHERE is_deleted = 0 AND observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id')));

-- name: PruneProjectExtensions :exec
DELETE FROM observation_extension_fields WHERE observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project = sqlc.arg('namespace_id')));

-- name: PruneProjectSessions :execrows
UPDATE sessions SET is_deleted = 1, ended_at = COALESCE(ended_at, datetime('now')), updated_at = datetime('now')
WHERE is_deleted = 0 AND project = sqlc.arg('namespace_id');
