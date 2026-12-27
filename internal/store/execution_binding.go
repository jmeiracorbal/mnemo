package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func canonicalExecutionSessionID(executionKey string) string {
	return "execution-" + executionKey
}

func executionBindingProblems(ctx context.Context, q readQueries) ([]protocol.ExecutionBindingProblem, error) {
	rows, err := q.ListInvalidExecutionBindings(ctx)
	if err != nil {
		return nil, err
	}
	problems := make([]protocol.ExecutionBindingProblem, 0, len(rows))
	for _, row := range rows {
		problem := protocol.ExecutionBindingProblem{
			ProjectID: row.Project, ExecutionKey: row.ExecutionKey, SessionID: row.SessionID,
			IntegrationTargets: []string{}, OrphanTags: []string{},
		}
		owner, err := projectOwner(ctx, q, row.Project)
		if err != nil {
			return nil, err
		}
		source, err := q.GetSessionPayload(ctx, row.SessionID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		// Never infer ownership of a foreign session from an invalid binding.
		// The plan identifies each affected live child, not only its count.
		var observationIDs, promptIDs []int64
		if err == nil && source.Project == owner && source.IsDeleted != 0 {
			problem.OrphanSession = true
			observationIDs, err = q.ListOrphanObservationIDs(ctx, row.SessionID)
			if err != nil {
				return nil, err
			}
			promptIDs, err = q.ListOrphanPromptIDs(ctx, row.SessionID)
			if err != nil {
				return nil, err
			}
			problem.OrphanObservations = int64(len(observationIDs))
			problem.OrphanPrompts = int64(len(promptIDs))
			problem.OrphanTags, err = q.ListSessionTags(ctx, row.SessionID)
			if err != nil {
				return nil, err
			}
		}
		candidate := canonicalExecutionSessionID(row.ExecutionKey)
		_, err = q.GetProjectByID(ctx, owner)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			problem.Reason = "project_inactive"
		case err != nil:
			return nil, err
		default:
			problem.IntegrationTargets, err = q.ListIntegrationSessions(ctx, dbgen.ListIntegrationSessionsParams{
				Project: owner, CanonicalID: candidate,
			})
			if err != nil {
				return nil, err
			}
			if slices.Contains(problem.IntegrationTargets, candidate) {
				problem.Reason = "canonical_session_available"
				problem.RepairSessionID = candidate
			} else {
				problem.Reason = "canonical_session_unavailable"
			}
		}
		encoded, err := json.Marshal(struct {
			Problem        protocol.ExecutionBindingProblem
			ObservationIDs []int64
			PromptIDs      []int64
		}{problem, observationIDs, promptIDs})
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(encoded)
		problem.PlanToken = hex.EncodeToString(digest[:])
		problems = append(problems, problem)
	}
	return problems, nil
}

func (s *readStore) checkExecutionBindings(ctx context.Context) (protocol.ExecutionBindingsCheckOutput, error) {
	return withReadTransaction(ctx, s, func(reader *readStore) (protocol.ExecutionBindingsCheckOutput, error) {
		problems, err := executionBindingProblems(ctx, reader.q)
		return protocol.ExecutionBindingsCheckOutput{Problems: problems}, err
	})
}

// Resolve only the association's proven orphaned children. The source session
// already has a deletion marker; preserve it and historical resource identities.
func resolveOrphanChildren(ctx context.Context, q *dbgen.Queries, problem protocol.ExecutionBindingProblem, target string, result *protocol.ExecutionBindingsRepairOutput) error {
	if !problem.OrphanSession {
		return nil
	}
	var err error
	if target != "" {
		result.Observations, err = q.MoveOrphanObservations(ctx, dbgen.MoveOrphanObservationsParams{
			TargetID: target, SourceID: problem.SessionID,
		})
		if err != nil {
			return err
		}
		result.Prompts, err = q.MoveOrphanPrompts(ctx, dbgen.MoveOrphanPromptsParams{
			TargetID: target, SourceID: problem.SessionID,
		})
		if err != nil {
			return err
		}
		for _, tag := range problem.OrphanTags {
			if err := q.InsertSessionTag(ctx, dbgen.InsertSessionTagParams{SessionID: target, Tag: tag}); err != nil {
				return err
			}
		}
	} else {
		result.Observations, err = q.SoftDeleteOrphanObservations(ctx, problem.SessionID)
		if err != nil {
			return err
		}
		result.Prompts, err = q.SoftDeleteOrphanPrompts(ctx, problem.SessionID)
		if err != nil {
			return err
		}
	}
	return q.DeleteSessionTags(ctx, problem.SessionID)
}

