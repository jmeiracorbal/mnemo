// Package mnemo_opencode registers the OpenCode agent adapter.
package mnemo_opencode

import (
	"errors"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
)

type openCodeAdapter struct{ agents.BaseDirectAdapter }

// ParseToolCall uses the per-request carrier implemented by OpenCode.
func (a openCodeAdapter) ParseToolCall(call agents.ToolCall, project string) (agents.Identity, error) {
	nativeID, ok := call.Metadata["ai.opencode/sessionID"].(string)
	if !ok || strings.TrimSpace(nativeID) == "" {
		return agents.Identity{}, errors.New("opencode tools/call metadata requires ai.opencode/sessionID")
	}
	return a.Identity(project, nativeID)
}

func init() {
	agents.RegisterAdapter(agents.AgentOpenCode, openCodeAdapter{
		BaseDirectAdapter: agents.BaseDirectAdapter{AgentType: agents.AgentOpenCode},
	})
}
