package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/google/uuid"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// standaloneSessionID identifies the controller-owned session for standalone callers.
func standaloneSessionID(project string) string {
	return "mnemo-protocol-" + project
}

// ResolveMCPInstanceSession returns this MCP instance's open session for a
// project, creating it on the first write. The opaque instance ID is generated
// by the MCP server at startup; mcpPID is never used for identity or lookup,
// only by the controller's session lifecycle contract for orphan detection.
func (s *Store) ResolveMCPInstanceSession(ctx context.Context, project, directory, instanceID string, mcpPID int) (string, error) {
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
	err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		owner, err := projectOwner(ctx, q, project)
		if err != nil {
			return err
		}
		if err := requireActiveExecutionProject(ctx, q, project); err != nil {
			return err
		}
		id, err := q.GetOpenSessionByMCPInstance(ctx, dbgen.GetOpenSessionByMCPInstanceParams{
			Project: owner, McpInstanceID: sql.NullString{String: instanceID, Valid: true},
		})
		if err == nil {
			sessionID = id
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if err := s.ensureProjectTx(ctx, tx, project); err != nil {
			return err
		}

		sessionID, err = insertMCPInstanceSession(ctx, q, owner, directory, instanceID, mcpPID)
		return err
	})
	if err != nil {
		return "", err
	}
	return sessionID, nil
}

// insertMCPInstanceSession creates a transport-owned session. The caller
// decides its domain identity and performs any binding in the same transaction.
func insertMCPInstanceSession(ctx context.Context, q *dbgen.Queries, project, directory, instanceID string, pid int) (string, error) {
	id := "mcp-" + uuid.NewString()
	err := q.InsertMCPInstanceSession(ctx, dbgen.InsertMCPInstanceSessionParams{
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
func (s *Store) resolveMCPExecutionSession(ctx context.Context, identity domain.ExecutionIdentity, directory, instanceID string, pid int) (string, error) {
	var sessionID string
	err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		if err := requireActiveExecution(ctx, q, identity.Project, identity.Execution); err != nil {
			return err
		}
		id, err := q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
			Project: identity.Project, ExecutionKey: identity.Execution,
		})
		if err == sql.ErrNoRows {
			id, err = s.ensureExecutionSessionTx(ctx, tx, identity, directory, false)
		}
		if err != nil {
			return err
		}
		session, err := executionSessionPayload(ctx, q, identity.Project, id)
		if err != nil {
			return err
		}
		if session.EndedAt.Valid {
			if !session.McpInstanceID.Valid || session.McpInstanceID.String == instanceID {
				return &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is already closed"}
			}
			// This is an explicit new transport lifetime, not a guessed
			// execution identity. Preserve the prior closed session.
			id, err = insertMCPInstanceSession(ctx, q, session.Project, directory, instanceID, pid)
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

// closeMCPInstanceSessions is the single transport-owned session closure.
// Guarded closure affects only observed sessions still owned by the instance
// and PID. Normal transport closure affects all open sessions of the instance.
func (s *Store) closeMCPInstanceSessions(ctx context.Context, requestID string, input protocol.SessionCloseInput) error {
	if err := input.Validate(); err != nil {
		return err
	}
	params := dbgen.CloseMCPInstanceSessionsParams{
		McpInstanceID: sql.NullString{String: input.InstanceID, Valid: true},
	}
	if input.ExpectedPID != nil {
		expectedID, err := domain.OrphanCloseRequestID(input.InstanceID, int64(*input.ExpectedPID), input.ObservedTokens)
		if err != nil {
			return err
		}
		if requestID != expectedID {
			return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "request_id does not match observed MCP sessions"}
		}
		params.ExpectedPid = sql.NullInt64{Int64: int64(*input.ExpectedPID), Valid: true}
	}
	return s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		if input.ExpectedPID == nil {
			return q.CloseMCPInstanceSessions(ctx, params)
		}
		rows, err := tx.queries().ListOpenMCPInstanceSessions(ctx)
		if err != nil {
			return err
		}
		observed := make(map[string]bool, len(input.ObservedTokens))
		for _, token := range input.ObservedTokens {
			observed[token] = true
		}
		for _, row := range rows {
			if row.McpInstanceID.String != input.InstanceID || row.McpPid.Int64 != int64(*input.ExpectedPID) {
				continue
			}
			token, err := domain.OrphanSessionToken(row.McpInstanceID.String, row.McpPid.Int64, row.ID)
			if err != nil {
				return err
			}
			if !observed[token] {
				continue
			}
			params.ExpectedSessionID = sql.NullString{String: row.ID, Valid: true}
			if err := q.CloseMCPInstanceSessions(ctx, params); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) EndSession(ctx context.Context, id string, summary string) error {
	return s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		if _, err := q.GetSessionPayload(ctx, id); err == sql.ErrNoRows {
			return nil
		} else if err != nil {
			return err
		}
		if err := q.EndSession(ctx, dbgen.EndSessionParams{
			Summary: sqlNullString(summary), ID: id,
		}); err != nil {
			return err
		}
		return nil
	})
}

// listOpenMCPInstances projects existing transport ownership into the public
// read contract. The caller evaluates process liveness outside persistence.
func (s *readStore) listOpenMCPInstances(ctx context.Context) ([]protocol.MCPInstance, error) {
	rows, err := s.q.ListOpenMCPInstanceSessions(ctx)
	if err != nil {
		return nil, err
	}
	instances := make([]protocol.MCPInstance, 0)
	// SQL orders ownership pairs and session IDs, keeping the token sequence
	// and durable request identity stable across repeated observations.
	for i := 0; i < len(rows); {
		row := rows[i]
		var tokens []string
		j := i
		for j < len(rows) && rows[j].McpInstanceID == row.McpInstanceID && rows[j].McpPid == row.McpPid {
			token, err := domain.OrphanSessionToken(rows[j].McpInstanceID.String, rows[j].McpPid.Int64, rows[j].ID)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token)
			j++
		}
		requestID, err := domain.OrphanCloseRequestID(row.McpInstanceID.String, row.McpPid.Int64, tokens)
		if err != nil {
			return nil, err
		}
		instances = append(instances, protocol.MCPInstance{
			InstanceID:     row.McpInstanceID.String,
			PID:            int(row.McpPid.Int64),
			CloseRequestID: requestID,
			ObservedTokens: tokens,
		})
		i = j
	}
	return instances, nil
}

