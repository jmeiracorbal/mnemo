package store

import (
	"context"
	"database/sql"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func canonicalExecutionSessionID(executionKey string) string {
	return "execution-" + executionKey
}

// executionBindingProblems evaluates the same rules for diagnosis and repair.
// All reads use the caller's transaction snapshot.
func executionBindingProblems(ctx context.Context, q *dbgen.Queries) ([]protocol.ExecutionBindingProblem, error) {
	rows, err := q.ListInvalidExecutionBindings(ctx)
	if err != nil {
		return nil, err
	}
	problems := make([]protocol.ExecutionBindingProblem, 0, len(rows))
	for _, row := range rows {
		problem := protocol.ExecutionBindingProblem{
			ProjectID: row.Project, ExecutionKey: row.ExecutionKey, SessionID: row.SessionID,
		}
		candidate := canonicalExecutionSessionID(row.ExecutionKey)
		switch {
		case candidate == row.SessionID:
			problem.Reason = "canonical_session_invalid"
		default:
			_, err := q.GetProjectByID(ctx, row.Project)
			if err == sql.ErrNoRows {
				problem.Reason = "project_inactive"
			} else if err != nil {
				return nil, err
			} else {
				session, err := q.GetSessionPayload(ctx, candidate)
				switch {
				case err == sql.ErrNoRows:
					problem.Reason = "canonical_session_missing"
				case err != nil:
					return nil, err
				case session.Project != row.Project || session.IsDeleted != 0:
					problem.Reason = "canonical_session_invalid"
				default:
					bound, err := q.ExecutionSessionBound(ctx, candidate)
					if err != nil {
						return nil, err
					}
					if bound {
						problem.Reason = "canonical_session_already_bound"
					} else {
						problem.RepairSessionID = candidate
						problem.Reason = "canonical_session_available"
					}
				}
			}
		}
		problems = append(problems, problem)
	}
	return problems, nil
}

func (s *Store) checkExecutionBindings(ctx context.Context) (protocol.ExecutionBindingsCheckOutput, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return protocol.ExecutionBindingsCheckOutput{}, err
	}
	defer tx.Rollback()
	problems, err := executionBindingProblems(ctx, s.q.WithTx(tx))
	return protocol.ExecutionBindingsCheckOutput{Problems: problems}, err
}

// repairExecutionBindings is dispatched only as a durable command. Recompute
// eligibility inside its transaction rather than trusting a diagnostic snapshot.
// A closed canonical session is still a valid historical identity for delayed
// events. Never create sessions, move observations, or edit the event ledger.
func (s *Store) repairExecutionBindings(ctx context.Context) (protocol.ExecutionBindingsRepairOutput, error) {
	var result protocol.ExecutionBindingsRepairOutput
	err := s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		problems, err := executionBindingProblems(ctx, q)
		if err != nil {
			return err
		}
		for _, problem := range problems {
			if problem.RepairSessionID == "" {
				result.Remaining++
				continue
			}
			if err := q.BindExecutionSessionKey(ctx, dbgen.BindExecutionSessionKeyParams{
				Project: problem.ProjectID, ExecutionKey: problem.ExecutionKey, SessionID: problem.RepairSessionID,
			}); err != nil {
				return err
			}
			result.Repaired++
		}
		return nil
	})
	return result, err
}
