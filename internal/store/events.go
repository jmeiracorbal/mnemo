package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// BindExecutionSession records the controller-owned session selected by an MCP
// runtime for one native adapter execution identity. The controller derives the
// opaque execution key itself so MCP clients never submit a hash. Rebinding is
// intentional: a new MCP runtime for the same execution supersedes the prior
// runtime's session.
func (s *Store) BindExecutionSession(project string, agent agents.Agent, nativeID, sessionID string) error {
	identity, err := agents.NewIdentity(agent, project, nativeID)
	// These inputs can never become valid by retrying. They are typed so the
	// durable command receives an outcome instead of being redelivered forever.
	if err != nil {
		return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: fmt.Sprintf("derive execution identity: %v", err)}
	}
	if strings.TrimSpace(sessionID) == "" {
		return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "session id must not be empty"}
	}
	return s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		if err := requireActiveExecution(context.Background(), q, project, identity.Execution); err != nil {
			return err
		}
		session, err := executionSessionPayload(q, project, sessionID)
		if err != nil {
			return err
		}
		if session.EndedAt.Valid {
			return &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is already closed"}
		}
		return q.BindExecutionSessionKey(context.Background(), dbgen.BindExecutionSessionKeyParams{
			Project: project, ExecutionKey: identity.Execution, SessionID: sessionID,
		})
	})
}

// executionSessionPayload checks persisted ownership and deletion state at the
// transaction boundary. Closed sessions may still receive delayed facts, but
// live session resolution and binding require an open session.
func executionSessionPayload(q *dbgen.Queries, project, sessionID string) (dbgen.GetSessionPayloadRow, error) {
	session, err := q.GetSessionPayload(context.Background(), sessionID)
	if err == sql.ErrNoRows {
		return session, &protocol.Error{Code: protocol.CodeNotFound, Message: "execution session not found"}
	}
	if err != nil {
		return session, fmt.Errorf("resolve execution session: %w", err)
	}
	if session.Project != project {
		return session, &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "execution session belongs to another project"}
	}
	if session.IsDeleted != 0 {
		return session, &protocol.Error{Code: protocol.CodeNotFound, Message: "execution session is deleted"}
	}
	return session, nil
}

// ApplyDurableEvent applies one typed broker event and its idempotency marker in
// the same SQLite transaction. It is intentionally only called by the event
// controller; hooks and publishers never open the store.
func (s *Store) ApplyDurableEvent(event events.DurableEvent) error {
	if strings.TrimSpace(event.ID) == "" || strings.TrimSpace(event.Type) == "" {
		return fmt.Errorf("event id and type must not be empty")
	}
	if strings.TrimSpace(event.Project) == "" || strings.TrimSpace(event.ExecutionKey) == "" {
		return fmt.Errorf("event project and execution key must not be empty")
	}

	return s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		retired, err := q.ExecutionRetired(context.Background(), dbgen.ExecutionRetiredParams{
			Project: event.Project, ExecutionKey: event.ExecutionKey,
		})
		if err != nil {
			return err
		}
		if retired {
			// A user-authorized retirement is a durable domain outcome.
			// Record the discard before acknowledging the delivery, without
			// resurrecting the project or altering prior processed outcomes.
			_, err := q.InsertDiscardedEvent(context.Background(), dbgen.InsertDiscardedEventParams{
				ID: event.ID, EventType: event.Type, Project: event.Project, ExecutionKey: event.ExecutionKey,
			})
			return err
		}
		if err := q.EnsureExecutionProject(context.Background(), event.Project); err != nil {
			return err
		}
		changed, err := q.InsertProcessedEvent(context.Background(), dbgen.InsertProcessedEventParams{
			ID: event.ID, EventType: event.Type, Project: event.Project, ExecutionKey: event.ExecutionKey,
		})
		if err != nil {
			return err
		}
		if changed == 0 {
			return nil
		}

		if event.Type == events.EventExecutionStarted {
			var payload struct {
				Directory string `json:"directory"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil || strings.TrimSpace(payload.Directory) == "" {
				return fmt.Errorf("%s payload requires directory", event.Type)
			}
			_, err := s.ensureExecutionSessionTx(tx, agents.Identity{Project: event.Project, Execution: event.ExecutionKey}, payload.Directory, true)
			return err
		}
		if err := requireActiveExecutionProject(context.Background(), q, event.Project); err != nil {
			return err
		}
		sessionID, err := q.GetExecutionSessionID(context.Background(), dbgen.GetExecutionSessionIDParams{
			Project: event.Project, ExecutionKey: event.ExecutionKey,
		})
		if err != nil {
			return fmt.Errorf("resolve event session: %w", err)
		}
		if _, err := executionSessionPayload(q, event.Project, sessionID); err != nil {
			return err
		}
		switch event.Type {
		case events.EventExecutionClosed:
			return q.EndSession(context.Background(), dbgen.EndSessionParams{ID: sessionID})
		case events.EventSessionCompacted:
			if !json.Valid(event.Payload) {
				return fmt.Errorf("invalid %s payload", event.Type)
			}
			return q.TouchSessionCompact(context.Background(), sessionID)
		case events.EventAgentToolResult:
			var payload struct {
				Tool string `json:"tool"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode %s payload: %w", event.Type, err)
			}
			if strings.TrimSpace(payload.Tool) == "" {
				return fmt.Errorf("%s payload requires tool", event.Type)
			}
			_, err := q.InsertObservation(context.Background(), dbgen.InsertObservationParams{
				SyncID: sqlNullString(newSyncID("event")), SessionID: sessionID,
				Type: "tool_use", Title: "Tool used: " + payload.Tool,
				Content: string(event.Payload), Scope: "project",
				NormalizedHash: sqlNullString(hashNormalized(string(event.Payload))),
			})
			return err
		case events.EventWorkspaceFileChanged:
			var payload struct {
				Path   string `json:"path"`
				Action string `json:"action"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode %s payload: %w", event.Type, err)
			}
			if strings.TrimSpace(payload.Path) == "" || strings.TrimSpace(payload.Action) == "" {
				return fmt.Errorf("%s payload requires path and action", event.Type)
			}
			_, err := q.InsertObservation(context.Background(), dbgen.InsertObservationParams{
				SyncID: sqlNullString(newSyncID("event")), SessionID: sessionID,
				Type: "file_change", Title: "File " + payload.Action + ": " + payload.Path,
				Content: string(event.Payload), Scope: "project",
				NormalizedHash: sqlNullString(hashNormalized(string(event.Payload))),
			})
			return err
		case events.EventGitCommitCreated:
			var payload struct {
				Hash    string `json:"hash"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode %s payload: %w", event.Type, err)
			}
			if strings.TrimSpace(payload.Hash) == "" || strings.TrimSpace(payload.Message) == "" {
				return fmt.Errorf("%s payload requires hash and message", event.Type)
			}
			_, err := q.InsertObservation(context.Background(), dbgen.InsertObservationParams{
				SyncID: sqlNullString(newSyncID("event")), SessionID: sessionID,
				Type: "decision", Title: "Git commit: " + payload.Hash,
				Content: payload.Message, Scope: "project",
				NormalizedHash: sqlNullString(hashNormalized(payload.Message)),
			})
			return err
		default:
			return fmt.Errorf("unsupported durable event type %q", event.Type)
		}
	})
}
