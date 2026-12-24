-- Only live rows are indexed. Removing a previously deleted row from FTS5
-- can corrupt the index or fail with SQLITE_CORRUPT_VTAB.
DROP TRIGGER obs_fts_delete;
DROP TRIGGER obs_fts_update;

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

DROP TRIGGER user_prompt_fts_delete;
DROP TRIGGER user_prompt_fts_update;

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

-- Reconstruct the derived indexes from live rows, without changing content.
INSERT INTO observations_fts(observations_fts) VALUES ('delete-all');
INSERT INTO observations_fts(rowid, title, content, tool_name, type)
SELECT id, title, content, tool_name, type FROM observations WHERE is_deleted = 0;

INSERT INTO user_prompts_fts(user_prompts_fts) VALUES ('delete-all');
INSERT INTO user_prompts_fts(rowid, content)
SELECT id, content FROM user_prompts WHERE is_deleted = 0;
