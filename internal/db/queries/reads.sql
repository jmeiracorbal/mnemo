-- name: ListObservations :many
SELECT o.id, ifnull(o.sync_id, '') AS sync_id, o.session_id, o.type, o.title, o.content,
       o.tool_name, s.project AS project, o.scope, o.topic_key, o.revision_count, o.duplicate_count,
       o.last_seen_at, o.created_at, o.updated_at, o.is_deleted, o.provenance_id
FROM observations o
JOIN sessions s ON s.id = o.session_id
WHERE o.is_deleted = 0
  AND (sqlc.arg('project') = '' OR s.project = sqlc.arg('project'))
  AND (sqlc.arg('scope') = '' OR o.scope = sqlc.arg('scope'))
  AND (
    sqlc.arg('tag_count') = 0 OR o.id IN (
      SELECT ot.observation_id
      FROM observation_tags ot
      WHERE ot.is_deleted = 0 AND ot.tag IN (SELECT value FROM json_each(sqlc.arg('tags_json')))
      GROUP BY ot.observation_id
      HAVING COUNT(DISTINCT ot.tag) = sqlc.arg('tag_count')
    )
  )
ORDER BY o.created_at DESC, o.id DESC
LIMIT sqlc.arg('result_limit');

-- name: ListRecentObservations :many
SELECT o.id, ifnull(o.sync_id, '') AS sync_id, o.session_id, o.type, o.title, o.content,
       o.tool_name, s.project AS project, o.scope, o.topic_key, o.revision_count, o.duplicate_count,
       o.last_seen_at, o.created_at, o.updated_at, o.is_deleted, o.provenance_id,
       (CASE WHEN sqlc.arg('topic_key') != '' AND o.topic_key = sqlc.arg('topic_key') THEN 1 ELSE 0 END) +
       (SELECT COUNT(*) FROM observation_tags bt
        WHERE bt.observation_id = o.id
          AND bt.is_deleted = 0
          AND bt.tag IN (SELECT value FROM json_each(sqlc.arg('prefer_tags_json')))) AS preference_score
FROM observations o
JOIN sessions s ON s.id = o.session_id
WHERE o.is_deleted = 0
  AND (sqlc.arg('project') = '' OR s.project = sqlc.arg('project'))
  AND (sqlc.arg('scope') = '' OR o.scope = sqlc.arg('scope'))
  AND (
    sqlc.arg('tag_count') = 0 OR o.id IN (
      SELECT ot.observation_id
      FROM observation_tags ot
      WHERE ot.is_deleted = 0 AND ot.tag IN (SELECT value FROM json_each(sqlc.arg('tags_json')))
      GROUP BY ot.observation_id
      HAVING COUNT(DISTINCT ot.tag) = sqlc.arg('tag_count')
    )
  )
ORDER BY preference_score DESC, o.created_at DESC, o.id DESC
LIMIT sqlc.arg('result_limit');

-- name: SearchObservationsByFilter :many
SELECT o.id, ifnull(o.sync_id, '') AS sync_id, o.session_id, o.type, o.title, o.content,
       o.tool_name, s.project AS project, o.scope, o.topic_key, o.revision_count, o.duplicate_count,
       o.last_seen_at, o.created_at, o.updated_at, o.is_deleted, o.provenance_id,
       CAST((SELECT COUNT(*) FROM observation_tags bt
             WHERE bt.observation_id = o.id
               AND bt.is_deleted = 0
               AND bt.tag IN (SELECT value FROM json_each(sqlc.arg('prefer_tags_json')))) AS REAL) AS relevance
