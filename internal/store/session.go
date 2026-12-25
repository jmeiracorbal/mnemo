package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// ResolveMCPInstanceSession returns this MCP instance's open session for a
// project, creating it on the first write. The opaque instance ID is generated
// by the MCP server at startup; mcpPID is never used for identity or lookup,
// only by CloseOrphanedMCPSessions to detect a server that already exited.
func (s *Store) ResolveMCPInstanceSession(project, directory, instanceID string, mcpPID int) (string, error) {
	if strings.TrimSpace(project) == "" {
		return "", fmt.Errorf("project id must not be empty")
	}
	if strings.TrimSpace(directory) == "" {
		return "", fmt.Errorf("directory must not be empty: pass the project working directory")
	}
	if strings.TrimSpace(instanceID) == "" {
		return "", fmt.Errorf("MCP instance id must not be empty")
	}

	var sessionID string
	err := s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		id, err := q.GetOpenSessionByMCPInstance(context.Background(), dbgen.GetOpenSessionByMCPInstanceParams{
			Project: project, McpInstanceID: sql.NullString{String: instanceID, Valid: true},
		})
		if err == nil {
			sessionID = id
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if err := s.ensureProjectTx(tx, project); err != nil {
			return err
		}

		sessionID, err = insertMCPInstanceSession(q, project, directory, instanceID, mcpPID)
		return err
	})
	if err != nil {
		return "", err
	}
	return sessionID, nil
}

// insertMCPInstanceSession creates a transport-owned session. The caller
// decides its domain identity and performs any binding in the same transaction.
func insertMCPInstanceSession(q *dbgen.Queries, project, directory, instanceID string, pid int) (string, error) {
	id := "mcp-" + uuid.NewString()
	err := q.InsertMCPInstanceSession(context.Background(), dbgen.InsertMCPInstanceSessionParams{
		ID: id, Project: project, Directory: directory,
		McpPid: sql.NullInt64{Int64: int64(pid), Valid: true}, McpInstanceID: sql.NullString{String: instanceID, Valid: true},
	})
	return id, err
}

// resolveMCPExecutionSession resolves an explicitly identified execution and
// its transport ownership atomically. Independent executions can share one
// transport. An open session owned by another connection cannot be stolen.
// A new connection can start a successor to its predecessor's closed MCP
// session (the established connection lifecycle); native-only closed sessions
// cannot be reopened or replaced by this operation.
func (s *Store) resolveMCPExecutionSession(identity agents.Identity, directory, instanceID string, pid int) (string, error) {
	var sessionID string
	err := s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		ctx := context.Background()
		if err := requireActiveExecution(ctx, q, identity.Project, identity.Execution); err != nil {
			return err
		}
		id, err := q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
			Project: identity.Project, ExecutionKey: identity.Execution,
		})
		if err == sql.ErrNoRows {
			id, err = s.ensureExecutionSessionTx(tx, identity, directory, false)
		}
		if err != nil {
			return err
		}
		session, err := executionSessionPayload(q, identity.Project, id)
		if err != nil {
			return err
		}
		if session.EndedAt.Valid {
			if !session.McpInstanceID.Valid || session.McpInstanceID.String == instanceID {
				return &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is already closed"}
			}
			// This is an explicit new transport lifetime, not a guessed
			// execution identity. Preserve the prior closed session.
			id, err = insertMCPInstanceSession(q, identity.Project, directory, instanceID, pid)
			if err != nil {
				return err
			}
			if err := q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
				Project: identity.Project, ExecutionKey: identity.Execution, SessionID: id,
			}); err != nil {
				return err
			}
		} else if session.McpInstanceID.Valid {
			if session.McpInstanceID.String != instanceID {
				return &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is owned by another active MCP connection"}
			}
		} else {
			if err := q.AttachMCPInstanceSession(ctx, dbgen.AttachMCPInstanceSessionParams{
				ID: id, McpInstanceID: sql.NullString{String: instanceID, Valid: true},
				McpPid: sql.NullInt64{Int64: int64(pid), Valid: true},
			}); err != nil {
				return err
			}
		}
		sessionID = id
		return nil
	})
	return sessionID, err
}

// CloseMCPInstanceSessions closes every still-open session owned by an MCP
// instance when its stdio connection terminates.
func (s *Store) CloseMCPInstanceSessions(instanceID string) error {
	if strings.TrimSpace(instanceID) == "" {
		return fmt.Errorf("MCP instance id must not be empty")
	}
	return s.withTx(func(tx *sql.Tx) error {
		return s.q.WithTx(tx).CloseMCPInstanceSessions(context.Background(), sql.NullString{String: instanceID, Valid: true})
	})
}

