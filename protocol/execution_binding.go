package protocol

// ExecutionBindingProblem identifies an inconsistent persisted association.
// RepairSessionID is present only when an existing canonical session can be
// selected without moving memories or guessing native identity.
type ExecutionBindingProblem struct {
	ProjectID       string `json:"project_id"`
	ExecutionKey    string `json:"execution_key"`
	SessionID       string `json:"session_id"`
	RepairSessionID string `json:"repair_session_id,omitempty"`
	Reason          string `json:"reason"`
}

type ExecutionBindingsCheckOutput struct {
	Problems []ExecutionBindingProblem `json:"problems"`
}

type ExecutionBindingsRepairOutput struct {
	Repaired  int `json:"repaired"`
	Remaining int `json:"remaining"`
}
