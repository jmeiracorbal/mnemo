package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestProjectPruneBlocksOpenSession(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const project = "prune-open"
	const alias = "prune-alias"
	id, err := s.ResolveMCPInstanceSession(ctx, project, t.TempDir(), "prune-instance", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureProject(ctx, alias, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeProjects(ctx, alias, project); err != nil {
		t.Fatal(err)
	}
	plan := func() protocol.ProjectPrunePlan {
		t.Helper()
		raw, err := s.ExecuteProtocolRequest(ctx, mustPublicRequest(t, protocol.OperationProjectPrunePlan, "", protocol.ProjectPrunePlanInput{
			Selector: protocol.ProjectSelector{ID: project},
		}))
		if err != nil {
			t.Fatal(err)
		}
		var response protocol.Response
		var value protocol.ProjectPrunePlan
		if err := json.Unmarshal(raw, &response); err != nil || response.Error != nil {
			t.Fatalf("plan: %s (%v)", raw, err)
		}
		if err := json.Unmarshal(response.Payload, &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	apply := func(requestID string, value protocol.ProjectPrunePlan) protocol.Response {
		t.Helper()
		raw, err := applyTestCommand(s, requestID+"-delivery", mustPublicRequest(t, protocol.OperationProjectPrune, requestID, protocol.ProjectPruneInput{
			ProjectID: project, PlanToken: value.PlanToken,
		}))
		if err != nil {
			t.Fatal(err)
		}
		var response protocol.Response
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	open := plan()
	if open.OpenSessions != 1 {
		t.Fatalf("open session was not reported: %+v", open)
	}
	rejected := apply("prune-open-reject", open)
	if rejected.Error == nil || rejected.Error.Code != protocol.CodeConflict {
		t.Fatalf("open session was not protected: %+v", rejected)
	}
	if err := s.EndSession(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	closed := plan()
	if closed.OpenSessions != 0 || closed.PlanToken == open.PlanToken {
		t.Fatalf("closed session plan: %+v", closed)
	}
	if result := apply("prune-closed-apply", closed); result.Error != nil {
		t.Fatalf("closed project not pruned: %+v", result)
	}
	for _, namespace := range []string{project, alias} {
		pruned, err := s.q.ProjectPruned(ctx, namespace)
		if err != nil || !pruned {
			t.Fatalf("namespace %s was not retired: %v (%v)", namespace, pruned, err)
		}
		identity, err := domain.NewExecutionIdentity("pi", namespace, "late-execution")
		if err != nil {
			t.Fatal(err)
		}
		event := protocol.Event{
			ID: "late-" + namespace, Type: protocol.EventExecutionStarted,
			ProjectID: namespace, ExecutionKey: identity.Execution,
			OccurredAt: time.Now().UTC(),
			Payload: json.RawMessage(`{"directory":"/tmp/pruned"}`),
		}
		if err := applyTestEvent(t, s, event); err != nil {
			t.Fatalf("retired namespace %s left a pending event: %v", namespace, err)
		}
		executions, err := s.q.ListProjectPruneExecutions(ctx, namespace)
		if err != nil || len(executions) != 0 {
			t.Fatalf("retired namespace %s regained executions: %+v (%v)", namespace, executions, err)
		}
	}
}

func TestProjectPruneRejectsResourcesOutsideCanonicalOwner(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const owner = "prune-owner"
	const alias = "prune-alias"
	if _, err := s.ResolveMCPInstanceSession(ctx, alias, t.TempDir(), "prune-instance", 1); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureProject(ctx, owner, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeProjects(ctx, alias, owner); err != nil {
		t.Fatal(err)
	}
	// Simulate a broken consolidation invariant without raw SQL.
	if _, err := s.q.RenameSessionProject(ctx, dbgen.RenameSessionProjectParams{NewName: alias, OldName: owner}); err != nil {
		t.Fatal(err)
	}
	_, err := s.planProjectPrune(ctx, protocol.ProjectPrunePlanInput{
		Selector: protocol.ProjectSelector{ID: owner},
	})
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
		t.Fatalf("pruning did not reject inconsistent ownership: %v", err)
	}
	for _, namespace := range []string{owner, alias} {
		pruned, err := s.q.ProjectPruned(ctx, namespace)
		if err != nil || pruned {
			t.Fatalf("rejected plan retired %s: %v (%v)", namespace, pruned, err)
		}
	}
}