FROM observations o
JOIN sessions s ON s.id = o.session_id
LEFT JOIN provenance_contexts pc ON pc.id = o.provenance_id
WHERE o.is_deleted = 0
  AND (sqlc.arg('type') = '' OR o.type = sqlc.arg('type'))
  AND (sqlc.arg('project') = '' OR s.project = sqlc.arg('project'))
  AND (sqlc.arg('scope') = '' OR o.scope = sqlc.arg('scope'))
  AND (sqlc.arg('topic_key') = '' OR o.topic_key = sqlc.arg('topic_key'))
  AND (
    sqlc.arg('tag_count') = 0 OR o.id IN (
      SELECT ot.observation_id
      FROM observation_tags ot
      WHERE ot.is_deleted = 0 AND ot.tag IN (SELECT value FROM json_each(sqlc.arg('tags_json')))
      GROUP BY ot.observation_id
      HAVING COUNT(DISTINCT ot.tag) = sqlc.arg('tag_count')
    )
  )
  AND NOT EXISTS (
    SELECT 1 FROM json_each(sqlc.arg('extension_filters_json')) AS f
    WHERE NOT EXISTS (
      SELECT 1 FROM observation_extension_fields e
      WHERE e.observation_id = o.id AND e.is_indexed = 1
        AND e.namespace = json_extract(f.value, '$.namespace')
        AND e.version IN (SELECT value FROM json_each(f.value, '$.versions'))
        AND e.field_name = json_extract(f.value, '$.field')
        AND (
          (json_array_length(f.value, '$.comparisons') = 0
            AND e.field_value IN (SELECT value FROM json_each(f.value, '$.values')))
          OR (
            json_array_length(f.value, '$.comparisons') > 0
            AND (SELECT CASE WHEN actual < target THEN -1 WHEN actual > target THEN 1 ELSE 0 END
                 FROM (SELECT CASE json_extract(f.value, '$.kind') WHEN 'integer' THEN CAST(e.field_value AS INTEGER) WHEN 'number' THEN CAST(e.field_value AS REAL) WHEN 'string' THEN json_extract(e.field_value, '$') END AS actual,
                              CASE json_extract(f.value, '$.kind') WHEN 'integer' THEN CAST(json_extract(f.value, '$.values[0]') AS INTEGER) WHEN 'number' THEN CAST(json_extract(f.value, '$.values[0]') AS REAL) WHEN 'string' THEN json_extract(json_extract(f.value, '$.values[0]'), '$') END AS target)) IN
                (SELECT value FROM json_each(f.value, '$.comparisons'))
          )
        )
    )
  )
  AND (sqlc.arg('agent_id') = '' OR pc.agent_id = sqlc.arg('agent_id'))
  AND (sqlc.arg('source_kind_id') = '' OR pc.source_kind_id = sqlc.arg('source_kind_id'))
  AND (sqlc.arg('tool_id') = '' OR pc.tool_id = sqlc.arg('tool_id'))
  AND (sqlc.arg('model_id') = '' OR pc.model_id = sqlc.arg('model_id'))
  AND (sqlc.arg('mcp_client_id') = '' OR pc.mcp_client_id = sqlc.arg('mcp_client_id'))
ORDER BY relevance DESC, o.created_at DESC, o.id DESC
LIMIT sqlc.arg('result_limit');

-- name: SearchObservationsFTS :many
SELECT o.id, ifnull(o.sync_id, '') AS sync_id, o.session_id, o.type, o.title, o.content,
       o.tool_name, s.project AS project, o.scope, o.topic_key, o.revision_count, o.duplicate_count,
       o.last_seen_at, o.created_at, o.updated_at, o.is_deleted, o.provenance_id,
       CAST(observations_fts.rank - CAST((SELECT COUNT(*) FROM observation_tags bt
                        WHERE bt.observation_id = o.id
                          AND bt.tag IN (SELECT value FROM json_each(sqlc.arg('prefer_tags_json')))) AS REAL) * 0.5 AS REAL) AS relevance
