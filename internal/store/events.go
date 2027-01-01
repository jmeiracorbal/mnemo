package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// executionSessionPayload checks persisted ownership and deletion state at the
// transaction boundary. Closed sessions may still receive delayed facts, but
// live session resolution requires an open session.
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
	key, identityFault := event.ResolveExecutionKey()
	if identityFault == nil {
		event.ExecutionKey = key
	}
	payload, payloadErr := event.DecodePayload()
	meta.operation = event.Type
	var fault *protocol.DeliveryFault
	if errors.As(payloadErr, &fault) && fault.Reason == protocol.ReasonUnsupportedEvent {
		meta.operation = "unknown"
	}
	meta.project = diagnosticToken(event.ProjectID)
	meta.execution = diagnosticToken(event.ExecutionKey)
	_, err := s.applyDelivery(ctx, meta, func(transactional *Store) (json.RawMessage, error) {
		if event.ID != identity.ID {
			return nil, &protocol.DeliveryFault{Class: protocol.DeliveryPermanent, Reason: protocol.ReasonIdentityMismatch,
				Cause: &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "event id does not match delivery id"}}
		}
		if identityFault != nil {
			return nil, identityFault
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
	owner, err := projectOwner(ctx, q, event.ProjectID)
	if err != nil {
		return err
	}
	pruned, err := q.ProjectPruned(ctx, owner)
	if err != nil {
		return err
	}
	if retired || pruned {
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
		_, err := s.ensureExecutionSessionTx(ctx, s.activeTx, domain.ExecutionIdentity{Project: event.ProjectID, Execution: event.ExecutionKey}, started.Directory, true)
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
		tool, err := protocol.RedactCaptureText(fact.Tool)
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
