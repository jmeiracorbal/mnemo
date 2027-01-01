package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// projectOwner resolves the authoritative consolidation relation. A project
// that has never been consolidated owns its own namespace, including a new
// identity that has not yet been registered. Only an explicit relation
// authorizes ownership of a different project's resources.
func projectOwner(ctx context.Context, q readQueries, project string) (string, error) {
	owner, err := q.GetProjectOwner(ctx, project)
	if err == sql.ErrNoRows {
		return project, nil
	}
	if err != nil {
		return "", err
	}
	return owner, nil
}

func (s *readStore) checkProjectOwnership(ctx context.Context, input protocol.ProjectOwnershipCheckInput) error {
	if err := input.Validate(); err != nil {
		return err
	}
	// The protocol query runs inside the controller's read snapshot.
	q := s.q
	owner, err := projectOwner(ctx, q, input.ProjectID)
	if err != nil {
		return err
	}
	referenceOwner, err := projectOwner(ctx, q, input.ReferenceProjectID)
	if err != nil {
		return err
	}
	if owner != referenceOwner {
		return &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "observation reference does not belong to the validated project"}
	}
	return requireActiveExecutionProject(ctx, q, owner)
}

func (s *Store) EnsureProject(ctx context.Context, id, name string) error {
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	if id == "" {
		return fmt.Errorf("project id must not be empty")
	}
	if name == "" {
		name = id
	}
	return s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		if err := q.EnsureProject(ctx, dbgen.EnsureProjectParams{ID: id, Name: name}); err != nil {
			return err
		}
		return requireActiveExecutionProject(ctx, q, id)
	})
}

func (s *Store) ensureProjectTx(ctx context.Context, tx WriteTransaction, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	q := tx.writeQueries()
	if err := q.EnsureProject(ctx, dbgen.EnsureProjectParams{ID: id, Name: id}); err != nil {
		return err
	}
	return requireActiveExecutionProject(ctx, q, id)
}

func (s *readStore) GetProjectByID(ctx context.Context, id string) (*Project, error) {
	p, err := s.q.GetProjectByID(ctx, id)
	if err == sql.ErrNoRows {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &Project{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt}, nil
}

func (s *readStore) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.q.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	projects := make([]Project, 0, len(rows))
	for _, p := range rows {
		projects = append(projects, Project{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt})
	}
	return projects, nil
}

func (s *readStore) ListProjectSummaries(ctx context.Context) ([]ProjectSummary, error) {
	rows, err := s.q.ListProjectSummaries(ctx)
	if err != nil {
		return nil, err
	}
	projects := make([]ProjectSummary, 0, len(rows))
	for _, p := range rows {
		projects = append(projects, ProjectSummary{
			ID:               p.ID,
			Name:             p.Name,
			CreatedAt:        p.CreatedAt,
			Directory:        p.Directory,
			SessionCount:     int(p.SessionCount),
			ObservationCount: int(p.ObservationCount),
			PromptCount:      int(p.PromptCount),
			LastSeenAt:       p.LastSeenAt,
		})
	}
	return projects, nil
}

func (s *readStore) BuildProjectMergePlan(ctx context.Context, from, to string) (*ProjectMergePlan, error) {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if from == "" {
		return nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "source project must not be empty"}
	}
	if to == "" {
		return nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "destination project must not be empty"}
	}
	if from == to {
		return nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "source and destination projects must differ"}
	}

	projects, err := s.ListProjectSummaries(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]ProjectSummary, len(projects))
	for _, project := range projects {
		byID[project.ID] = project
	}
	// An absent project is a definitive domain result for this request.
	// The typed error is recorded instead of retrying an invalid merge.
	source, ok := byID[from]
	if !ok {
		return nil, &protocol.Error{Code: protocol.CodeNotFound, Message: fmt.Sprintf("source project %q not found", from)}
	}
	destination, ok := byID[to]
	if !ok {
		return nil, &protocol.Error{Code: protocol.CodeNotFound, Message: fmt.Sprintf("destination project %q not found", to)}
	}

	q := s.q
	observations, err := q.CountObservationProjectRows(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("count source observations: %w", err)
	}
	sessions, err := q.CountSessionProjectRows(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("count source sessions: %w", err)
	}
	prompts, err := q.CountPromptProjectRows(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("count source prompts: %w", err)
	}
	sourceProjectRows, err := q.CountProjectRows(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("count source project metadata: %w", err)
	}

	return &ProjectMergePlan{
		From:                    source,
		To:                      destination,
		Observations:            observations,
		Sessions:                sessions,
		Prompts:                 prompts,
		SourceProjectRows:       sourceProjectRows,
		WillDeleteSourceProject: sourceProjectRows > 0,
	}, nil
}