// CloseOrphanedMCPSessions closes open sessions whose MCP server process no
// longer exists. A server normally closes its sessions when its stdio
// connection ends; this covers servers that were killed or exited while the
// controller was unavailable. A live PID, even if reused by another process,
// keeps the session open. It returns the number of MCP instances closed.
func (s *Store) CloseOrphanedMCPSessions(alive func(pid int) bool) (int, error) {
	rows, err := s.q.ListOpenMCPInstanceSessions(context.Background())
	if err != nil {
		return 0, err
	}
	closed := 0
	for _, row := range rows {
		if alive(int(row.McpPid.Int64)) {
			continue
		}
		if err := s.CloseMCPInstanceSessions(row.McpInstanceID.String); err != nil {
			return closed, err
		}
		closed++
	}
	return closed, nil
}

func (s *Store) EndSession(id string, summary string) error {
	return s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.GetSessionPayload(context.Background(), id); err == sql.ErrNoRows {
			return nil
		} else if err != nil {
			return err
		}
		if err := q.EndSession(context.Background(), dbgen.EndSessionParams{
			Summary: sqlNullString(summary), ID: id,
		}); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) GetSession(id string) (*Session, error) {
	row, err := s.q.GetSession(context.Background(), id)
	if err != nil {
		return nil, err
	}
	sess := Session{
		ID: row.ID, Project: row.Project, Directory: row.Directory, StartedAt: row.StartedAt,
		EndedAt: nullablePtr(row.EndedAt), Summary: nullablePtr(row.Summary),
	}
	if row.ProvenanceID.Valid {
		if provenance, err := s.getProvenance(row.ProvenanceID.Int64); err == nil {
			sess.Provenance = provenance
		} else {
			return nil, err
		}
	}
	if err := s.loadTagsForSession(&sess); err != nil {
		return nil, err
	}
	return &sess, nil
}

// ObsCount returns the number of non-deleted observations for a given session.
func (s *Store) ObsCount(sessionID string) (int, error) {
	count, err := s.q.CountSessionObservations(context.Background(), sessionID)
	return int(count), err
}

// ObsCountForSession counts all non-deleted observations saved for the session's
// project on or after the session started.
func (s *Store) ObsCountForSession(sessionID string) (int, error) {
	count, err := s.q.CountObservationsForSessionProject(context.Background(), sessionID)
	return int(count), err
}

func (s *Store) RecentSessions(project string, limit int) ([]SessionSummary, error) {
	if limit <= 0 {
		limit = 5
	}
	return s.listSessions(project, limit)
}

