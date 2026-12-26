-- name: DeleteExecutionBinding :execrows
DELETE FROM execution_sessions WHERE project = sqlc.arg('project') AND execution_key = sqlc.arg('execution_key');

-- name: ExecutionRetired :one
SELECT EXISTS(SELECT 1 FROM retired_executions WHERE project = sqlc.arg('project') AND execution_key = sqlc.arg('execution_key'));

-- name: InsertDiscardedEvent :execrows
INSERT INTO processed_events (id, event_type, project, execution_key, disposition)
VALUES (sqlc.arg('id'), sqlc.arg('event_type'), sqlc.arg('project'), sqlc.arg('execution_key'), 'discarded')
ON CONFLICT(id) DO NOTHING;

-- name: ListIntegrationSessions :many
SELECT s.id FROM sessions s
WHERE s.project = sqlc.arg('project') AND s.is_deleted = 0
  AND s.id NOT LIKE 'mnemo-protocol-%'
  AND (s.id = sqlc.arg('canonical_id') OR (s.id NOT LIKE 'execution-%' AND s.ended_at IS NOT NULL))
  AND NOT (s.mcp_instance_id IS NOT NULL AND s.ended_at IS NULL)
  AND NOT EXISTS (SELECT 1 FROM execution_sessions e WHERE e.session_id = s.id)
ORDER BY s.id;

-- name: MoveOrphanObservations :execrows
UPDATE observations SET session_id = sqlc.arg('target_id')
WHERE session_id = sqlc.arg('source_id') AND is_deleted = 0;

-- name: MoveOrphanPrompts :execrows
UPDATE user_prompts SET session_id = sqlc.arg('target_id')
WHERE session_id = sqlc.arg('source_id') AND is_deleted = 0;

-- name: RetireExecution :exec
INSERT INTO retired_executions (project, execution_key)
VALUES (sqlc.arg('project'), sqlc.arg('execution_key'));

-- name: SoftDeleteOrphanObservations :execrows
UPDATE observations SET is_deleted = 1, updated_at = datetime('now')
WHERE session_id = ? AND is_deleted = 0;

-- name: SoftDeleteOrphanPrompts :execrows
UPDATE user_prompts SET is_deleted = 1 WHERE session_id = ? AND is_deleted = 0;

-- name: EnsureExecutionProject :exec
INSERT INTO projects (id, name, is_deleted) VALUES (sqlc.arg('id'), sqlc.arg('id'), 0)
ON CONFLICT(id) DO NOTHING;

-- name: ExecutionProjectInactive :one
SELECT EXISTS(SELECT 1 FROM projects WHERE id = ? AND is_deleted != 0);

-- name: ListOrphanObservationIDs :many
SELECT id FROM observations WHERE session_id = ? AND is_deleted = 0 ORDER BY id;

-- name: ListOrphanPromptIDs :many
SELECT id FROM user_prompts WHERE session_id = ? AND is_deleted = 0 ORDER BY id;