// consolidateProjectsTx is the single ownership transition shared by explicit
// consolidation and legacy identity migration. The execution namespace and
// historical delivery ledgers are immutable; sessions carry current ownership.
func consolidateProjectsTx(ctx context.Context, q *dbgen.Queries, from, to string) (int64, bool, error) {
	sessionConflict, err := q.ProjectConsolidationSessionConflict(ctx, dbgen.ProjectConsolidationSessionConflictParams{Source: from, Destination: to})
	if err != nil {
		return 0, false, err
	}
	topicConflict, err := q.ProjectConsolidationTopicConflict(ctx, dbgen.ProjectConsolidationTopicConflictParams{Source: from, Destination: to})
	if err != nil {
		return 0, false, err
	}
	if sessionConflict || topicConflict {
		return 0, false, &protocol.Error{Code: protocol.CodeConflict, Reason: protocol.ConflictIdentityExists, Message: "project consolidation would create conflicting session or topic identities"}
	}
	// Do not authorize a previously inconsistent execution association as
	// part of an unrelated project consolidation.
	invalid, err := q.ListInvalidExecutionBindings(ctx)
	if err != nil {
		return 0, false, err
	}
	for _, binding := range invalid {
		owner, err := projectOwner(ctx, q, binding.Project)
		if err != nil {
			return 0, false, err
		}
		if owner == from || owner == to {
			return 0, false, &protocol.Error{Code: protocol.CodeConflict, Message: "repair invalid execution bindings before project consolidation"}
		}
	}
	updated, err := q.RenameSessionProject(ctx, dbgen.RenameSessionProjectParams{NewName: to, OldName: from})
	if err != nil {
		return 0, false, err
	}
	if err := q.MoveProjectConsolidations(ctx, dbgen.MoveProjectConsolidationsParams{Destination: to, Source: from}); err != nil {
		return 0, false, err
	}
	if err := q.InsertProjectConsolidation(ctx, dbgen.InsertProjectConsolidationParams{SourceID: from, OwnerID: to}); err != nil {
		return 0, false, err
	}
	deleted, err := q.DeleteProjectByID(ctx, from)
	return updated, deleted > 0, err
}

