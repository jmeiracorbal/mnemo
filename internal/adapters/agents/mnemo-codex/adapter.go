// Package mnemo_codex registers the Codex agent adapter.
package mnemo_codex

import (
	"errors"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
)

type codexAdapter struct{ agents.BaseJSONAdapter }

func (a codexAdapter) ParseToolCall(call agents.ToolCall, project string) (domain.ExecutionIdentity, error) {
	raw, ok := call.Metadata["x-codex-turn-metadata"]
	if !ok {
		return domain.ExecutionIdentity{}, errors.New("codex tools/call metadata requires x-codex-turn-metadata")
	}
	turn, ok := raw.(map[string]any)
	if !ok {
		return domain.ExecutionIdentity{}, errors.New("codex tools/call x-codex-turn-metadata must be an object")
	}
	nativeID, ok := turn["session_id"].(string)
	if !ok || strings.TrimSpace(nativeID) == "" {
		return domain.ExecutionIdentity{}, errors.New("codex tools/call metadata requires session_id")
	}
	return domain.NewExecutionIdentity(string(a.Agent()), project, nativeID)
}

func init() {
	agents.RegisterAdapter(agents.AgentCodex, codexAdapter{
		BaseJSONAdapter: agents.BaseJSONAdapter{AgentType: agents.AgentCodex, Field: "session_id"},
	})
}
