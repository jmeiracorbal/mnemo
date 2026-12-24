package protocol

// ExecutionBindingProblem describes an inconsistent association and its
// available resolution targets. PlanToken binds a user decision to the inspected
// state; the controller rejects decisions based on a changed plan.
type ExecutionBindingProblem struct {
	ProjectID          string   `json:"project_id"`
	ExecutionKey       string   `json:"execution_key"`
	SessionID          string   `json:"session_id"`
	RepairSessionID    string   `json:"repair_session_id,omitempty"`
	Reason             string   `json:"reason"`
	IntegrationTargets []string `json:"integration_targets"`
	OrphanSession      bool     `json:"orphan_session"`
	OrphanObservations int64    `json:"orphan_observations"`
	OrphanPrompts      int64    `json:"orphan_prompts"`
	OrphanTags         []string `json:"orphan_tags"`
	PlanToken          string   `json:"plan_token"`
}

type ExecutionBindingsCheckOutput struct {
	Problems []ExecutionBindingProblem `json:"problems"`
}

type ExecutionBindingsRepairInput struct {
	Action          string `json:"action,omitempty"`
	ProjectID       string `json:"project_id,omitempty"`
	ExecutionKey    string `json:"execution_key,omitempty"`
	PlanToken       string `json:"plan_token,omitempty"`
	TargetSessionID string `json:"target_session_id,omitempty"`
}

type ExecutionBindingsRepairOutput struct {
	Repaired     int   `json:"repaired"`
	Remaining    int   `json:"remaining"`
	Retired      int   `json:"retired"`
	Observations int64 `json:"observations"`
	Prompts      int64 `json:"prompts"`
}