func (s *Store) MergeProjects(ctx context.Context, from, to string) (*ProjectMergeResult, error) {
	var result *ProjectMergeResult
	err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		transactional := s.transactionStore(tx)
		plan, err := transactional.BuildProjectMergePlan(ctx, from, to)
		if err != nil {
			return err
		}
		updated, deleted, err := consolidateProjectsTx(ctx, transactional.q, plan.From.ID, plan.To.ID)
		if err != nil {
			return err
		}
		result = &ProjectMergeResult{
			Plan: *plan, Merged: true, ObservationsUpdated: plan.Observations,
			PromptsUpdated: plan.Prompts, SessionsUpdated: updated, SourceProjectDeleted: deleted,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// selectActiveProject resolves an explicit selector against the same snapshot
// used by administrative planning operations.
func (s *readStore) selectActiveProject(ctx context.Context, selector ProjectRenameSelector) (ProjectSummary, string, string, error) {
	selector.ID = strings.TrimSpace(selector.ID)
	selector.Path = strings.TrimSpace(selector.Path)
	if (selector.ID == "") == (selector.Path == "") {
		return ProjectSummary{}, "", "", &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "select exactly one project with id or path"}
	}

	projects, err := s.ListProjectSummaries(ctx)
	if err != nil {
		return ProjectSummary{}, "", "", err
	}

	var project ProjectSummary
	selectorName := "id"
	selectorValue := selector.ID
	if selector.ID != "" {
		found := false
		for _, candidate := range projects {
			if candidate.ID == selector.ID {
				project = candidate
				found = true
				break
			}
		}
		if !found {
			return ProjectSummary{}, "", "", &protocol.Error{Code: protocol.CodeNotFound, Message: fmt.Sprintf("project %q not found", selector.ID)}
		}
	} else {
		selectorName = "path"
		selectorValue = normalizeProjectPath(selector.Path)
		var matches []ProjectSummary
		for _, candidate := range projects {
			if normalizeProjectPath(candidate.Directory) == selectorValue {
				matches = append(matches, candidate)
			}
		}
		switch len(matches) {
		case 0:
			return ProjectSummary{}, "", "", &protocol.Error{Code: protocol.CodeNotFound, Message: fmt.Sprintf("project path %q not found", selector.Path)}
		case 1:
			project = matches[0]
		default:
			ids := make([]string, 0, len(matches))
			for _, match := range matches {
				ids = append(ids, match.ID)
			}
			return ProjectSummary{}, "", "", &protocol.Error{Code: protocol.CodeConflict, Message: fmt.Sprintf("project path %q matches multiple projects: %s", selector.Path, strings.Join(ids, ", "))}
		}
	}

	return project, selectorName, selectorValue, nil
}

func (s *readStore) BuildProjectRenamePlan(ctx context.Context, selector ProjectRenameSelector, newName string) (*ProjectRenamePlan, error) {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return nil, fmt.Errorf("project name must not be empty")
	}

	project, selectorName, selectorValue, err := s.selectActiveProject(ctx, selector)
	if err != nil {
		return nil, err
	}

	return &ProjectRenamePlan{
		Project:       project,
		Selector:      selectorName,
		SelectorValue: selectorValue,
		NewName:       newName,
		WillChange:    project.Name != newName,
	}, nil
}

func (s *Store) RenameProject(ctx context.Context, selector ProjectRenameSelector, newName string) (*ProjectRenameResult, error) {
	plan, err := s.BuildProjectRenamePlan(ctx, selector, newName)
	if err != nil {
		return nil, err
	}
	result := &ProjectRenameResult{Plan: *plan, Renamed: plan.WillChange}
	if !plan.WillChange {
		return result, nil
	}
	if err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		return tx.writeQueries().UpsertProjectName(ctx, dbgen.UpsertProjectNameParams{
			ID: plan.Project.ID, Name: plan.NewName,
		})
	}); err != nil {
		return nil, fmt.Errorf("rename project metadata: %w", err)
	}
	return result, nil
}

func normalizeProjectPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

func (s *Store) MigrateProject(ctx context.Context, oldName, newName string) (*MigrateResult, error) {
	if oldName == "" || newName == "" || oldName == newName {
		return &MigrateResult{}, nil
	}
	result := &MigrateResult{}
	err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		oldOwner, err := projectOwner(ctx, q, oldName)
		if err != nil {
			return err
		}
		newOwner, err := projectOwner(ctx, q, newName)
		if err != nil {
			return err
		}
		if oldOwner == newOwner {
			return nil
		}
		if oldOwner != oldName {
			return &protocol.Error{Code: protocol.CodeConflict, Message: "legacy identity already belongs to another project"}
		}
		_, err = q.GetProjectByID(ctx, oldName)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.ensureProjectTx(ctx, tx, newOwner); err != nil {
			return err
		}
		result.ObservationsUpdated, err = q.CountObservationProjectRows(ctx, oldName)
		if err != nil {
			return err
		}
		result.PromptsUpdated, err = q.CountPromptProjectRows(ctx, oldName)
		if err != nil {
			return err
		}
		result.SessionsUpdated, _, err = consolidateProjectsTx(ctx, q, oldName, newOwner)
		if err != nil {
			return err
		}
		result.Migrated = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
