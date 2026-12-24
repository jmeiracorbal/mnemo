package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestExecutionBindingRejectsForeignAndInactiveSessions(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	local := newTestSession(t, s, "local-instance", "local")
	foreign := newTestSession(t, s, "foreign-instance", "foreign")
	closed := newTestSession(t, s, "closed-instance", "local")
	deleted := newTestSession(t, s, "deleted-instance", "local")
	if err := s.EndSession(closed, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE sessions SET is_deleted = 1 WHERE id = ?", deleted); err != nil {
		t.Fatal(err)
	}

	const native = "native-binding"
	identity, err := agents.NewIdentity(agents.AgentPi, "local", native)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BindExecutionSession("local", agents.AgentPi, native, local); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, session string
		code          protocol.ErrorCode
	}{
		{"foreign", foreign, protocol.CodeProjectMismatch},
		{"closed", closed, protocol.CodeConflict},
		{"deleted", deleted, protocol.CodeNotFound},
		{"missing", "missing-session", protocol.CodeNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := mustPublicRequest(t, protocol.OperationSessionBindExecution, "bind-"+tc.name, protocol.SessionBindExecutionInput{
				ProjectID: "local", AgentID: string(agents.AgentPi), NativeID: native, SessionID: tc.session,
			})
			first, err := s.ApplyCommand("delivery-"+tc.name, request)
			if err != nil {
				t.Fatal(err)
			}
			var response protocol.Response
			if err := json.Unmarshal(first, &response); err != nil {
				t.Fatal(err)
			}
			if response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("binding response = %s; want %s", first, tc.code)
			}
			replay, err := s.ApplyCommand("replay-"+tc.name, request)
			if err != nil || string(first) != string(replay) {
				t.Fatalf("replayed rejection = %s, %v", replay, err)
			}
			bound, err := s.q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
				Project: "local", ExecutionKey: identity.Execution,
			})
			if err != nil || bound != local {
				t.Fatalf("existing binding changed: %q, %v", bound, err)
			}
		})
	}
}

func TestDurableEventsRejectInvalidPersistedExecutionOwnership(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	local := newTestSession(t, s, "local-instance", "local")
	foreign := newTestSession(t, s, "foreign-instance", "foreign")
	const native = "native-event"
	identity, err := agents.NewIdentity(agents.AgentPi, "local", native)
	if err != nil {
		t.Fatal(err)
	}
	// Seed a previously accepted invalid binding using the existing query.
	if err := s.q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
		Project: "local", ExecutionKey: identity.Execution, SessionID: foreign,
	}); err != nil {
		t.Fatal(err)
	}
	start := events.DurableEvent{
		ID: "start-event", Type: events.EventExecutionStarted, Project: "local",
		ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"directory":"/tmp/local"}`),
	}
	write := events.DurableEvent{
		ID: "write-event", Type: events.EventWorkspaceFileChanged, Project: "local",
		ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"path":"file.go","action":"modified"}`),
	}
	for _, event := range []events.DurableEvent{start, write} {
		err := s.ApplyDurableEvent(event)
		var coded *protocol.Error
		if !errors.As(err, &coded) || coded.Code != protocol.CodeProjectMismatch {
			t.Fatalf("event %s: got %v; want project mismatch", event.ID, err)
		}
	}
	foreignCount, err := s.q.CountSessionObservations(ctx, foreign)
	if err != nil || foreignCount != 0 {
		t.Fatalf("foreign observations = %d, %v", foreignCount, err)
	}

	// Explicitly restore a valid association. Rejected event markers must
	// have rolled back so the same identities can be replayed.
	if err := s.BindExecutionSession("local", agents.AgentPi, native, local); err != nil {
		t.Fatal(err)
	}
	for _, event := range []events.DurableEvent{start, write, start, write} {
		if err := s.ApplyDurableEvent(event); err != nil {
			t.Fatalf("replay %s: %v", event.ID, err)
		}
	}
	count, err := s.q.CountSessionObservations(ctx, local)
	if err != nil || count != 1 {
		t.Fatalf("local observations = %d, %v; want one", count, err)
	}
	bound, err := s.q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{
		Project: "local", ExecutionKey: identity.Execution,
	})
	if err != nil || bound != local {
		t.Fatalf("binding after replay = %q, %v", bound, err)
	}
	if _, err := s.GetSession("execution-" + identity.Execution); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("replayed start created a second execution session: %v", err)
	}
}
