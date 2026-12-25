// Package mnemo_opencode registers the OpenCode agent adapter and its event mappings.
package mnemo_opencode

import (
	"errors"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/mapping"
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
	mapping.Register(mapping.AgentEventMap{
		Agent: agents.AgentOpenCode,
		Events: []mapping.EventMapping{
			{NativeType: "session.created", MnemoType: "execution.started", NativeIDPath: "info.id", PayloadContext: "directory", LifecycleAction: mapping.LifecycleActionStartSession},
			{NativeType: "session.compacted", MnemoType: "session.compacted", NativeIDPath: "info.id"},
		},
	})
}
