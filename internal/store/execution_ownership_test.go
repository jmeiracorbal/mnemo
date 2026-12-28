package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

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
	start := protocol.Event{
		ID: "start-event", Type: protocol.EventExecutionStarted, ProjectID: "local", OccurredAt: time.Now().UTC(),
		ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"directory":"/tmp/local"}`),
	}
	write := protocol.Event{
		ID: "write-event", Type: protocol.EventWorkspaceFileChanged, ProjectID: "local", OccurredAt: time.Now().UTC(),
		ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"path":"file.go","action":"modified"}`),
	}
	for _, event := range []protocol.Event{start, write} {
		err := applyTestEvent(t, s, event)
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
	if err := s.q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
		Project: "local", ExecutionKey: identity.Execution, SessionID: local,
	}); err != nil {
		t.Fatal(err)
	}
	for _, event := range []protocol.Event{start, write, start, write} {
		if err := applyTestEvent(t, s, event); err != nil {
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
	if _, err := s.GetSession(context.Background(), "execution-" + identity.Execution); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("replayed start created a second execution session: %v", err)
	}
}

func TestExecutionBindingRepairIsConservativeAndReplayable(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	identity, err := agents.NewIdentity(agents.AgentPi, "local", "native-repair")
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := s.ensureExecutionSession(context.Background(), identity, "/tmp/local")
	if err != nil {
		t.Fatal(err)
	}
	foreign := newTestSession(t, s, "foreign-repair", "foreign")
	ambiguous := newTestSession(t, s, "foreign-ambiguous", "foreign")
	for _, binding := range []dbgen.BindExecutionSessionKeyParams{
		{Project: "local", ExecutionKey: identity.Execution, SessionID: foreign},
		{Project: "local", ExecutionKey: "unknown-execution", SessionID: ambiguous},
	} {
		if err := s.q.BindExecutionSessionKey(ctx, binding); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		Project: "foreign", SessionID: foreign, Type: "manual", Title: "Existing memory", Content: "Keep in original project",
	}); err != nil {
		t.Fatal(err)
	}
	checked, err := s.checkExecutionBindings(ctx)
	if err != nil || len(checked.Problems) != 2 {
		t.Fatalf("diagnosis: %+v, %v", checked, err)
	}
	event := protocol.Event{
		ID: "pending-repair-event", Type: protocol.EventWorkspaceFileChanged, ProjectID: "local", OccurredAt: time.Now().UTC(),
		ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"path":"file.go","action":"modified"}`),
	}
	if err := applyTestEvent(t, s, event); err == nil {
		t.Fatal("invalid binding accepted")
	}
	request := mustPublicRequest(t, protocol.OperationExecutionBindingsRepair, "repair-bindings", struct{}{})
	first, err := applyTestCommand(s, "repair-delivery", request)
	if err != nil {
		t.Fatal(err)
	}
	var response protocol.Response
	if err := json.Unmarshal(first, &response); err != nil || response.Error != nil {
		t.Fatalf("repair response: %s (%v)", first, err)
	}
	var result protocol.ExecutionBindingsRepairOutput
	if err := json.Unmarshal(response.Payload, &result); err != nil || result.Repaired != 1 || result.Remaining != 1 {
		t.Fatalf("repair result: %+v (%v)", result, err)
	}
	replay, err := applyTestCommand(s, "repair-redelivery", request)
	if err != nil || string(first) != string(replay) {
		t.Fatalf("repair replay: %s (%v)", replay, err)
	}
	checked, err = s.checkExecutionBindings(ctx)
	if err != nil || len(checked.Problems) != 1 || checked.Problems[0].SessionID != ambiguous || checked.Problems[0].RepairSessionID != "" {
		t.Fatalf("unresolved binding: %+v (%v)", checked, err)
	}
	for i := 0; i < 2; i++ {
		if err := applyTestEvent(t, s, event); err != nil {
			t.Fatal(err)
		}
	}
	for _, session := range []string{canonical, foreign} {
		count, err := s.q.CountSessionObservations(ctx, session)
		if err != nil || count != 1 {
			t.Fatalf("session %s observation count = %d (%v)", session, count, err)
		}
	}
	again, err := applyTestCommand(s, "repair-again-delivery", mustPublicRequest(t, protocol.OperationExecutionBindingsRepair, "repair-again", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(again, &response); err != nil || response.Error != nil {
		t.Fatalf("second repair response: %s (%v)", again, err)
	}
	if err := json.Unmarshal(response.Payload, &result); err != nil || result.Repaired != 0 || result.Remaining != 1 {
		t.Fatalf("second repair result: %+v (%v)", result, err)
	}
}

func TestExplicitExecutionResolutionPreservesOwnershipAndDeliveryHistory(t *testing.T) {
	for _, action := range []string{"integrate", "delete"} {
		t.Run(action, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			source := newTestSession(t, s, "orphan-source", "local")
			target := newTestSession(t, s, "integration-target", "local")
			if err := s.EndSession(context.Background(), target, "historical"); err != nil {
				t.Fatal(err)
			}
			_ = newTestSession(t, s, "unrelated-active-mcp", "local")
			if err := s.withWriteTransaction(context.Background(), func(tx WriteTransaction) error {
				return s.createSessionTx(context.Background(), tx, "mnemo-protocol-local", "local", "mnemo/1", ProvenanceInput{})
			}); err != nil {
				t.Fatal(err)
			}
			if err := s.EndSession(context.Background(), "mnemo-protocol-local", ""); err != nil {
				t.Fatal(err)
			}
			identity, err := agents.NewIdentity(agents.AgentPi, "local", "native-resolution")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
				Project: "local", ExecutionKey: identity.Execution, SessionID: source,
			}); err != nil {
				t.Fatal(err)
			}
			previous := protocol.Event{
				ID: "previous", Type: protocol.EventWorkspaceFileChanged, ProjectID: "local", OccurredAt: time.Now().UTC(),
				ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"path":"prior.go","action":"modified"}`),
			}
			if err := applyTestEvent(t, s, previous); err != nil {
				t.Fatal(err)
			}
			originalPrompt, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: source, Project: "local", Content: "orphan prompt"})
			if err != nil {
				t.Fatal(err)
			}
			replacementPrompt, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: source, Project: "local", Content: "replacement prompt"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE user_prompts SET is_deleted = 1 WHERE id = ?", replacementPrompt); err != nil {
				t.Fatal(err)
			}
			originalObservations, err := s.q.ListOrphanObservationIDs(ctx, source)
			if err != nil || len(originalObservations) != 1 {
				t.Fatalf("seed observation: %v (%v)", originalObservations, err)
			}
			replacementObservation, err := s.AddObservation(context.Background(), AddObservationParams{
				SessionID: source, Project: "local", Type: "manual", Title: "Replacement", Content: "Different orphan identity",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteObservation(context.Background(), replacementObservation); err != nil {
				t.Fatal(err)
			}
			if err := s.SetSessionTags(context.Background(), source, []string{"orphan-tag"}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE sessions SET is_deleted = 1 WHERE id = ?", source); err != nil {
				t.Fatal(err)
			}
			pending := previous
			pending.ID = "pending"
			if err := applyTestEvent(t, s, pending); err == nil {
				t.Fatal("invalid binding accepted")
			}
			checked, err := s.checkExecutionBindings(ctx)
			if err != nil || len(checked.Problems) != 1 {
				t.Fatalf("diagnosis: %+v (%v)", checked, err)
			}
			problem := checked.Problems[0]
			if !problem.OrphanSession || problem.OrphanObservations != 1 || problem.OrphanPrompts != 1 || len(problem.OrphanTags) != 1 {
				t.Fatalf("incorrect orphan impact: %+v", problem)
			}
			if len(problem.IntegrationTargets) != 1 || problem.IntegrationTargets[0] != target {
				t.Fatalf("unsafe integration candidates: %v", problem.IntegrationTargets)
			}
			input := protocol.ExecutionBindingsRepairInput{
				Action: action, ProjectID: problem.ProjectID, ExecutionKey: problem.ExecutionKey,
				PlanToken: problem.PlanToken,
			}
			if action == "integrate" {
				input.TargetSessionID = target
			}
			// Replace one live child of each kind without changing counts.
			// A count-only plan would authorize modifying different data.
			if _, err := s.db.Exec("UPDATE user_prompts SET is_deleted = 1 WHERE id = ?", originalPrompt); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE user_prompts SET is_deleted = 0 WHERE id = ?", replacementPrompt); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteObservation(context.Background(), originalObservations[0]); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE observations SET is_deleted = 0 WHERE id = ?", replacementObservation); err != nil {
				t.Fatal(err)
			}
			var response protocol.Response
			apply := func(id string, input protocol.ExecutionBindingsRepairInput) json.RawMessage {
				t.Helper()
				raw, err := applyTestCommand(s, "delivery-"+id, mustPublicRequest(t, protocol.OperationExecutionBindingsRepair, id, input))
				if err != nil {
					t.Fatal(err)
				}
				response = protocol.Response{}
				if err := json.Unmarshal(raw, &response); err != nil {
					t.Fatal(err)
				}
				return raw
			}
			apply("stale", input)
			if response.Error == nil || response.Error.Code != protocol.CodeConflict {
				t.Fatalf("stale plan was accepted: %+v", response)
			}
			refreshed, err := s.checkExecutionBindings(ctx)
			if err != nil || len(refreshed.Problems) != 1 || refreshed.Problems[0].PlanToken == input.PlanToken {
				t.Fatalf("replacement identities did not invalidate plan: %+v (%v)", refreshed, err)
			}
			input.PlanToken = refreshed.Problems[0].PlanToken
			first := apply("resolution", input)
			var result protocol.ExecutionBindingsRepairOutput
			if response.Error != nil || json.Unmarshal(response.Payload, &result) != nil || result.Remaining != 0 || result.Observations != 1 || result.Prompts != 1 {
				t.Fatalf("resolution: %s", first)
			}
			if replay := apply("resolution", input); string(replay) != string(first) {
				t.Fatalf("resolution replay differs: %s", replay)
			}
			for _, event := range []protocol.Event{previous, pending, pending} {
				if err := applyTestEvent(t, s, event); err != nil {
					t.Fatal(err)
				}
			}
			start := protocol.Event{
				ID: "late-start", Type: protocol.EventExecutionStarted, ProjectID: "local", OccurredAt: time.Now().UTC(),
				ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"directory":"/tmp/local"}`),
			}
			if err := applyTestEvent(t, s, start); err != nil {
				t.Fatal(err)
			}
			var priorOutcome, pendingOutcome, startOutcome string
			for _, row := range []struct {
				id string
				out *string
			}{{"previous", &priorOutcome}, {"pending", &pendingOutcome}, {"late-start", &startOutcome}} {
				if err := s.db.QueryRow("SELECT disposition FROM processed_events WHERE id = ?", row.id).Scan(row.out); err != nil {
					t.Fatal(err)
				}
			}
			if priorOutcome != "applied" {
				t.Fatalf("previous outcome changed: %s", priorOutcome)
			}
			count, err := s.q.CountSessionObservations(ctx, source)
			if err != nil || count != 0 {
				t.Fatalf("orphan observations remain: %d (%v)", count, err)
			}
			prompts, err := s.q.ListOrphanPromptIDs(ctx, source)
			if err != nil || len(prompts) != 0 {
				t.Fatalf("orphan prompts remain: %v (%v)", prompts, err)
			}
			tags, err := s.q.ListSessionTags(ctx, source)
			if err != nil || len(tags) != 0 {
				t.Fatalf("orphan tags remain: %v (%v)", tags, err)
			}
			count, err = s.q.CountSessionObservations(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			if action == "integrate" {
				if count != 2 || result.Repaired != 1 || pendingOutcome != "applied" || startOutcome != "applied" {
					t.Fatalf("integration lost effects: count=%d, result=%+v, outcomes=%s/%s", count, result, pendingOutcome, startOutcome)
				}
				prompts, err := s.q.ListOrphanPromptIDs(ctx, target)
				if err != nil || len(prompts) != 1 {
					t.Fatalf("integration lost prompt: %v (%v)", prompts, err)
				}
				session, err := s.GetSession(context.Background(), target)
				if err != nil || session.EndedAt == nil {
					t.Fatalf("delayed start reopened historical session: %+v (%v)", session, err)
				}
				if _, err := s.ensureExecutionSession(context.Background(), identity, "/tmp/local"); err == nil {
					t.Fatal("live resolution accepted a closed session")
				}
				tags, err := s.q.ListSessionTags(ctx, target)
				if err != nil || len(tags) != 1 || tags[0] != "orphan-tag" {
					t.Fatalf("integration lost tag: %v (%v)", tags, err)
				}
			} else {
				if count != 0 || result.Retired != 1 || pendingOutcome != "discarded" || startOutcome != "discarded" {
					t.Fatalf("retirement recreated effects: count=%d, result=%+v, outcomes=%s/%s", count, result, pendingOutcome, startOutcome)
				}
				if _, err := s.ensureExecutionSession(context.Background(), identity, "/tmp/local"); err == nil {
					t.Fatal("retired execution was recreated")
				}
				if _, err := s.resolveMCPExecutionSession(ctx, identity, "/tmp/local", "new-connection", 0); err == nil {
					t.Fatal("retired execution was rebound")
				}
			}
		})
	}
}

func TestInactiveExecutionProjectCannotBeResurrectedByDelivery(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const project = "inactive"
	const native = "inactive-native"
	session := newTestSession(t, s, "inactive-instance", project)
	identity, err := agents.NewIdentity(agents.AgentPi, project, native)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
		Project: project, ExecutionKey: identity.Execution, SessionID: session,
	}); err != nil {
		t.Fatal(err)
	}
	previous := protocol.Event{
		ID: "previous-inactive", Type: protocol.EventWorkspaceFileChanged, ProjectID: project, OccurredAt: time.Now().UTC(),
		ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"path":"file.go","action":"modified"}`),
	}
	if err := applyTestEvent(t, s, previous); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.DeleteProjectByID(ctx, project); err != nil {
		t.Fatal(err)
	}
	report, err := s.checkExecutionBindings(ctx)
	if err != nil || len(report.Problems) != 1 || report.Problems[0].Reason != "project_inactive" || len(report.Problems[0].IntegrationTargets) != 0 {
		t.Fatalf("inactive project diagnosis: %+v (%v)", report, err)
	}
	// Previously processed deliveries retain their outcome without reviving the project.
	if err := applyTestEvent(t, s, previous); err != nil {
		t.Fatal(err)
	}
	pending := previous
	pending.ID = "pending-inactive"
	start := protocol.Event{
		ID: "start-inactive", Type: protocol.EventExecutionStarted, ProjectID: project, OccurredAt: time.Now().UTC(),
		ExecutionKey: identity.Execution, Payload: json.RawMessage(`{"directory":"/tmp/inactive"}`),
	}
	for _, event := range []protocol.Event{pending, start} {
		var coded *protocol.Error
		if err := applyTestEvent(t, s, event); !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
			t.Fatalf("event %s revived inactive project: %v", event.ID, err)
		}
	}
	if _, err := s.ensureExecutionSession(context.Background(), identity, "/tmp/inactive"); err == nil {
		t.Fatal("live resolution accepted inactive project")
	}
	if _, err := s.resolveMCPExecutionSession(ctx, identity, "/tmp/inactive", "inactive-instance", 0); err == nil {
		t.Fatal("binding accepted inactive project")
	}
	problem := report.Problems[0]
	request := mustPublicRequest(t, protocol.OperationExecutionBindingsRepair, "retire-inactive", protocol.ExecutionBindingsRepairInput{
		Action: "delete", ProjectID: project, ExecutionKey: identity.Execution, PlanToken: problem.PlanToken,
	})
	raw, err := applyTestCommand(s, "retire-inactive-delivery", request)
	var response protocol.Response
	if err != nil || json.Unmarshal(raw, &response) != nil || response.Error != nil {
		t.Fatalf("retire inactive execution: %s (%v)", raw, err)
	}
	for _, event := range []protocol.Event{previous, pending, start} {
		if err := applyTestEvent(t, s, event); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.q.GetProjectByID(ctx, project); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("inactive project was resurrected: %v", err)
	}
	count, err := s.q.CountSessionObservations(ctx, session)
	if err != nil || count != 1 {
		t.Fatalf("historical memory affected: %d (%v)", count, err)
	}
	report, err = s.checkExecutionBindings(ctx)
	if err != nil || len(report.Problems) != 0 {
		t.Fatalf("retirement did not clear invalid binding: %+v (%v)", report, err)
	}
}