func (s *readStore) GetSession(ctx context.Context, id string) (*Session, error) {
	row, err := s.q.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	sess := Session{
		ID: row.ID, Project: row.Project, Directory: row.Directory, StartedAt: row.StartedAt,
		EndedAt: nullablePtr(row.EndedAt), Summary: nullablePtr(row.Summary),
	}
	if row.ProvenanceID.Valid {
		if provenance, err := readProvenance(ctx, s.q, row.ProvenanceID.Int64); err == nil {
			sess.Provenance = provenance
		} else {
			return nil, err
		}
	}
	if err := s.loadTagsForSession(ctx, &sess); err != nil {
		return nil, err
	}
	return &sess, nil
}

// ObsCount returns the number of non-deleted observations for a given session.
func (s *readStore) ObsCount(ctx context.Context, sessionID string) (int, error) {
	count, err := s.q.CountSessionObservations(ctx, sessionID)
	return int(count), err
}

// ObsCountForSession counts all non-deleted observations saved for the session's
// project on or after the session started.
func (s *readStore) ObsCountForSession(ctx context.Context, sessionID string) (int, error) {
	count, err := s.q.CountObservationsForSessionProject(ctx, sessionID)
	return int(count), err
}

func (s *readStore) RecentSessions(ctx context.Context, project string, limit int) ([]SessionSummary, error) {
	if limit <= 0 {
		limit = 5
	}
	return s.listSessions(ctx, project, limit)
}

