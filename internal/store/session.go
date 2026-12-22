package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
)

// ResolveMCPInstanceSession returns this MCP instance's open session for a
// project, creating it on the first write. The opaque instance ID is generated
// by the MCP server at startup; mcpPID is never used for identity or lookup,
// only by CloseOrphanedMCPSessions to detect a server that already exited.
func (s *Store) ResolveMCPInstanceSession(project, directory, instanceID string, mcpPID int) (string, error) {
	return s.ResolveMCPInstanceSessionContext(context.Background(), project, directory, instanceID, mcpPID)
}

func (s *Store) ResolveMCPInstanceSessionContext(ctx context.Context, project, directory, instanceID string, mcpPID int) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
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
	err := s.withTxContext(ctx, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		id, err := q.GetOpenSessionByMCPInstance(ctx, dbgen.GetOpenSessionByMCPInstanceParams{
			Project: project, McpInstanceID: sql.NullString{String: instanceID, Valid: true},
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

		sessionID = "mcp-" + uuid.NewString()
		return q.InsertMCPInstanceSession(ctx, dbgen.InsertMCPInstanceSessionParams{
			ID: sessionID, Project: project, Directory: directory,
			McpPid: sql.NullInt64{Int64: int64(mcpPID), Valid: true}, McpInstanceID: sql.NullString{String: instanceID, Valid: true},
		})
	})
	if err != nil {
		return "", err
	}
	return sessionID, nil
}

// CloseMCPInstanceSessions closes every still-open session owned by an MCP
// instance when its stdio connection terminates.
func (s *Store) CloseMCPInstanceSessions(instanceID string) error {
	return s.CloseMCPInstanceSessionsContext(context.Background(), instanceID)
}

