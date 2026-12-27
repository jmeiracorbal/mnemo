-- name: GetExecutionSessionEndedAt :one
SELECT ended_at FROM sessions
WHERE id = sqlc.arg('id') AND project = sqlc.arg('project') AND is_deleted = 0;

-- name: InsertExecutionSessionIfMissing :exec
INSERT INTO execution_sessions (project, execution_key, session_id)
VALUES (sqlc.arg('project'), sqlc.arg('execution_key'), sqlc.arg('session_id'))
ON CONFLICT(project, execution_key) DO NOTHING;

-- name: BindExecutionSessionKey :exec
INSERT INTO execution_sessions (project, execution_key, session_id)
VALUES (sqlc.arg('project'), sqlc.arg('execution_key'), sqlc.arg('session_id'))
ON CONFLICT(project, execution_key) DO UPDATE SET session_id = excluded.session_id;

-- name: InsertProcessedEvent :execrows
INSERT INTO processed_events (id, event_type, project, execution_key)
VALUES (sqlc.arg('id'), sqlc.arg('event_type'), sqlc.arg('project'), sqlc.arg('execution_key'))
ON CONFLICT(id) DO NOTHING;

-- name: GetExecutionSessionID :one
SELECT session_id FROM execution_sessions
WHERE project = sqlc.arg('project') AND execution_key = sqlc.arg('execution_key');

-- name: GetProcessedMCPCommandResult :one
SELECT action, request_hash, result_json FROM processed_mcp_commands WHERE id = sqlc.arg('id');

-- name: ClaimProcessedMCPCommand :execrows
INSERT INTO processed_mcp_commands (id, action, result_json, request_hash)
VALUES (sqlc.arg('id'), sqlc.arg('action'), '', sqlc.arg('request_hash'))
ON CONFLICT(id) DO NOTHING;

-- name: CompleteProcessedMCPCommand :execrows
UPDATE processed_mcp_commands SET result_json = sqlc.arg('result_json')
WHERE id = sqlc.arg('id') AND result_json = '';

-- name: ExecutionSessionBound :one
SELECT EXISTS(SELECT 1 FROM execution_sessions WHERE session_id = ?);

-- name: ListInvalidExecutionBindings :many
SELECT e.project, e.execution_key, e.session_id
FROM execution_sessions e
WHERE NOT EXISTS (
    SELECT 1 FROM sessions s
    JOIN projects p ON p.id = s.project AND p.is_deleted = 0
    LEFT JOIN project_consolidations c ON c.source_id = e.project
    WHERE s.id = e.session_id AND s.project = COALESCE(c.owner_id, e.project) AND s.is_deleted = 0
)
ORDER BY e.project, e.execution_key;