FROM observations_fts(sqlc.arg('fts_query'))
JOIN observations o ON o.id = observations_fts.rowid
JOIN sessions s ON s.id = o.session_id
LEFT JOIN provenance_contexts pc ON pc.id = o.provenance_id
WHERE o.is_deleted = 0
  AND (sqlc.arg('type') = '' OR o.type = sqlc.arg('type'))
  AND (sqlc.arg('project') = '' OR s.project = sqlc.arg('project'))
  AND (sqlc.arg('scope') = '' OR o.scope = sqlc.arg('scope'))
  AND (sqlc.arg('topic_key') = '' OR o.topic_key = sqlc.arg('topic_key'))
  AND (
    sqlc.arg('tag_count') = 0 OR o.id IN (
      SELECT ot.observation_id
      FROM observation_tags ot
      WHERE ot.is_deleted = 0 AND ot.tag IN (SELECT value FROM json_each(sqlc.arg('tags_json')))
      GROUP BY ot.observation_id
      HAVING COUNT(DISTINCT ot.tag) = sqlc.arg('tag_count')
    )
  )
  AND NOT EXISTS (
    SELECT 1 FROM json_each(sqlc.arg('extension_filters_json')) AS f
    WHERE NOT EXISTS (
      SELECT 1 FROM observation_extension_fields e
      WHERE e.observation_id = o.id AND e.is_indexed = 1
        AND e.namespace = json_extract(f.value, '$.namespace')
        AND e.version IN (SELECT value FROM json_each(f.value, '$.versions'))
        AND e.field_name = json_extract(f.value, '$.field')
        AND (
          (json_array_length(f.value, '$.comparisons') = 0
            AND e.field_value IN (SELECT value FROM json_each(f.value, '$.values')))
          OR (
            json_array_length(f.value, '$.comparisons') > 0
            AND (SELECT CASE WHEN actual < target THEN -1 WHEN actual > target THEN 1 ELSE 0 END
                 FROM (SELECT CASE json_extract(f.value, '$.kind') WHEN 'integer' THEN CAST(e.field_value AS INTEGER) WHEN 'number' THEN CAST(e.field_value AS REAL) WHEN 'string' THEN json_extract(e.field_value, '$') END AS actual,
                              CASE json_extract(f.value, '$.kind') WHEN 'integer' THEN CAST(json_extract(f.value, '$.values[0]') AS INTEGER) WHEN 'number' THEN CAST(json_extract(f.value, '$.values[0]') AS REAL) WHEN 'string' THEN json_extract(json_extract(f.value, '$.values[0]'), '$') END AS target)) IN
                (SELECT value FROM json_each(f.value, '$.comparisons'))
          )
        )
    )
  )
  AND (sqlc.arg('agent_id') = '' OR pc.agent_id = sqlc.arg('agent_id'))
  AND (sqlc.arg('source_kind_id') = '' OR pc.source_kind_id = sqlc.arg('source_kind_id'))
  AND (sqlc.arg('tool_id') = '' OR pc.tool_id = sqlc.arg('tool_id'))
  AND (sqlc.arg('model_id') = '' OR pc.model_id = sqlc.arg('model_id'))
  AND (sqlc.arg('mcp_client_id') = '' OR pc.mcp_client_id = sqlc.arg('mcp_client_id'))
ORDER BY relevance
LIMIT sqlc.arg('result_limit');

-- name: ListRecentPrompts :many
SELECT p.id, ifnull(p.sync_id, '') AS sync_id, p.session_id, p.content,
       s.project AS project, p.created_at, p.provenance_id
FROM user_prompts p
JOIN sessions s ON s.id = p.session_id
WHERE p.is_deleted = 0
  AND (sqlc.arg('project') = '' OR s.project = sqlc.arg('project'))
ORDER BY p.created_at DESC
LIMIT sqlc.arg('result_limit');

-- name: SearchPromptsFTS :many
SELECT p.id, ifnull(p.sync_id, '') AS sync_id, p.session_id, p.content,
       s.project AS project, p.created_at, p.provenance_id
FROM user_prompts_fts(sqlc.arg('fts_query'))
JOIN user_prompts p ON p.id = user_prompts_fts.rowid
JOIN sessions s ON s.id = p.session_id
WHERE p.is_deleted = 0
  AND (sqlc.arg('project') = '' OR s.project = sqlc.arg('project'))
ORDER BY user_prompts_fts.rank
LIMIT sqlc.arg('result_limit');

