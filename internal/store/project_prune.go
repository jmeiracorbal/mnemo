package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// The snapshot uses the existing generated row contracts. Each resource is
// read in deterministic identity order within the same transaction.
type projectPruneNamespaceSnapshot struct {
	Project           dbgen.Project
	Sessions          []dbgen.Session
	Observations      []dbgen.Observation
	Prompts           []dbgen.UserPrompt
	Executions        []dbgen.ExecutionSession
	RetiredExecutions []dbgen.RetiredExecution
	ObservationTags   []dbgen.ObservationTag
	SessionTags       []dbgen.SessionTag
	Reviews           []dbgen.ObservationReview
	Extensions        []dbgen.ObservationExtensionField
}

func standaloneSessionID(project string) string {
	return "mnemo-protocol-" + project
}

func (s *readStore) projectPruneNamespaceSnapshot(ctx context.Context, namespace string) (projectPruneNamespaceSnapshot, error) {
	var state projectPruneNamespaceSnapshot
	var err error
	if state.Project, err = s.q.GetProjectPruneNamespace(ctx, namespace); err != nil {
		return state, err
	}
	if state.Sessions, err = s.q.ListProjectPruneSessions(ctx, namespace); err != nil {
		return state, err
	}
	if state.Observations, err = s.q.ListProjectPruneObservations(ctx, namespace); err != nil {
		return state, err
	}
	if state.Prompts, err = s.q.ListProjectPrunePrompts(ctx, namespace); err != nil {
		return state, err
	}
	if state.Executions, err = s.q.ListProjectPruneExecutions(ctx, namespace); err != nil {
		return state, err
	}
	if state.RetiredExecutions, err = s.q.ListProjectPruneRetiredExecutions(ctx, namespace); err != nil {
		return state, err
	}
	if state.ObservationTags, err = s.q.ListProjectPruneObservationTags(ctx, namespace); err != nil {
		return state, err
	}
	if state.SessionTags, err = s.q.ListProjectPruneSessionTags(ctx, namespace); err != nil {
		return state, err
	}
	if state.Reviews, err = s.q.ListProjectPruneReviews(ctx, namespace); err != nil {
		return state, err
	}
	if state.Extensions, err = s.q.ListProjectPruneExtensions(ctx, namespace); err != nil {
		return state, err
	}
	return state, nil
}

// planProjectPrune runs in the read snapshot or the existing durable command
// transaction. Resolve ownership once and apply the same explicit namespaces
// to every typed resource query and mutation.
func (s *readStore) planProjectPrune(ctx context.Context, input protocol.ProjectPrunePlanInput) (protocol.ProjectPrunePlan, error) {
	var plan protocol.ProjectPrunePlan
	if err := input.Validate(); err != nil {
		return plan, err
	}
	project, _, _, err := s.selectActiveProject(ctx, input.Selector)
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

	states := make([]projectPruneNamespaceSnapshot, 0, len(plan.Namespaces))
	sessionIDs := make(map[string]bool)
	observationIDs := make(map[int64]bool)
	boundSessions := make(map[string]bool)
	standaloneSessions := make(map[string]bool)
	for _, namespace := range plan.Namespaces {
		state, err := s.projectPruneNamespaceSnapshot(ctx, namespace)
		if err != nil {
			return plan, err
		}
		states = append(states, state)
		standaloneSessions[standaloneSessionID(namespace)] = true
		for _, session := range state.Sessions {
			sessionIDs[session.ID] = true
		}
		for _, observation := range state.Observations {
			observationIDs[observation.ID] = true
		}
		retired := make(map[string]bool, len(state.RetiredExecutions))
		for _, execution := range state.RetiredExecutions {
			retired[execution.ExecutionKey] = true
		}
		for _, execution := range state.Executions {
			if retired[execution.ExecutionKey] {
				return plan, invalidPruneBinding()
			}
			boundSessions[execution.SessionID] = true
			plan.Executions++
		}
	}
	// Reuse the controller's binding validation, including a foreign
	// namespace bound to one of the sessions being retired.
	invalid, err := s.q.ListInvalidExecutionBindings(ctx)
	if err != nil {
		return plan, err
	}
	for _, binding := range invalid {
		if slices.Contains(plan.Namespaces, binding.Project) || sessionIDs[binding.SessionID] {
			return plan, invalidPruneBinding()
		}
	}
	for _, state := range states {
		for _, review := range state.Reviews {
			if !observationIDs[review.ObservationID] {
				return plan, &protocol.Error{Code: protocol.CodeConflict, Message: "foreign memory review references project being pruned"}
			}
		}
		for _, session := range state.Sessions {
			if session.IsDeleted != 0 {
				continue
			}
			plan.Sessions++
			standalone := session.Directory == protocol.Version && !session.McpInstanceID.Valid &&
				standaloneSessions[session.ID] && !boundSessions[session.ID]
			if !session.EndedAt.Valid && !standalone {
				plan.OpenSessions++
			}
		}
		for _, observation := range state.Observations {
			if observation.IsDeleted == 0 {
				plan.Observations++
			}
		}
		for _, prompt := range state.Prompts {
			if prompt.IsDeleted == 0 {
				plan.Prompts++
			}
		}
	}
	// JSON here is only deterministic serialization for the digest of
	// typed rows; it is not an intermediate storage or domain contract.
	encoded, err := json.Marshal(states)
	if err != nil {
		return plan, err
	}
	hash := sha256.Sum256(encoded)
	plan.PlanToken = hex.EncodeToString(hash[:])
	return plan, nil
}

func invalidPruneBinding() error {
	return &protocol.Error{Code: protocol.CodeConflict, Message: "repair invalid execution bindings before project pruning"}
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
	plan, err := s.planProjectPrune(ctx, protocol.ProjectPrunePlanInput{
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
	for _, namespace := range plan.Namespaces {
		if err := q.MarkProjectPruned(ctx, namespace); err != nil {
			return result, err
		}
		if err := q.RetireProjectExecutions(ctx, namespace); err != nil {
			return result, err
		}
		executions, err := q.DeleteProjectExecutionBindings(ctx, namespace)
		if err != nil {
			return result, err
		}
		result.Executions += executions
		for _, apply := range []func(context.Context, string) error{
			q.PruneProjectObservationTags,
			q.PruneProjectSessionTags,
			q.PruneProjectReviews,
			q.PruneProjectExtensions,
		} {
			if err := apply(ctx, namespace); err != nil {
				return result, err
			}
		}
		observations, err := q.PruneProjectObservations(ctx, namespace)
		if err != nil {
			return result, err
		}
		result.Observations += observations
		prompts, err := q.PruneProjectPrompts(ctx, namespace)
		if err != nil {
			return result, err
		}
		result.Prompts += prompts
		sessions, err := q.PruneProjectSessions(ctx, namespace)
		if err != nil {
			return result, err
		}
		result.Sessions += sessions
	}
	changed, err := q.DeleteProjectByID(ctx, plan.Project.ID)
	if err != nil {
		return result, err
	}
	if changed != 1 || result.Observations != plan.Observations || result.Prompts != plan.Prompts ||
		result.Sessions != plan.Sessions || result.Executions != plan.Executions {
		return result, fmt.Errorf("project pruning affected unexpected resource counts")
	}
	result.ProjectID = plan.Project.ID
	result.Pruned = true
	return result, nil
}
