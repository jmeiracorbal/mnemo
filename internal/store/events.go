package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// BindExecutionSession records the controller-owned session selected by an MCP
// runtime for one native adapter execution identity. The controller derives the
// opaque execution key itself so MCP clients never submit a hash. Rebinding is
// intentional: a new MCP runtime for the same execution supersedes the prior
// runtime's session.
func (s *Store) BindExecutionSession(ctx context.Context, project string, agent agents.Agent, nativeID, sessionID string) error {
	identity, err := agents.NewIdentity(agent, project, nativeID)
	// These inputs can never become valid by retrying. They are typed so the
	// durable command receives an outcome instead of being redelivered forever.
	if err != nil {
		return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: fmt.Sprintf("derive execution identity: %v", err)}
	}
	if strings.TrimSpace(sessionID) == "" {
		return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "session id must not be empty"}
	}
	return s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		if err := requireActiveExecution(ctx, q, project, identity.Execution); err != nil {
			return err
		}
		session, err := executionSessionPayload(ctx, q, project, sessionID)
		if err != nil {
			return err
		}
		if session.EndedAt.Valid {
			return &protocol.Error{Code: protocol.CodeConflict, Message: "execution session is already closed"}
		}
		return q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
			Project: project, ExecutionKey: identity.Execution, SessionID: sessionID,
		})
	})
}

// executionSessionPayload checks persisted ownership and deletion state at the
// transaction boundary. Closed sessions may still receive delayed facts, but
// live session resolution and binding require an open session.
func executionSessionPayload(ctx context.Context, q readQueries, project, sessionID string) (dbgen.GetSessionPayloadRow, error) {
	session, err := q.GetSessionPayload(ctx, sessionID)
	if err == sql.ErrNoRows {
		return session, &protocol.Error{Code: protocol.CodeNotFound, Message: "execution session not found"}
	}
	if err != nil {
		return session, fmt.Errorf("resolve execution session: %w", err)
	}
	owner, err := projectOwner(ctx, q, project)
	if err != nil {
		return session, err
	}
	if session.Project != owner {
		return session, &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "execution session belongs to another project"}
	}
	if session.IsDeleted != 0 {
		return session, &protocol.Error{Code: protocol.CodeNotFound, Message: "execution session is deleted"}
	}
	return session, nil
}

// ApplyDurableEvent commits a Mnemo event or its explicit rejection. The
// transport observes a retryable error only when the fact is still pending.
func (s *Store) ApplyDurableEvent(ctx context.Context, identity protocol.DeliveryIdentity, event protocol.Event) error {
	meta := newDeliveryMetadata(protocol.DeliveryEvent, identity)
	payload, payloadErr := event.DecodePayload()
	meta.operation = event.Type
	var fault *protocol.DeliveryFault
	if errors.As(payloadErr, &fault) && fault.Reason == protocol.ReasonUnsupportedEvent {
		meta.operation = "unknown"
	}
	meta.project = diagnosticToken(event.ProjectID)
	meta.execution = diagnosticToken(event.ExecutionKey)
	_, err := s.applyDelivery(ctx, meta, func(transactional *Store) (json.RawMessage, error) {
		if err := event.Validate(); err != nil || event.ID != identity.ID || strings.TrimSpace(event.ExecutionKey) == "" {
			return nil, &protocol.DeliveryFault{Class: protocol.DeliveryPermanent, Reason: protocol.ReasonInvalidEvent,
				Cause: &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "invalid canonical event"}}
		}
		if payloadErr != nil {
			return nil, payloadErr
		}
		return nil, transactional.applyEvent(ctx, event, payload)
	})
	return err
}

