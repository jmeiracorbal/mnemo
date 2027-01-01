package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestPublicProjectPrunePlanAndReplay(t *testing.T) {
	_, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	create := func(project, name string) protocol.ResourceRef {
		t.Helper()
		ref, err := api.Create(ctx, "prune-create-"+name, protocol.ObservationCreateInput{
			ProjectID: project, Type: "decision", Title: name, Content: "Memory: " + name,
		})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	owner := create("prune-owner", "owner")
	alias := create("prune-alias", "alias")
	foreign := create("prune-foreign", "foreign")
	if _, err := api.MergeProjects(ctx, "prune-merge", protocol.ProjectPairInput{From: alias.ProjectID, To: owner.ProjectID}); err != nil {
		t.Fatal(err)
	}
	input := protocol.ProjectPrunePlanInput{Selector: protocol.ProjectSelector{ID: owner.ProjectID}}
	first, err := api.PlanProjectPrune(ctx, input)
	if err != nil || first.Observations != 2 || first.OpenSessions != 0 ||
		!slices.Equal(first.Namespaces, []string{alias.ProjectID, owner.ProjectID}) {
		t.Fatalf("unexpected prune plan: %+v (%v)", first, err)
	}
	again, err := api.PlanProjectPrune(ctx, input)
	if err != nil || again.PlanToken != first.PlanToken {
		t.Fatalf("unchanged snapshot has different token: %+v (%v)", again, err)
	}
	_ = create(owner.ProjectID, "new")
	_, err = api.PruneProject(ctx, "prune-stale", protocol.ProjectPruneInput{ProjectID: owner.ProjectID, PlanToken: first.PlanToken})
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Reason != protocol.ConflictStaleRevision {
		t.Fatalf("stale plan was not rejected: %v", err)
	}
	if _, err := api.Get(ctx, owner); err != nil {
		t.Fatalf("rejected plan modified memory: %v", err)
	}
	plan, err := api.PlanProjectPrune(ctx, input)
	if err != nil || plan.Observations != 3 || plan.PlanToken == first.PlanToken {
		t.Fatalf("updated plan: %+v (%v)", plan, err)
	}
	command := protocol.ProjectPruneInput{ProjectID: plan.Project.ID, PlanToken: plan.PlanToken}
	result, err := api.PruneProject(ctx, "prune-approved", command)
	if err != nil || !result.Pruned || result.Observations != 3 || result.Sessions != plan.Sessions {
		t.Fatalf("prune: %+v (%v)", result, err)
	}
	replayed, err := api.PruneProject(ctx, "prune-approved", command)
	if err != nil || replayed != result {
		t.Fatalf("replayed prune: %+v (%v)", replayed, err)
	}
	for _, ref := range []protocol.ResourceRef{owner, alias} {
		if _, err := api.Get(ctx, ref); err == nil {
			t.Fatalf("pruned memory remains visible: %s", ref)
		}
		_, err := api.Create(ctx, "prune-revive-"+ref.ProjectID, protocol.ObservationCreateInput{
			ProjectID: ref.ProjectID, Type: "manual", Title: "revive", Content: "must be rejected",
		})
		if err == nil {
			t.Fatalf("pruned namespace resurrected: %s", ref.ProjectID)
		}
	}
	if _, err := api.Get(ctx, foreign); err != nil {
		t.Fatalf("foreign project was affected: %v", err)
	}
	projects, err := api.ListProjects(ctx)
	if err != nil || len(projects) != 1 || projects[0].ID != foreign.ProjectID {
		t.Fatalf("active projects: %+v (%v)", projects, err)
	}
	archive, err := api.Export(ctx)
	if err != nil || len(archive.Sessions) != 1 || len(archive.Observations) != 1 ||
		archive.Observations[0].Ref != foreign {
		t.Fatalf("archive exposed pruned memory: %+v (%v)", archive, err)
	}
}
