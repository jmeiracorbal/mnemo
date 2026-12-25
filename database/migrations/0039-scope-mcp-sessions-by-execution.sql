-- A transport can host multiple independently identified native executions.
-- Their unique associations are enforced by execution_sessions; the instance
-- remains a lifecycle owner, not a native execution identifier.
DROP INDEX ux_sessions_open_mcp_instance;
CREATE INDEX idx_sessions_open_mcp_instance ON sessions(project, mcp_instance_id) WHERE mcp_instance_id IS NOT NULL AND ended_at IS NULL AND is_deleted = 0;
