package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"testing/iotest"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// Privacy failures occur in the existing persistence methods, after the
// controller has attempted to resolve the execution. The command savepoint
// must roll back the new project, session and execution binding together.
func TestSessionWriteRollsBackResolutionOnRejectedMutation(t *testing.T) {
	for _, kind := range []string{"observation", "prompt", "passive"} {
		t.Run(kind, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			const project = "rollback-project"
			session := protocol.SessionResolveInput{
				ProjectID: project, Directory: t.TempDir(), AgentID: "opencode", NativeID: "execution",
				InstanceID: "connection", PID: 42,
			}
			input := protocol.SessionWriteInput{Session: session}
			switch kind {
			case "observation":
				input.Observation = &protocol.ObservationCreateInput{
					ProjectID: project, Type: "note", Title: "Title", Content: "<private>unclosed",
				}
			case "prompt":
				input.Prompt = &protocol.PromptCreateInput{ProjectID: project, Content: "<private>unclosed"}
			case "passive":
				input.Passive = &protocol.CapturePassiveInput{ProjectID: project, Content: "<private>unclosed"}
			}
			if err := input.Validate(); err != nil {
				t.Fatalf("fixture must pass protocol validation: %v", err)
			}
			raw := mustPublicRequest(t, protocol.OperationSessionWrite, "rejected-write", input)
			first, err := applyTestCommand(s, "first-delivery", raw)
			if err != nil { t.Fatal(err) }
			var response protocol.Response
			if err := json.Unmarshal(first, &response); err != nil { t.Fatal(err) }
			if response.Error == nil || response.Error.Code != protocol.CodePrivacyRestricted {
				t.Fatalf("expected a definitive privacy rejection: %s", first)
			}
			retry, err := applyTestCommand(s, "retry-delivery", raw)
			if err != nil || string(first) != string(retry) {
				t.Fatalf("rejection was not replayed: %s (%v)", retry, err)
			}
			identity, err := domain.NewExecutionIdentity(session.AgentID, project, session.NativeID)
			if err != nil { t.Fatal(err) }
			if _, err := s.q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
				Project: project, ExecutionKey: identity.Execution,
			}); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("failed write retained execution binding: %v", err)
			}
			count, err := s.q.CountSessions(ctx)
			if err != nil || count != 0 { t.Fatalf("sessions = %d (%v)", count, err) }
			observations, err := s.q.CountLiveObservations(ctx)
			if err != nil || observations != 0 { t.Fatalf("observations = %d (%v)", observations, err) }
			prompts, err := s.q.CountPrompts(ctx)
			if err != nil || prompts != 0 { t.Fatalf("prompts = %d (%v)", prompts, err) }
			projects, err := s.q.CountProjectRows(ctx, project)
			if err != nil || projects != 0 { t.Fatalf("projects = %d (%v)", projects, err) }
		})
	}
}

func TestSessionWriteCannotBypassDurableCommand(t *testing.T) {
	s := newTestStore(t)
	input := protocol.SessionWriteInput{
		Session: protocol.SessionResolveInput{ProjectID: "project", Directory: t.TempDir(), InstanceID: "connection"},
		Observation: &protocol.ObservationCreateInput{ProjectID: "project", Type: "note", Title: "Title", Content: "Content"},
	}
	raw := mustPublicRequest(t, protocol.OperationSessionWrite, "direct", input)
	if _, err := s.ExecuteProtocolRequest(context.Background(), raw); err == nil {
		t.Fatal("session.write bypassed its durable transaction")
	}
	count, err := s.q.CountSessions(context.Background())
	if err != nil || count != 0 {
		t.Fatalf("direct write created sessions: %d (%v)", count, err)
	}
}

func TestSessionWriteRollsBackTransportAttachment(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	identity, err := domain.NewExecutionIdentity("opencode", "project", "execution")
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	original, err := s.ensureExecutionSession(ctx, identity, directory)
	if err != nil {
		t.Fatal(err)
	}
	input := protocol.SessionWriteInput{
		Session: protocol.SessionResolveInput{
			ProjectID: identity.Project, Directory: directory, AgentID: identity.Agent, NativeID: identity.NativeID,
			InstanceID: "connection", PID: 42,
		},
		Prompt: &protocol.PromptCreateInput{ProjectID: identity.Project, Content: "<private>unclosed"},
	}
	raw := mustPublicRequest(t, protocol.OperationSessionWrite, "failed-attachment", input)
	result, err := applyTestCommand(s, "failed-attachment-delivery", raw)
	if err != nil {
		t.Fatal(err)
	}
	var response protocol.Response
	if err := json.Unmarshal(result, &response); err != nil {
		t.Fatal(err)
	}
	if response.Error == nil || response.Error.Code != protocol.CodePrivacyRestricted {
		t.Fatalf("expected rejection: %s", result)
	}
	payload, err := s.q.GetSessionPayload(ctx, original)
	if err != nil {
		t.Fatal(err)
	}
	if payload.McpInstanceID.Valid || payload.EndedAt.Valid {
		t.Fatalf("failed write changed native session ownership: %+v", payload)
	}
	bound, err := s.q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
		Project: identity.Project, ExecutionKey: identity.Execution,
	})
	if err != nil || bound != original {
		t.Fatalf("failed write changed binding: %q (%v)", bound, err)
	}
	count, err := s.q.CountSessions(ctx)
	if err != nil || count != 1 {
		t.Fatalf("sessions = %d (%v)", count, err)
	}
}

func TestSessionWriteInfrastructureFailureRemainsRetryable(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	input := protocol.SessionWriteInput{
		Session: protocol.SessionResolveInput{
			ProjectID: "project", Directory: t.TempDir(), InstanceID: "connection", PID: 42,
		},
		Observation: &protocol.ObservationCreateInput{
			ProjectID: "project", Type: "note", Title: "Title", Content: "Content",
		},
	}
	raw := mustPublicRequest(t, protocol.OperationSessionWrite, "retryable", input)
	entropy := s.entropy
	s.entropy = iotest.ErrReader(errors.New("entropy unavailable"))
	_, err := applyTestCommand(s, "failed-delivery", raw)
	s.entropy = entropy
	if err == nil {
		t.Fatal("infrastructure failure was acknowledged as success")
	}
	count, err := s.q.CountSessions(ctx)
	if err != nil || count != 0 {
		t.Fatalf("failed write left sessions: %d (%v)", count, err)
	}
	observations, err := s.q.CountLiveObservations(ctx)
	if err != nil || observations != 0 {
		t.Fatalf("failed write left observations: %d (%v)", observations, err)
	}
	result, err := applyTestCommand(s, "retry-delivery", raw)
	if err != nil {
		t.Fatal(err)
	}
	var response protocol.Response
	if err := json.Unmarshal(result, &response); err != nil {
		t.Fatal(err)
	}
	if response.Error != nil {
		t.Fatalf("retry was rejected: %s", result)
	}
	var output protocol.SessionWriteOutput
	if err := json.Unmarshal(response.Payload, &output); err != nil {
		t.Fatal(err)
	}
	if err := output.ValidateFor(input); err != nil {
		t.Fatal(err)
	}
	count, err = s.q.CountSessions(ctx)
	if err != nil || count != 1 {
		t.Fatalf("retry sessions = %d (%v)", count, err)
	}
	observations, err = s.q.CountLiveObservations(ctx)
	if err != nil || observations != 1 {
		t.Fatalf("retry observations = %d (%v)", observations, err)
	}
}
