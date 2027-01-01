package store

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestProjectPruneBlocksOpenSession(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const project = "prune-open"
	id, err := s.ResolveMCPInstanceSession(ctx, project, t.TempDir(), "prune-instance", 1)
	if err != nil {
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
}
