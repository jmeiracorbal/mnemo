package protocol

import (
	"encoding/hex"
	"strings"
)

// ProjectPrunePlanInput selects exactly one active project. A consolidated
// namespace is not an independent deletion target.
type ProjectPrunePlanInput struct {
	Selector ProjectSelector `json:"selector"`
}

func (input ProjectPrunePlanInput) Validate() error {
	id, path := input.Selector.ID, input.Selector.Path
	if (id == "") == (path == "") || id != strings.TrimSpace(id) || path != strings.TrimSpace(path) {
		return &Error{Code: CodeInvalidRequest, Message: "select exactly one project with id or path"}
	}
	return nil
}

// ProjectPrunePlan reports live resources that will be retired. Namespaces
// includes the owner and all explicitly consolidated identities. PlanToken
// binds approval to the controller's deterministic snapshot, not just counts.
type ProjectPrunePlan struct {
	Project      ProjectSummary `json:"project"`
	Namespaces   []string       `json:"namespaces"`
	Sessions     int64          `json:"sessions"`
	OpenSessions int64          `json:"open_sessions"`
	Executions   int64          `json:"executions"`
	Observations int64          `json:"observations"`
	Prompts      int64          `json:"prompts"`
	PlanToken    string         `json:"plan_token"`
}

type ProjectPruneInput struct {
	ProjectID string `json:"project_id"`
	PlanToken string `json:"plan_token"`
}

func (input ProjectPruneInput) Validate() error {
	token, err := hex.DecodeString(input.PlanToken)
	if input.ProjectID == "" || input.ProjectID != strings.TrimSpace(input.ProjectID) ||
		err != nil || len(token) != 32 || input.PlanToken != hex.EncodeToString(token) {
		return &Error{Code: CodeInvalidRequest, Message: "project_id and canonical plan_token are required"}
	}
	return nil
}

type ProjectPruneOutput struct {
	ProjectID    string `json:"project_id"`
	Pruned       bool   `json:"pruned"`
	Sessions     int64  `json:"sessions"`
	Executions   int64  `json:"executions"`
	Observations int64  `json:"observations"`
	Prompts      int64  `json:"prompts"`
}
