-- name: ClaimDeliveryFailure :execrows
INSERT INTO durable_delivery_failures (kind, delivery_id, fingerprint, operation, project_id, execution_key, classification, reason)
VALUES (sqlc.arg('kind'), sqlc.arg('delivery_id'), sqlc.arg('fingerprint'), sqlc.arg('operation'), sqlc.arg('project_id'), sqlc.arg('execution_key'), 'transient', 'processing')
ON CONFLICT(kind, delivery_id, fingerprint) DO UPDATE SET attempts = durable_delivery_failures.attempts + 1, last_seen_at = datetime('now')
WHERE durable_delivery_failures.classification <> 'permanent';

-- name: CompleteDeliveryFailure :execrows
UPDATE durable_delivery_failures
SET classification = sqlc.arg('classification'), reason = sqlc.arg('reason'), error_code = sqlc.arg('error_code')
WHERE kind = sqlc.arg('kind') AND delivery_id = sqlc.arg('delivery_id') AND fingerprint = sqlc.arg('fingerprint');

-- name: DeleteDeliveryFailure :execrows
DELETE FROM durable_delivery_failures
WHERE kind = sqlc.arg('kind') AND delivery_id = sqlc.arg('delivery_id') AND fingerprint = sqlc.arg('fingerprint');

-- name: GetDeliveryFailure :one
SELECT kind, delivery_id, fingerprint, operation, project_id, execution_key, classification, reason, error_code, attempts, first_seen_at, last_seen_at
FROM durable_delivery_failures
WHERE kind = sqlc.arg('kind') AND delivery_id = sqlc.arg('delivery_id') AND fingerprint = sqlc.arg('fingerprint');

-- name: CountDeliveryFailuresByClass :many
SELECT classification, COUNT(*) AS count
FROM durable_delivery_failures
GROUP BY classification
ORDER BY classification;

-- name: ListDeliveryFailures :many
SELECT kind, delivery_id, fingerprint, operation, project_id, execution_key, classification, reason, error_code, attempts, first_seen_at, last_seen_at
FROM durable_delivery_failures
ORDER BY CASE WHEN classification = 'permanent' THEN 1 ELSE 0 END,
    last_seen_at DESC, kind, delivery_id, fingerprint
LIMIT sqlc.arg('detail_limit');
