package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/iotest"
	"time"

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

func TestSessionWriteRejectsEmptyStoredSessionIdentity(t *testing.T) {
	for _, id := range []string{"", " "} {
		t.Run("identity="+id, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			const project = "corrupt-session-project"
			directory := t.TempDir()
			if err := s.EnsureProject(ctx, project, project); err != nil {
				t.Fatal(err)
			}
			// Seed invalid persisted data through the generated database API.
			if err := s.q.InsertMCPInstanceSession(ctx, dbgen.InsertMCPInstanceSessionParams{
				ID: id, Project: project, Directory: directory,
				McpInstanceID: sql.NullString{String: "connection", Valid: true},
				McpPid: sql.NullInt64{Int64: 42, Valid: true},
			}); err != nil {
				t.Fatal(err)
			}
			input := protocol.SessionWriteInput{
				Session: protocol.SessionResolveInput{
					ProjectID: project, Directory: directory, InstanceID: "connection", PID: 42,
				},
				Observation: &protocol.ObservationCreateInput{
					ProjectID: project, Type: "note", Title: "Title", Content: "Content",
				},
			}
			for _, operation := range []protocol.Operation{protocol.OperationSessionResolve, protocol.OperationSessionWrite} {
				var payload any = input
				if operation == protocol.OperationSessionResolve {
					payload = input.Session
				}
				key := string(operation)
				raw := mustPublicRequest(t, operation, key, payload)
				result, err := applyTestCommand(s, key, raw)
				var fault *protocol.DeliveryFault
				if !errors.As(err, &fault) || fault.Class != protocol.DeliveryTransient ||
					fault.Reason != protocol.ReasonProcessingFailed || len(result) != 0 {
					t.Fatalf("corrupt identity did not produce a pending delivery: %s (%v)", result, err)
				}
				// DeliveryFault exposes a safe classification; the underlying
				// cause remains available internally through the error chain.
				if cause := errors.Unwrap(fault); cause == nil || !strings.Contains(cause.Error(), "empty session identity") {
					t.Fatalf("unexpected underlying failure: %v", cause)
				}
				record := failureRecord(t, s, protocol.DeliveryCommand, protocol.NewDeliveryIdentity(key, raw))
				if record.Classification != string(protocol.DeliveryTransient) ||
					record.Reason != string(protocol.ReasonProcessingFailed) || record.ErrorCode != string(protocol.CodeInternal) {
					t.Fatalf("unexpected durable failure: %+v", record)
				}
				if _, err := s.q.GetProcessedMCPCommandResult(ctx, protocol.Version+":"+key); !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("failed command retained an idempotency reservation: %v", err)
				}
			}
			count, err := s.q.CountSessions(ctx)
			if err != nil || count != 1 {
				t.Fatalf("unexpected sessions after rejection: %d (%v)", count, err)
			}
			count, err = s.q.CountLiveObservations(ctx)
			if err != nil || count != 0 {
				t.Fatalf("unexpected observations after rejection: %d (%v)", count, err)
			}
			if _, err := s.q.GetSessionPayload(ctx, "mnemo-protocol-"+project); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("standalone session created: %v", err)
			}
		})
	}
}

