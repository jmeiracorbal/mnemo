-- name: ListProjectPruneNamespaces :many
SELECT source_id FROM project_consolidations WHERE owner_id = ? ORDER BY source_id;

-- name: ListProjectPruneState :many
WITH owned_projects AS (
    SELECT projects.id AS namespace_id FROM projects WHERE projects.id = sqlc.arg('owner_id')
    UNION ALL SELECT project_consolidations.source_id AS namespace_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id')
), owned_sessions AS (
    SELECT sessions.id AS owned_session_id FROM sessions WHERE sessions.project IN (SELECT owned_projects.namespace_id FROM owned_projects)
), owned_observations AS (
    SELECT observations.id AS owned_observation_id FROM observations WHERE observations.session_id IN (SELECT owned_sessions.owned_session_id FROM owned_sessions)
)
SELECT CAST('namespace' AS TEXT) AS kind,
       CAST(json_array(p.id, p.name, p.is_deleted, p.created_at) AS TEXT) AS state
FROM projects p WHERE p.id IN (SELECT owned_projects.namespace_id FROM owned_projects)
UNION ALL
SELECT CAST(CASE
    WHEN s.is_deleted != 0 THEN 'deleted_session'
    WHEN s.ended_at IS NOT NULL THEN 'session'
    WHEN s.directory = 'mnemo/1' AND s.mcp_instance_id IS NULL
      AND s.id IN (SELECT 'mnemo-protocol-' || owned_projects.namespace_id FROM owned_projects)
      AND NOT EXISTS (SELECT 1 FROM execution_sessions e WHERE e.session_id = s.id)
    THEN 'session'
    ELSE 'open_session'
END AS TEXT),
CAST(json_array(s.id, s.project, s.directory, s.started_at, s.ended_at, s.summary, s.is_deleted,
                s.provenance_id, s.last_compact_at, s.updated_at, s.mcp_pid, s.mcp_instance_id) AS TEXT)
FROM sessions s WHERE s.id IN (SELECT owned_sessions.owned_session_id FROM owned_sessions)
UNION ALL
SELECT CAST(CASE WHEN o.is_deleted = 0 THEN 'observation' ELSE 'deleted_observation' END AS TEXT),
       CAST(json_array(o.id, o.sync_id, o.session_id, o.type, o.title, o.content, o.tool_name, o.scope,
                      o.topic_key, o.normalized_hash, o.revision_count, o.duplicate_count, o.last_seen_at,
                      o.created_at, o.updated_at, o.is_deleted, o.provenance_id) AS TEXT)
FROM observations o WHERE o.id IN (SELECT owned_observations.owned_observation_id FROM owned_observations)
UNION ALL
SELECT CAST(CASE WHEN p.is_deleted = 0 THEN 'prompt' ELSE 'deleted_prompt' END AS TEXT),
       CAST(json_array(p.id, p.sync_id, p.session_id, p.content, p.created_at, p.is_deleted, p.provenance_id) AS TEXT)
FROM user_prompts p WHERE p.session_id IN (SELECT owned_sessions.owned_session_id FROM owned_sessions)
UNION ALL
SELECT CAST(CASE WHEN e.project IN (SELECT owned_projects.namespace_id FROM owned_projects)
     AND s.project = sqlc.arg('owner_id') AND s.is_deleted = 0
     AND NOT EXISTS (SELECT 1 FROM retired_executions r WHERE r.project = e.project AND r.execution_key = e.execution_key)
     THEN 'execution' ELSE 'invalid_execution' END AS TEXT),
       CAST(json_array(e.project, e.execution_key, e.session_id, e.created_at) AS TEXT)