-- name: ListObservationPage :one
WITH matched AS (
  SELECT o.id, o.created_at, o.sync_id
  FROM observations o
  JOIN sessions s ON s.id = o.session_id
  LEFT JOIN provenance_contexts pc ON pc.id = o.provenance_id
  WHERE o.is_deleted = 0
    AND (sqlc.arg('project') = '' OR s.project = sqlc.arg('project'))
    AND (sqlc.arg('type') = '' OR o.type = sqlc.arg('type'))
    AND (sqlc.arg('scope') = '' OR o.scope = sqlc.arg('scope'))
    AND (sqlc.arg('topic_key') = '' OR o.topic_key = sqlc.arg('topic_key'))
    AND (sqlc.arg('created_from') = '' OR julianday(o.created_at) >= julianday(sqlc.arg('created_from')))
    AND (sqlc.arg('created_before') = '' OR julianday(o.created_at) < julianday(sqlc.arg('created_before')))
    AND (sqlc.arg('updated_from') = '' OR julianday(o.updated_at) >= julianday(sqlc.arg('updated_from')))
    AND (sqlc.arg('updated_before') = '' OR julianday(o.updated_at) < julianday(sqlc.arg('updated_before')))
    AND (
      sqlc.arg('tag_count') = 0 OR o.id IN (
        SELECT ot.observation_id
        FROM observation_tags ot
        WHERE ot.is_deleted = 0 AND ot.tag IN (SELECT value FROM json_each(sqlc.arg('tags_json')))
        GROUP BY ot.observation_id
        HAVING COUNT(DISTINCT ot.tag) = sqlc.arg('tag_count')
      )
    )
  AND NOT EXISTS (
    SELECT 1 FROM json_each(sqlc.arg('extension_filters_json')) AS f
    WHERE NOT EXISTS (
      SELECT 1 FROM observation_extension_fields e
      WHERE e.observation_id = o.id AND e.is_indexed = 1
        AND e.namespace = json_extract(f.value, '$.namespace')
        AND e.version IN (SELECT value FROM json_each(f.value, '$.versions'))
        AND e.field_name = json_extract(f.value, '$.field')
        AND (
          (json_array_length(f.value, '$.comparisons') = 0
            AND e.field_value IN (SELECT value FROM json_each(f.value, '$.values')))
          OR (
            json_array_length(f.value, '$.comparisons') > 0
            AND (SELECT CASE WHEN actual < target THEN -1 WHEN actual > target THEN 1 ELSE 0 END
                 FROM (SELECT CASE json_extract(f.value, '$.kind') WHEN 'integer' THEN CAST(e.field_value AS INTEGER) WHEN 'number' THEN CAST(e.field_value AS REAL) WHEN 'string' THEN json_extract(e.field_value, '$') END AS actual,
                              CASE json_extract(f.value, '$.kind') WHEN 'integer' THEN CAST(json_extract(f.value, '$.values[0]') AS INTEGER) WHEN 'number' THEN CAST(json_extract(f.value, '$.values[0]') AS REAL) WHEN 'string' THEN json_extract(json_extract(f.value, '$.values[0]'), '$') END AS target)) IN
                (SELECT value FROM json_each(f.value, '$.comparisons'))
          )
        )
    )
  )
    AND (sqlc.arg('agent_id') = '' OR pc.agent_id = sqlc.arg('agent_id'))
    AND (sqlc.arg('source_kind_id') = '' OR pc.source_kind_id = sqlc.arg('source_kind_id'))
    AND (sqlc.arg('tool_id') = '' OR pc.tool_id = sqlc.arg('tool_id'))
    AND (sqlc.arg('model_id') = '' OR pc.model_id = sqlc.arg('model_id'))
    AND (sqlc.arg('mcp_client_id') = '' OR pc.mcp_client_id = sqlc.arg('mcp_client_id'))
), page AS (
  SELECT id FROM matched
  WHERE sqlc.arg('cursor_created') = ''
     OR created_at < sqlc.arg('cursor_created')
     OR (created_at = sqlc.arg('cursor_created') AND sync_id < sqlc.arg('cursor_sync'))
  ORDER BY created_at DESC, sync_id DESC
  LIMIT sqlc.arg('result_limit')
)
SELECT CAST(json_object(
  'ids', json((SELECT json_group_array(id) FROM page)),
  'total_count', (SELECT COUNT(*) FROM matched)
) AS TEXT) AS page_json;