func (s *Store) applyEvent(ctx context.Context, event protocol.Event, payload any) error {
	q := s.q
	retired, err := q.ExecutionRetired(ctx, dbgen.ExecutionRetiredParams{
		Project: event.ProjectID, ExecutionKey: event.ExecutionKey,
	})
	if err != nil {
		return err
	}
	if retired {
		// Retirement is a separate, user-authorized domain outcome. Preserve
		// the historical applied/discarded marker and never resurrect a project.
		_, err := q.InsertDiscardedEvent(ctx, dbgen.InsertDiscardedEventParams{
			ID: event.ID, EventType: event.Type, Project: event.ProjectID, ExecutionKey: event.ExecutionKey,
		})
		return err
	}
	if err := q.EnsureProject(ctx, dbgen.EnsureProjectParams{ID: event.ProjectID, Name: event.ProjectID}); err != nil {
		return err
	}
	changed, err := q.InsertProcessedEvent(ctx, dbgen.InsertProcessedEventParams{
		ID: event.ID, EventType: event.Type, Project: event.ProjectID, ExecutionKey: event.ExecutionKey,
	})
	if err != nil {
		return err
	}
	if changed == 0 {
		return nil
	}
	if err := requireActiveExecutionProject(ctx, q, event.ProjectID); err != nil {
		var coded *protocol.Error
		if errors.As(err, &coded) && coded.Code == protocol.CodeConflict {
			return &protocol.DeliveryFault{Class: protocol.DeliveryDependency, Reason: protocol.ReasonInactiveProject, Cause: err}
		}
		return err
	}
	if started, ok := payload.(protocol.ExecutionStartedPayload); ok {
		_, err := s.ensureExecutionSessionTx(ctx, s.activeTx, agents.Identity{Project: event.ProjectID, Execution: event.ExecutionKey}, started.Directory, true)
		return executionDeliveryError(err)
	}
	sessionID, err := q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
		Project: event.ProjectID, ExecutionKey: event.ExecutionKey,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return &protocol.DeliveryFault{Class: protocol.DeliveryDependency, Reason: protocol.ReasonMissingExecution,
			Cause: &protocol.Error{Code: protocol.CodeNotFound, Message: "execution binding not found"}}
	}
	if err != nil {
		return err
	}
	session, err := executionSessionPayload(ctx, q, event.ProjectID, sessionID)
	if err != nil {
		return executionDeliveryError(err)
	}
	// Each event is a distinct execution fact. Strict creation bypasses
	// content deduplication; processed_events remains the replay authority.
	p := AddObservationParams{
		SessionID: sessionID, Project: session.Project, Scope: "project",
		Strict: true, WriteMode: protocol.WriteCapture,
		Provenance: ProvenanceInput{AgentID: event.AgentID, SourceKindID: SourceDurableEvent},
	}
	switch event.Type {
	case protocol.EventExecutionClosed:
		return q.EndSession(ctx, dbgen.EndSessionParams{ID: sessionID})
	case protocol.EventSessionCompacted:
		return q.TouchSessionCompact(ctx, sessionID)
	case protocol.EventAgentToolResult:
		fact := payload.(protocol.AgentToolResultPayload)
		p.Type, p.Title = "tool_use", "Tool used: "+fact.Tool
		tool, err := redactCaptureText(fact.Tool)
		if err != nil {
			return eventObservationError(err)
		}
		p.Provenance.ToolID = tool
	case protocol.EventWorkspaceFileChanged:
		fact := payload.(protocol.WorkspaceFileChangedPayload)
		p.Type, p.Title = "file_change", "File "+fact.Action+": "+fact.Path
	case protocol.EventGitCommitCreated:
		fact := payload.(protocol.GitCommitCreatedPayload)
		p.Type, p.Title, p.Content = "decision", "Git commit: "+fact.Hash, fact.Message
	default:
		return fmt.Errorf("validated event has no domain handler")
	}
	if event.Type != protocol.EventGitCommitCreated {
		p.Content, p.ContentFormat = string(event.Payload), protocol.ContentJSON
	}
	_, _, err = s.addObservationTx(ctx, s.activeTx, p, preserveDistinct)
	return eventObservationError(err)
}

// Invalid observation content is a permanent domain rejection, while
// association errors and infrastructure failures retain the original delivery.
func eventObservationError(err error) error {
	var coded *protocol.Error
	if errors.As(err, &coded) {
		switch coded.Code {
		case protocol.CodePrivacyRestricted, protocol.CodeInvalidContent, protocol.CodeContentTooLarge, protocol.CodeInvalidRequest:
			return &protocol.DeliveryFault{Class: protocol.DeliveryPermanent, Reason: protocol.ReasonInvalidObservation, Cause: err}
		}
	}
	return executionDeliveryError(err)
}

// Invalid persisted associations are repairable dependencies, not rejected
// domain facts. The existing execution binding repair remains authoritative.
func executionDeliveryError(err error) error {
	var coded *protocol.Error
	if errors.As(err, &coded) && (coded.Code == protocol.CodeNotFound || coded.Code == protocol.CodeProjectMismatch) {
		return &protocol.DeliveryFault{Class: protocol.DeliveryDependency, Reason: protocol.ReasonInvalidExecution, Cause: err}
	}
	return err
}
