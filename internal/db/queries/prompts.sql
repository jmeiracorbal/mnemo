-- name: InsertPrompt :one
INSERT INTO user_prompts (sync_id, session_id, content, is_deleted, provenance_id)
VALUES (
  sqlc.arg('sync_id'), sqlc.arg('session_id'), sqlc.arg('content'),
  sqlc.arg('is_deleted'), sqlc.narg('provenance_id')
)
RETURNING id;

-- name: GetPromptIdentityBySyncID :one
SELECT p.session_id, s.project
FROM user_prompts p
JOIN sessions s ON s.id = p.session_id
WHERE p.sync_id = ?;