func (s *readStore) listSessions(ctx context.Context, project string, limit int) ([]SessionSummary, error) {
	rows, err := s.q.ListSessions(ctx, dbgen.ListSessionsParams{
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
	if err := s.attachSessionSummariesProvenance(ctx, results, provenanceIDs); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *readStore) Stats(ctx context.Context) (*Stats, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessions, err := s.q.CountSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("stats: count sessions: %w", err)
	}
	observations, err := s.q.CountLiveObservations(ctx)
	if err != nil {
		return nil, fmt.Errorf("stats: count observations: %w", err)
	}
	prompts, err := s.q.CountPrompts(ctx)
	if err != nil {
		return nil, fmt.Errorf("stats: count prompts: %w", err)
	}
	projects, err := s.q.ListObservationProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("stats: list projects: %w", err)
	}
	return &Stats{
		TotalSessions:     int(sessions),
		TotalObservations: int(observations),
		TotalPrompts:      int(prompts),
		Projects:          projects,
	}, nil
}

// FormatContext formats memory for agent consumption using explicit context options.
func (s *readStore) FormatContext(ctx context.Context, project, scope string, opts ContextOptions) (string, error) {
	sessions, err := s.RecentSessions(ctx, project, 5)
	if err != nil {
		return "", err
	}

	limit := opts.Limit
	if limit <= 0 || limit > s.cfg.MaxContextResults {
		limit = s.cfg.MaxContextResults
	}
	observations, err := s.recentObservations(ctx, project, scope, limit, opts)
	if err != nil {
		return "", err
	}

	prompts, err := s.RecentPrompts(ctx, project, 10)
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

func (s *Store) createSessionTx(ctx context.Context, tx WriteTransaction, id, project, directory string, provenance ProvenanceInput) error {
	if strings.TrimSpace(project) == "" {
		return fmt.Errorf("project id must not be empty")
	}
	if strings.TrimSpace(directory) == "" {
		return fmt.Errorf("directory must not be empty: pass the project working directory")
	}
	if err := s.ensureProjectTx(ctx, tx, project); err != nil {
		return err
	}
	owner, err := projectOwner(ctx, tx.writeQueries(), project)
	if err != nil {
		return err
	}
	provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenance)
	if err != nil {
		return err
	}
	return tx.writeQueries().InsertSession(ctx, dbgen.InsertSessionParams{
		ID: id, Project: owner, Directory: directory, ProvenanceID: provenanceID,
	})
}

func (s *Store) ensureExecutionSession(ctx context.Context, identity domain.ExecutionIdentity, directory string) (string, error) {
	var sessionID string
	err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		var err error
		sessionID, err = s.ensureExecutionSessionTx(ctx, tx, identity, directory, false)
		return err
	})
	return sessionID, err
}

// A delayed start fact may confirm a historical session, but a live session
// resolution must reject closed sessions. Neither operation reopens a session.
func (s *Store) ensureExecutionSessionTx(ctx context.Context, tx WriteTransaction, identity domain.ExecutionIdentity, directory string, historical bool) (string, error) {
	q := tx.writeQueries()
	if err := requireActiveExecution(ctx, q, identity.Project, identity.Execution); err != nil {
		return "", err
	}
	// An existing binding is authoritative, including bindings created by
	// MCP. Never create a second session or accept a stale foreign binding.
	boundID, err := q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
		Project: identity.Project, ExecutionKey: identity.Execution,
	})
	if err == nil {
		session, err := executionSessionPayload(ctx, q, identity.Project, boundID)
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

	owner, err := projectOwner(ctx, q, identity.Project)
	if err != nil {
		return "", err
	}
	id := canonicalExecutionSessionID(identity.Execution)
	endedAt, err := q.GetExecutionSessionEndedAt(ctx, dbgen.GetExecutionSessionEndedAtParams{ID: id, Project: owner})
	if err == sql.ErrNoRows {
		if err := s.createSessionTx(ctx, tx, id, identity.Project, directory, ProvenanceInput{}); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	} else if endedAt.Valid && !historical {
		return "", &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is already closed"}
	}
	if err := q.InsertExecutionSessionIfMissing(ctx, dbgen.InsertExecutionSessionIfMissingParams{
		Project: identity.Project, ExecutionKey: identity.Execution, SessionID: id,
	}); err != nil {
		return "", err
	}
	if _, err := executionSessionPayload(ctx, q, identity.Project, id); err != nil {
		return "", err
	}
	return id, nil
}