// The repair command recomputes the plan under the durable command's write
// transaction. No stale diagnostic can authorize deleting or reassigning data.
func (s *Store) repairExecutionBindings(ctx context.Context, input protocol.ExecutionBindingsRepairInput) (protocol.ExecutionBindingsRepairOutput, error) {
	var result protocol.ExecutionBindingsRepairOutput
	err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		problems, err := executionBindingProblems(ctx, q)
		if err != nil {
			return err
		}
		if input.Action == "" {
			if input != (protocol.ExecutionBindingsRepairInput{}) {
				return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "automatic repair requires an empty input"}
			}
			for _, problem := range problems {
				// Moving children requires an explicit user decision, even
				// when the canonical target is known.
				if problem.RepairSessionID == "" || problem.OrphanSession {
					continue
				}
				// Earlier repairs may have consumed an eligible target.
				bound, err := q.ExecutionSessionBound(ctx, problem.RepairSessionID)
				if err != nil {
					return err
				}
				if bound {
					continue
				}
				if err := q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
					Project: problem.ProjectID, ExecutionKey: problem.ExecutionKey, SessionID: problem.RepairSessionID,
				}); err != nil {
					return err
				}
				result.Repaired++
			}
		} else {
			if input.Action != "integrate" && input.Action != "delete" {
				return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "choose integrate or delete"}
			}
			var selected *protocol.ExecutionBindingProblem
			for i := range problems {
				if problems[i].ProjectID == input.ProjectID && problems[i].ExecutionKey == input.ExecutionKey {
					selected = &problems[i]
					break
				}
			}
			if selected == nil || selected.PlanToken != input.PlanToken {
				return &protocol.Error{Code: protocol.CodeConflict, Message: "execution binding plan changed; diagnose again"}
			}
			problem := *selected
			switch input.Action {
			case "integrate":
				if !slices.Contains(problem.IntegrationTargets, input.TargetSessionID) {
					return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "select an eligible session in the same project"}
				}
				if err := resolveOrphanChildren(ctx, q, problem, input.TargetSessionID, &result); err != nil {
					return err
				}
				if err := q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
					Project: problem.ProjectID, ExecutionKey: problem.ExecutionKey, SessionID: input.TargetSessionID,
				}); err != nil {
					return err
				}
				result.Repaired++
			case "delete":
				if input.TargetSessionID != "" {
					return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "delete must not specify a target session"}
				}
				if err := resolveOrphanChildren(ctx, q, problem, "", &result); err != nil {
					return err
				}
				if err := q.RetireExecution(ctx, dbgen.RetireExecutionParams{
					Project: problem.ProjectID, ExecutionKey: problem.ExecutionKey,
				}); err != nil {
					return err
				}
				if _, err := q.DeleteExecutionBinding(ctx, dbgen.DeleteExecutionBindingParams{
					Project: problem.ProjectID, ExecutionKey: problem.ExecutionKey,
				}); err != nil {
					return err
				}
				result.Retired++
			}
		}
		remaining, err := q.ListInvalidExecutionBindings(ctx)
		if err != nil {
			return err
		}
		result.Remaining = len(remaining)
		return nil
	})
	return result, err
}

func requireActiveExecution(ctx context.Context, q readQueries, project, executionKey string) error {
	retired, err := q.ExecutionRetired(ctx, dbgen.ExecutionRetiredParams{Project: project, ExecutionKey: executionKey})
	if err != nil {
		return err
	}
	if retired {
		return &protocol.Error{Code: protocol.CodeConflict, Message: "execution has been explicitly retired"}
	}
	return requireActiveExecutionProject(ctx, q, project)
}

func requireActiveExecutionProject(ctx context.Context, q readQueries, project string) error {
	inactive, err := q.ExecutionProjectInactive(ctx, project)
	if err != nil {
		return err
	}
	if inactive {
		return &protocol.Error{Code: protocol.CodeConflict, Message: "execution project is inactive"}
	}
	return nil
}
