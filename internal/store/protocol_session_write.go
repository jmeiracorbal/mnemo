package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// protocolResolveSession is the sole controller resolution path for typed
// commands. On a transactional store every mutation shares the active write
// transaction and its command savepoint.
func (s *Store) protocolResolveSession(ctx context.Context, input protocol.SessionResolveInput) (string, error) {
	if err := input.Validate(); err != nil {
		return "", err
	}
	if input.AgentID != "" {
		identity, err := domain.NewExecutionIdentity(input.AgentID, input.ProjectID, input.NativeID)
		if err != nil {
			return "", &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "invalid native execution identity"}
		}
		if input.InstanceID != "" {
			return s.resolveMCPExecutionSession(ctx, identity, input.Directory, input.InstanceID, input.PID)
		}
		return s.ensureExecutionSession(ctx, identity, input.Directory)
	}
	return s.ResolveMCPInstanceSession(ctx, input.ProjectID, input.Directory, input.InstanceID, input.PID)
}

// protocolSessionWrite runs only after ApplyCommand has reserved the durable
// request identity. Resolution, ownership and the existing write operation
// share that command's savepoint; a failure rolls all domain effects back.
func (s *Store) protocolSessionWrite(ctx context.Context, input protocol.SessionWriteInput) (protocol.SessionWriteOutput, error) {
	var result protocol.SessionWriteOutput
	if s.activeTx == nil {
		return result, fmt.Errorf("session.write requires an active durable command transaction")
	}
	if err := input.Validate(); err != nil {
		return result, err
	}
	id, err := s.protocolResolveSession(ctx, input.Session)
	if err != nil {
		return result, err
	}
	switch {
	case input.Observation != nil:
		write := *input.Observation
		write.SessionID = id
		ref, err := s.protocolCreateObservation(ctx, write)
		if err != nil {
			return result, err
		}
		result.Observation = &protocol.ObservationCreateOutput{Ref: ref}
	case input.Prompt != nil:
		write := *input.Prompt
		write.SessionID = id
		created, err := s.protocolCreatePrompt(ctx, write)
		if err != nil {
			return result, err
		}
		result.Prompt = &created
	case input.Passive != nil:
		write := *input.Passive
		write.SessionID = id
		captured, err := s.protocolCapturePassive(ctx, write)
		if err != nil {
			return result, err
		}
		result.Passive = &captured
	}
	return result, nil
}

func (s *Store) protocolCreatePrompt(ctx context.Context, input protocol.PromptCreateInput) (protocol.PromptCreateOutput, error) {
	var result protocol.PromptCreateOutput
	if input.ProjectID == "" || input.SessionID == "" || input.Content == "" {
		return result, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "project_id, session_id and content are required"}
	}
	owner, err := s.protocolSessionProject(ctx, input.ProjectID, input.SessionID, "prompt")
	if err != nil {
		return result, err
	}
	if _, err := s.AddPrompt(ctx, AddPromptParams{
		SessionID: input.SessionID, Project: owner, Content: input.Content,
		Provenance: provenanceFromPublic(input.Provenance),
	}); err != nil {
		return result, err
	}
	return protocol.PromptCreateOutput{Created: true}, nil
}

func (s *Store) protocolCapturePassive(ctx context.Context, input protocol.CapturePassiveInput) (protocol.CapturePassiveOutput, error) {
	var result protocol.CapturePassiveOutput
	if input.ProjectID == "" || input.SessionID == "" || input.Content == "" {
		return result, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "project_id, session_id and content are required"}
	}
	owner, err := s.protocolSessionProject(ctx, input.ProjectID, input.SessionID, "passive capture")
	if err != nil {
		return result, err
	}
	captured, err := s.PassiveCapture(ctx, PassiveCaptureParams{
		SessionID: input.SessionID, Project: owner, Content: input.Content,
		Source: input.Source, Provenance: provenanceFromPublic(input.Provenance),
	})
	if err != nil {
		return result, err
	}
	return protocol.CapturePassiveOutput{
		Extracted: captured.Extracted, Saved: captured.Saved,
		Duplicates: captured.Duplicates, SuggestedTags: captured.SuggestedTags,
	}, nil
}

func (s *Store) protocolSessionProject(ctx context.Context, project, sessionID, operation string) (string, error) {
	owner, err := projectOwner(ctx, s.q, project)
	if err != nil {
		return "", err
	}
	session, err := s.GetSession(ctx, sessionID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if errors.Is(err, sql.ErrNoRows) || session.Project != owner {
		return "", &protocol.Error{Code: protocol.CodeProjectMismatch, Message: operation + " session does not belong to specified project"}
	}
	return owner, nil
}
