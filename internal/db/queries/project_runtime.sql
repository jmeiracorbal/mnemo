-- name: CountObservationProjectRows :one
SELECT COUNT(*)
FROM observations o
JOIN sessions s ON s.id = o.session_id
WHERE s.project = sqlc.arg('project_name');

-- name: CountSessionProjectRows :one
SELECT COUNT(*) FROM sessions WHERE project = sqlc.arg('project_name');

-- name: CountPromptProjectRows :one
SELECT COUNT(*)
FROM user_prompts p
JOIN sessions s ON s.id = p.session_id
WHERE s.project = sqlc.arg('project_name');

-- name: RenameSessionProject :execrows
UPDATE sessions SET project = sqlc.arg('new_name') WHERE project = sqlc.arg('old_name');

-- name: GetProjectOwner :one
SELECT owner_id FROM project_consolidations WHERE source_id = ?;

-- name: InsertProjectConsolidation :exec
INSERT INTO project_consolidations (source_id, owner_id) VALUES (?, ?);

-- name: MoveProjectConsolidations :exec
UPDATE project_consolidations SET owner_id = sqlc.arg('destination') WHERE owner_id = sqlc.arg('source');

-- name: ProjectConsolidationSessionConflict :one
SELECT EXISTS(
    SELECT 1 FROM sessions s
    WHERE (s.project = sqlc.arg('source') OR s.project = sqlc.arg('destination'))
      AND s.is_deleted = 0 AND s.ended_at IS NULL
      AND s.mcp_instance_id IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM execution_sessions e WHERE e.session_id = s.id)
    GROUP BY s.mcp_instance_id
    HAVING COUNT(DISTINCT s.project) > 1
);

-- name: ProjectConsolidationTopicConflict :one
SELECT EXISTS(
    SELECT 1 FROM observations o
    JOIN sessions s ON s.id = o.session_id
    WHERE (s.project = sqlc.arg('source') OR s.project = sqlc.arg('destination'))
      AND o.is_deleted = 0
      AND o.topic_key IS NOT NULL AND o.topic_key != ''
    GROUP BY o.topic_key, o.scope
    HAVING COUNT(DISTINCT s.project) > 1
);
