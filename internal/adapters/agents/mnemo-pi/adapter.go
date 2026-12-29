// Package mnemo_pi registers the Pi agent adapter and its event mappings.
package mnemo_pi

import (
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/mapping"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func init() {
	agents.RegisterAdapter(agents.AgentPi, agents.BaseDirectAdapter{
		AgentType: agents.AgentPi,
	})
	mapping.Register(mapping.AgentEventMap{
		Agent: agents.AgentPi,
		Events: []mapping.EventMapping{
			{NativeType: "session_start", MnemoType: protocol.EventExecutionStarted, PayloadContext: "directory"},
			{NativeType: "session_shutdown", MnemoType: protocol.EventExecutionClosed},
			{NativeType: "session_compact", MnemoType: protocol.EventSessionCompacted},
		},
	})
}