func (s *Store) CloseMCPInstanceSessionsContext(ctx context.Context, instanceID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(instanceID) == "" {
		return fmt.Errorf("MCP instance id must not be empty")
	}
	return s.withTxContext(ctx, func(tx *sql.Tx) error {
		return s.q.WithTx(tx).CloseMCPInstanceSessions(ctx, sql.NullString{String: instanceID, Valid: true})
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
	return s.GetSessionContext(context.Background(), id)
}

func (s *Store) GetSessionContext(ctx context.Context, id string) (*Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	row, err := s.q.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	sess := Session{
		ID: row.ID, Project: row.Project, Directory: row.Directory, StartedAt: row.StartedAt,
		EndedAt: nullablePtr(row.EndedAt), Summary: nullablePtr(row.Summary),
	}
	if row.ProvenanceID.Valid {
		if provenance, err := s.getProvenance(ctx, row.ProvenanceID.Int64); err == nil {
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
func (s *Store) ObsCount(sessionID string) (int, error) {
	return s.ObsCountContext(context.Background(), sessionID)
}

func (s *Store) ObsCountContext(ctx context.Context, sessionID string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	count, err := s.q.CountSessionObservations(ctx, sessionID)
	return int(count), err
}

// ObsCountForSession counts all non-deleted observations saved for the session's
// project on or after the session started.
func (s *Store) ObsCountForSession(sessionID string) (int, error) {
	return s.ObsCountForSessionContext(context.Background(), sessionID)
}

func (s *Store) ObsCountForSessionContext(ctx context.Context, sessionID string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	count, err := s.q.CountObservationsForSessionProject(ctx, sessionID)
	return int(count), err
}

func (s *Store) RecentSessions(project string, limit int) ([]SessionSummary, error) {
	return s.RecentSessionsContext(context.Background(), project, limit)
}

func (s *Store) RecentSessionsContext(ctx context.Context, project string, limit int) ([]SessionSummary, error) {
	if limit <= 0 {
		limit = 5
	}
	return s.listSessions(ctx, project, limit)
}

func (s *Store) listSessions(ctx context.Context, project string, limit int) ([]SessionSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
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

func (s *Store) SessionObservations(sessionID string, limit int) ([]Observation, error) {
	if limit <= 0 {
		limit = 200
	}

	ctx := context.Background()
	rows, err := s.q.ListSessionObservations(ctx, dbgen.ListSessionObservationsParams{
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
	if err := s.attachObservationsProvenance(ctx, results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservations(ctx, results); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) Stats() (*Stats, error) {
	return s.StatsContext(context.Background())
}

func (s *Store) StatsContext(ctx context.Context) (*Stats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stats := &Stats{}
	if value, err := s.q.CountSessions(ctx); err == nil {
		stats.TotalSessions = int(value)
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if value, err := s.q.CountLiveObservations(ctx); err == nil {
		stats.TotalObservations = int(value)
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if value, err := s.q.CountPrompts(ctx); err == nil {
		stats.TotalPrompts = int(value)
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if projects, err := s.q.ListObservationProjects(ctx); err == nil {
		stats.Projects = append(stats.Projects, projects...)
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return stats, nil
}

// FormatContext returns a formatted context string for agent consumption.
func (s *Store) FormatContext(project, scope string, tags ...string) (string, error) {
	return s.FormatContextOptsContext(context.Background(), project, scope, ContextOptions{Tags: tags})
}

// FormatContextOpts is like FormatContext but accepts full ContextOptions.
func (s *Store) FormatContextOpts(project, scope string, opts ContextOptions) (string, error) {
	return s.FormatContextOptsContext(context.Background(), project, scope, opts)
}

// FormatContextOptsContext builds formatted memory context using ctx.
func (s *Store) FormatContextOptsContext(ctx context.Context, project, scope string, opts ContextOptions) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sessions, err := s.RecentSessionsContext(ctx, project, 5)
	if err != nil {
		return "", err
	}

	observations, err := s.recentObservations(ctx, project, scope, s.cfg.MaxContextResults, opts)
	if err != nil {
		return "", err
	}

	prompts, err := s.RecentPromptsContext(ctx, project, 10)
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

func (s *Store) createSessionTx(ctx context.Context, tx *sql.Tx, id, project, directory string, provenance ProvenanceInput) error {
	if strings.TrimSpace(project) == "" {
		return fmt.Errorf("project id must not be empty")
	}
	if strings.TrimSpace(directory) == "" {
		return fmt.Errorf("directory must not be empty: pass the project working directory")
	}
	if err := s.ensureProjectTx(ctx, tx, project); err != nil {
		return err
	}
	provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenance)
	if err != nil {
		return err
	}
	return s.q.WithTx(tx).InsertSession(ctx, dbgen.InsertSessionParams{
		ID: id, Project: project, Directory: directory, ProvenanceID: provenanceID,
	})
}

func (s *Store) ensureExecutionSession(ctx context.Context, identity agents.Identity, directory string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var sessionID string
	err := s.withTxContext(ctx, func(tx *sql.Tx) error {
		var err error
		sessionID, err = s.ensureExecutionSessionTx(ctx, tx, identity, directory)
		return err
	})
	return sessionID, err
}

func (s *Store) ensureExecutionSessionTx(ctx context.Context, tx *sql.Tx, identity agents.Identity, directory string) (string, error) {
	q := s.q.WithTx(tx)
	id := "execution-" + identity.Execution
	endedAt, err := q.GetExecutionSessionEndedAt(ctx, dbgen.GetExecutionSessionEndedAtParams{ID: id, Project: identity.Project})
	if err == sql.ErrNoRows {
		if err := s.ensureProjectTx(ctx, tx, identity.Project); err != nil {
			return "", err
		}
		if err := s.createSessionTx(ctx, tx, id, identity.Project, directory, ProvenanceInput{}); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	} else if endedAt.Valid {
		return "", fmt.Errorf("execution is already closed")
	}
	if err := q.InsertExecutionSessionIfMissing(ctx, dbgen.InsertExecutionSessionIfMissingParams{
		Project: identity.Project, ExecutionKey: identity.Execution, SessionID: id,
	}); err != nil {
		return "", err
	}
	if _, err := q.GetSessionPayload(ctx, id); err != nil {
		return "", err
	}
	return id, nil
}