func TestNativeSessionResolveRejectsInvalidPersistedOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, project string
		deleted, closed bool
		code protocol.ErrorCode
	}{
		{name: "foreign", project: "foreign", code: protocol.CodeProjectMismatch},
		{name: "deleted", project: "local", deleted: true, code: protocol.CodeNotFound},
		{name: "closed", project: "local", closed: true, code: protocol.CodeConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			if err := s.EnsureProject(ctx, "local", "local"); err != nil {
				t.Fatal(err)
			}
			id := newTestSession(t, s, "connection", tc.project)
			identity, err := agents.NewIdentity(agents.AgentPi, "local", "native")
			if err != nil {
				t.Fatal(err)
			}
			if tc.deleted {
				if _, err := s.db.Exec("UPDATE sessions SET is_deleted = 1 WHERE id = ?", id); err != nil {
					t.Fatal(err)
				}
			}
			if tc.closed {
				if err := s.EndSession(ctx, id, ""); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
				Project: "local", ExecutionKey: identity.Execution, SessionID: id,
			}); err != nil {
				t.Fatal(err)
			}
			input := protocol.SessionResolveInput{
				ProjectID: "local", Directory: t.TempDir(), InstanceID: "connection",
				AgentID: string(agents.AgentPi), NativeID: "native",
			}
			request := mustPublicRequest(t, protocol.OperationSessionResolve, "resolve-invalid", input)
			raw, err := applyTestCommand(s, "resolve-invalid", request)
			var response protocol.Response
			if err != nil || json.Unmarshal(raw, &response) != nil || response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("invalid native session was accepted: %s (%v)", raw, err)
			}
			replay, err := applyTestCommand(s, "resolve-invalid-replay", request)
			if err != nil || string(replay) != string(raw) {
				t.Fatalf("replayed rejection changed: %s (%v)", replay, err)
			}
			bound, err := s.q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{Project: "local", ExecutionKey: identity.Execution})
			if err != nil || bound != id {
				t.Fatalf("invalid binding was silently replaced: %q (%v)", bound, err)
			}
		})
	}
}
