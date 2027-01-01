package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// planProjectPrune is evaluated in a read snapshot for queries and in the
// existing durable command transaction for execution. The snapshot contains
// actual resource identities and revisions, including dependent metadata.
func (s *readStore) planProjectPrune(ctx context.Context, input protocol.ProjectPrunePlanInput) (protocol.ProjectPrunePlan, error) {
	var plan protocol.ProjectPrunePlan
	if err := input.Validate(); err != nil {
		return plan, err
	}
	project, _, _, err := s.selectActiveProject(ctx, ProjectRenameSelector(input.Selector))
	if err != nil {
		return plan, err
	}
	plan.Project = publicProjectSummary(project)
	aliases, err := s.q.ListProjectPruneNamespaces(ctx, project.ID)
	if err != nil {
		return plan, err
	}
	plan.Namespaces = append([]string{project.ID}, aliases...)
	slices.Sort(plan.Namespaces)
	state, err := s.q.ListProjectPruneState(ctx, project.ID)
	if err != nil {
		return plan, err
	}
	for _, item := range state {
		switch item.Kind {
		case "open_session":
			plan.OpenSessions++
			plan.Sessions++
		case "session":
			plan.Sessions++
		case "observation":
			plan.Observations++
		case "prompt":
			plan.Prompts++
		case "execution":
			plan.Executions++
		case "invalid_execution":
			return plan, &protocol.Error{Code: protocol.CodeConflict, Message: "repair invalid execution bindings before project pruning"}
		case "foreign_review":
			return plan, &protocol.Error{Code: protocol.CodeConflict, Message: "foreign memory review references project being pruned"}
		}
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return plan, err
	}
	hash := sha256.Sum256(encoded)
	plan.PlanToken = hex.EncodeToString(hash[:])
	return plan, nil
}

// pruneProject never owns a connection, transaction lifecycle or savepoint.
// ApplyCommand has already reserved the stable request identity, and its
// transaction commits the retirement and response together.
func (s *Store) pruneProject(ctx context.Context, input protocol.ProjectPruneInput) (protocol.ProjectPruneOutput, error) {
	var result protocol.ProjectPruneOutput
	if s.activeTx == nil {
		return result, fmt.Errorf("project.prune requires an active durable command transaction")
	}
	if err := input.Validate(); err != nil {
		return result, err
	}
	plan, err := s.readStore.planProjectPrune(ctx, protocol.ProjectPrunePlanInput{
		Selector: protocol.ProjectSelector{ID: input.ProjectID},
	})
	if err != nil {
		return result, err
	}
	if plan.PlanToken != input.PlanToken {
		return result, &protocol.Error{Code: protocol.CodeConflict, Reason: protocol.ConflictStaleRevision, Message: "project prune plan changed; inspect it again"}
	}
	if plan.OpenSessions != 0 {
		return result, &protocol.Error{Code: protocol.CodeConflict, Message: "project has open agent sessions"}
	}

	q := s.activeTx.writeQueries()
	id := plan.Project.ID
	if err := q.MarkProjectPruned(ctx, id); err != nil {
		return result, err
	}
	if err := q.RetireProjectExecutions(ctx, id); err != nil {
		return result, err
	}
	executions, err := q.DeleteProjectExecutionBindings(ctx, id)
	if err != nil {
		return result, err
	}
	for _, apply := range []func(context.Context, string) error{
		q.PruneProjectObservationTags,
		q.PruneProjectSessionTags,
		q.PruneProjectReviews,
		q.PruneProjectExtensions,
	} {
		if err := apply(ctx, id); err != nil {
			return result, err
		}
	}
	observations, err := q.PruneProjectObservations(ctx, id)
	if err != nil {
		return result, err
	}
	prompts, err := q.PruneProjectPrompts(ctx, id)
	if err != nil {
		return result, err
	}
	sessions, err := q.PruneProjectSessions(ctx, id)
	if err != nil {
		return result, err
	}
	changed, err := q.DeleteProjectByID(ctx, id)
	if err != nil {
		return result, err
	}
	if changed != 1 || observations != plan.Observations || prompts != plan.Prompts ||
		sessions != plan.Sessions || executions != plan.Executions {
		return result, fmt.Errorf("project pruning affected unexpected resource counts")
	}
	return protocol.ProjectPruneOutput{
		ProjectID: id, Pruned: true, Sessions: sessions, Executions: executions,
		Observations: observations, Prompts: prompts,
	}, nil
}