FROM execution_sessions e JOIN sessions s ON s.id = e.session_id
WHERE e.project IN (SELECT owned_projects.namespace_id FROM owned_projects) OR e.session_id IN (SELECT owned_sessions.owned_session_id FROM owned_sessions)
UNION ALL
SELECT CAST('retired_execution' AS TEXT), CAST(json_array(retired_executions.project, retired_executions.execution_key, retired_executions.retired_at) AS TEXT)
FROM retired_executions WHERE retired_executions.project IN (SELECT owned_projects.namespace_id FROM owned_projects)
UNION ALL
SELECT CAST('observation_tag' AS TEXT), CAST(json_array(observation_tags.observation_id, observation_tags.tag, observation_tags.is_deleted) AS TEXT)
FROM observation_tags WHERE observation_tags.observation_id IN (SELECT owned_observations.owned_observation_id FROM owned_observations)
UNION ALL
SELECT CAST('session_tag' AS TEXT), CAST(json_array(session_tags.session_id, session_tags.tag, session_tags.is_deleted) AS TEXT)
FROM session_tags WHERE session_tags.session_id IN (SELECT owned_sessions.owned_session_id FROM owned_sessions)
UNION ALL
SELECT CAST(CASE WHEN observation_reviews.observation_id IN (SELECT owned_observations.owned_observation_id FROM owned_observations) THEN 'review' ELSE 'foreign_review' END AS TEXT),
       CAST(json_array(observation_reviews.observation_id, observation_reviews.state, observation_reviews.reason, observation_reviews.superseded_by, observation_reviews.reviewed_at, observation_reviews.is_deleted, observation_reviews.updated_at) AS TEXT)
FROM observation_reviews
WHERE observation_reviews.observation_id IN (SELECT owned_observations.owned_observation_id FROM owned_observations)
   OR (observation_reviews.is_deleted = 0 AND observation_reviews.superseded_by IN (SELECT owned_observations.owned_observation_id FROM owned_observations))
UNION ALL
SELECT CAST('extension' AS TEXT),
       CAST(json_array(observation_extension_fields.observation_id, observation_extension_fields.namespace, observation_extension_fields.version, observation_extension_fields.field_name, observation_extension_fields.field_value, observation_extension_fields.is_indexed, observation_extension_fields.is_unique) AS TEXT)
FROM observation_extension_fields WHERE observation_extension_fields.observation_id IN (SELECT owned_observations.owned_observation_id FROM owned_observations)
ORDER BY 1, 2;

-- name: MarkProjectPruned :exec
INSERT INTO pruned_projects (project_id) VALUES (?);

-- name: ProjectPruned :one
SELECT EXISTS(SELECT 1 FROM pruned_projects WHERE project_id = ?);

-- name: RetireProjectExecutions :exec
INSERT INTO retired_executions (project, execution_key)
SELECT project, execution_key FROM execution_sessions WHERE project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id'))
ON CONFLICT(project, execution_key) DO NOTHING;

-- name: DeleteProjectExecutionBindings :execrows
DELETE FROM execution_sessions WHERE project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id'));

-- name: PruneProjectObservations :execrows
UPDATE observations SET is_deleted = 1, updated_at = datetime('now')
WHERE is_deleted = 0 AND session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id')));

-- name: PruneProjectPrompts :execrows
UPDATE user_prompts SET is_deleted = 1
WHERE is_deleted = 0 AND session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id')));

-- name: PruneProjectSessionTags :exec
UPDATE session_tags SET is_deleted = 1
WHERE is_deleted = 0 AND session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id')));

-- name: PruneProjectObservationTags :exec
UPDATE observation_tags SET is_deleted = 1
WHERE is_deleted = 0 AND observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id'))));

-- name: PruneProjectReviews :exec
UPDATE observation_reviews SET is_deleted = 1, updated_at = datetime('now')
WHERE is_deleted = 0 AND observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id'))));

-- name: PruneProjectExtensions :exec
DELETE FROM observation_extension_fields WHERE observation_id IN (SELECT observations.id FROM observations WHERE observations.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id'))));

-- name: PruneProjectSessions :execrows
UPDATE sessions SET is_deleted = 1, ended_at = COALESCE(ended_at, datetime('now')), updated_at = datetime('now')
WHERE is_deleted = 0 AND project IN (SELECT projects.id FROM projects WHERE projects.id = sqlc.arg('owner_id') UNION ALL SELECT project_consolidations.source_id FROM project_consolidations WHERE project_consolidations.owner_id = sqlc.arg('owner_id'));