// Exercise the command ledger through separate SQLite handles. Concurrent
// writes for one execution share a session, independent executions on the
// same transport stay separate, and duplicate delivery cannot repeat writes.
func TestConcurrentSessionWritesAcrossDatabaseConnections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg := testStoreConfig(t, t.TempDir())
	first, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	second, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	const project = "concurrent-write-project"
	directory := t.TempDir()
	makeWrite := func(nativeID, title string) protocol.SessionWriteInput {
		return protocol.SessionWriteInput{
			Session: protocol.SessionResolveInput{
				ProjectID: project, Directory: directory, AgentID: "opencode",
				NativeID: nativeID, InstanceID: "shared-instance", PID: 42,
			},
			Observation: &protocol.ObservationCreateInput{
				ProjectID: project, Type: "note", Title: title,
				Content: "Content for "+title, Mode: protocol.CreateStrict,
			},
		}
	}
	a1 := makeWrite("execution-a", "First")
	a2 := makeWrite("execution-a", "Second")
	b := makeWrite("execution-b", "Third")
	bad := makeWrite("rejected-execution", "Rejected")
	bad.Observation.Content = "<private>unclosed"
	type command struct {
		id string
		input protocol.SessionWriteInput
	}
	commands := []command{
		{"write-a1", a1}, {"write-a1", a1}, {"write-a2", a2},
		{"write-b", b}, {"rejected", bad},
	}
	type outcome struct {
		index int
		raw json.RawMessage
		err error
	}
	results := make(chan outcome, len(commands))
	start := make(chan struct{})
	ready := make(chan struct{}, len(commands))
	stores := []*Store{first, second}
	for i, command := range commands {
		raw := mustPublicRequest(t, protocol.OperationSessionWrite, command.id, command.input)
		identity := protocol.NewDeliveryIdentity("delivery-"+command.id+string(rune('a'+i)), raw)
		memory := stores[i%len(stores)]
		go func() {
			ready <- struct{}{}
			<-start
			result, err := memory.ApplyCommand(ctx, identity, raw)
			results <- outcome{index: i, raw: result, err: err}
		}()
	}
	for range commands {
		<-ready
	}
	close(start)
	outcomes := make([]json.RawMessage, len(commands))
	for range commands {
		result := <-results
		if result.err != nil {
			t.Error(result.err)
		}
		outcomes[result.index] = result.raw
	}
	if t.Failed() {
		return
	}
	if string(outcomes[0]) != string(outcomes[1]) {
		t.Fatal("duplicate delivery changed its durable response")
	}
	sessions := map[string]string{}
	refs := map[protocol.ResourceRef]bool{}
	for i, raw := range outcomes {
		var response protocol.Response
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		if commands[i].id == "rejected" {
			if response.Error == nil || response.Error.Code != protocol.CodePrivacyRestricted {
				t.Fatalf("expected rejection: %s", raw)
			}
			continue
		}
		if response.Error != nil {
			t.Fatal(response.Error)
		}
		var output protocol.SessionWriteOutput
		if err := json.Unmarshal(response.Payload, &output); err != nil {
			t.Fatal(err)
		}
		if err := output.ValidateFor(commands[i].input); err != nil {
			t.Fatal(err)
		}
		ref := output.Observation.Ref
		refs[ref] = true
		obs, _, err := first.protocolGetObservation(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		nativeID := commands[i].input.Session.NativeID
		if obs.Title != commands[i].input.Observation.Title || obs.SessionID == "" {
			t.Fatalf("incorrect observation: %+v", obs)
		}
		if previous, ok := sessions[nativeID]; ok && previous != obs.SessionID {
			t.Fatalf("execution resolved multiple sessions: %q, %q", previous, obs.SessionID)
		}
		sessions[nativeID] = obs.SessionID
	}
	if len(refs) != 3 || len(sessions) != 2 || sessions["execution-a"] == sessions["execution-b"] {
		t.Fatalf("unexpected references or ownership: %+v %+v", refs, sessions)
	}
	stats, err := first.Stats(ctx)
	if err != nil || stats.TotalSessions != 2 || stats.TotalObservations != 3 {
		t.Fatalf("unexpected committed state: %+v (%v)", stats, err)
	}
	for _, nativeID := range []string{"execution-a", "execution-b", "rejected-execution"} {
		identity, err := domain.NewExecutionIdentity("opencode", project, nativeID)
		if err != nil {
			t.Fatal(err)
		}
		id, err := first.q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
			Project: project, ExecutionKey: identity.Execution,
		})
		if nativeID == "rejected-execution" {
			if !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("rejected execution was bound: %q (%v)", id, err)
			}
		} else if err != nil || id != sessions[nativeID] {
			t.Fatalf("incorrect execution binding: %q (%v)", id, err)
		}
	}
}
