-- name: DeleteObservationExtensionFields :exec
DELETE FROM observation_extension_fields WHERE observation_id = ?;

-- name: FindUniqueExtensionField :one
SELECT observation_id FROM observation_extension_fields
WHERE namespace = ?1 AND field_name = ?2 AND field_value = ?3 AND is_unique = 1;

-- name: GetExtensionSchema :one
SELECT definition FROM extension_schemas WHERE namespace = ?1 AND version = ?2;

-- name: InsertExtensionSchema :exec
INSERT INTO extension_schemas (namespace, version, definition) VALUES (?1, ?2, ?3);

-- name: InsertObservationExtensionField :exec
INSERT INTO observation_extension_fields (observation_id, namespace, version, field_name, field_value, is_indexed, is_unique)
VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7);

-- name: ListExtensionSchemas :many
SELECT namespace, version, definition FROM extension_schemas ORDER BY namespace, version;

-- name: ListObservationExtensionFields :many
SELECT observation_id, namespace, version, field_name, field_value, is_indexed, is_unique
FROM observation_extension_fields WHERE observation_id = ? ORDER BY namespace, field_name;