func (s *Store) listSessions(project string, limit int) ([]SessionSummary, error) {
	rows, err := s.q.ListSessions(context.Background(), dbgen.ListSessionsParams{
		Project: project, ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	results := make([]SessionSummary, 0, len(rows))
	provenanceIDs := make([]sql.NullInt64, 0, len(rows))
	for _, row := range rows {
		results = append(results, SessionSummary{
			ID: row.ID, Project: row.Project, StartedAt: row.StartedAt,
			EndedAt: nullablePtr(row.EndedAt), Summary: nullablePtr(row.Summary),
			ObservationCount: int(row.ObservationCount),
		})
		provenanceIDs = append(provenanceIDs, row.ProvenanceID)
	}
	if err := s.attachSessionSummariesProvenance(results, provenanceIDs); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) SessionObservations(sessionID string, limit int) ([]Observation, error) {
	if limit <= 0 {
		limit = 200
	}

	rows, err := s.q.ListSessionObservations(context.Background(), dbgen.ListSessionObservationsParams{
		SessionID: sessionID, ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	results := make([]Observation, 0, len(rows))
	provenanceIDs := make([]sql.NullInt64, 0, len(rows))
	for _, row := range rows {
		results = append(results, observationFromSessionRow(row))
		provenanceIDs = append(provenanceIDs, row.ProvenanceID)
	}
	if err := s.attachObservationsProvenance(results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservations(results); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) Stats() (*Stats, error) {
	stats := &Stats{}
	ctx := context.Background()
	if value, err := s.q.CountSessions(ctx); err == nil {
		stats.TotalSessions = int(value)
	}
	if value, err := s.q.CountLiveObservations(ctx); err == nil {
		stats.TotalObservations = int(value)
	}
	if value, err := s.q.CountPrompts(ctx); err == nil {
		stats.TotalPrompts = int(value)
	}
	if projects, err := s.q.ListObservationProjects(ctx); err == nil {
		stats.Projects = append(stats.Projects, projects...)
	}
	return stats, nil
}

// FormatContext returns a formatted context string for agent consumption.
func (s *Store) FormatContext(project, scope string, tags ...string) (string, error) {
	return s.FormatContextOpts(project, scope, ContextOptions{Tags: tags})
}

// FormatContextOpts is like FormatContext but accepts full ContextOptions.
func (s *Store) FormatContextOpts(project, scope string, opts ContextOptions) (string, error) {
	sessions, err := s.RecentSessions(project, 5)
	if err != nil {
		return "", err
	}

	limit := opts.Limit
	if limit <= 0 || limit > s.cfg.MaxContextResults {
		limit = s.cfg.MaxContextResults
	}
	observations, err := s.recentObservations(project, scope, limit, opts)
	if err != nil {
		return "", err
	}

	prompts, err := s.RecentPrompts(project, 10)
	if err != nil {
		return "", err
	}

	if len(sessions) == 0 && len(observations) == 0 && len(prompts) == 0 {
		return "", nil
	}

	var b strings.Builder
	b.WriteString("## Memory from Previous Sessions\n\n")

	if len(sessions) > 0 {
		b.WriteString("### Recent Sessions\n")
		for _, sess := range sessions {
			summary := ""
			if sess.Summary != nil {
				summary = fmt.Sprintf(": %s", truncate(*sess.Summary, 200))
			}
			fmt.Fprintf(&b, "- **%s** (%s)%s [%d observations]\n",
				sess.Project, sess.StartedAt, summary, sess.ObservationCount)
		}
		b.WriteString("\n")
	}

	if len(prompts) > 0 {
		b.WriteString("### Recent User Prompts\n")
		for _, p := range prompts {
			fmt.Fprintf(&b, "- %s: %s\n", p.CreatedAt, truncate(p.Content, 200))
		}
		b.WriteString("\n")
	}

	if len(observations) > 0 {
		b.WriteString("### Recent Observations\n")
		for _, obs := range observations {
			fmt.Fprintf(&b, "- [%s] **%s**: %s\n",
				obs.Type, obs.Title, truncate(obs.Content, 300))
		}
		b.WriteString("\n")
	}

	return b.String(), nil
}

func (s *Store) createSessionTx(tx *sql.Tx, id, project, directory string, provenance ProvenanceInput) error {
	if strings.TrimSpace(project) == "" {
		return fmt.Errorf("project id must not be empty")
	}
	if strings.TrimSpace(directory) == "" {
		return fmt.Errorf("directory must not be empty: pass the project working directory")
	}
	if err := s.ensureProjectTx(tx, project); err != nil {
		return err
	}
	provenanceID, err := s.optionalProvenanceTx(tx, provenance)
	if err != nil {
		return err
	}
	return s.q.WithTx(tx).InsertSession(context.Background(), dbgen.InsertSessionParams{
		ID: id, Project: project, Directory: directory, ProvenanceID: provenanceID,
	})
}

func (s *Store) ensureExecutionSession(identity agents.Identity, directory string) (string, error) {
	var sessionID string
	err := s.withTx(func(tx *sql.Tx) error {
		var err error
		sessionID, err = s.ensureExecutionSessionTx(tx, identity, directory, false)
		return err
	})
	return sessionID, err
}

// A delayed start fact may confirm a historical session, but a live session
// resolution must reject closed sessions. Neither operation reopens a session.
func (s *Store) ensureExecutionSessionTx(tx *sql.Tx, identity agents.Identity, directory string, historical bool) (string, error) {
	q := s.q.WithTx(tx)
	if err := requireActiveExecution(context.Background(), q, identity.Project, identity.Execution); err != nil {
		return "", err
	}
	// An existing binding is authoritative, including bindings created by
	// MCP. Never create a second session or accept a stale foreign binding.
	boundID, err := q.GetExecutionSessionID(context.Background(), dbgen.GetExecutionSessionIDParams{
		Project: identity.Project, ExecutionKey: identity.Execution,
	})
	if err == nil {
		session, err := executionSessionPayload(q, identity.Project, boundID)
		if err != nil {
			return "", err
		}
		if session.EndedAt.Valid && !historical {
			return "", &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is already closed"}
		}
		return boundID, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}

	id := canonicalExecutionSessionID(identity.Execution)
	endedAt, err := q.GetExecutionSessionEndedAt(context.Background(), dbgen.GetExecutionSessionEndedAtParams{ID: id, Project: identity.Project})
	if err == sql.ErrNoRows {
		if err := s.createSessionTx(tx, id, identity.Project, directory, ProvenanceInput{}); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	} else if endedAt.Valid && !historical {
		return "", &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is already closed"}
	}
	if err := q.InsertExecutionSessionIfMissing(context.Background(), dbgen.InsertExecutionSessionIfMissingParams{
		Project: identity.Project, ExecutionKey: identity.Execution, SessionID: id,
	}); err != nil {
		return "", err
	}
	if _, err := executionSessionPayload(q, identity.Project, id); err != nil {
		return "", err
	}
	return id, nil
}

