// Package mapping defines the per-agent event translation contract and a
// thread-safe registry that external integrators extend via Register.
package mapping

import "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"

// EventMapping maps one native agent lifecycle event to a Mnemo durable event.
// PayloadContext is an optional hint for context-dependent payload fields:
// "directory" means include the workspace directory in the event payload.
type EventMapping struct {
	NativeType     string `json:"native_type"`
	MnemoType      string `json:"mnemo_type"`
	PayloadContext string `json:"payload_context,omitempty"`
}

// AgentEventMap is the per-agent event translation contract.
type AgentEventMap struct {
	Agent  agents.Agent   `json:"agent"`
	Events []EventMapping `json:"events"`
}
