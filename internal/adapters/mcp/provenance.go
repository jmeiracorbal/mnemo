package mcp

import (
	"os"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// Provenance belongs to Mnemo's MCP adapter, not to the store or to a harness.
func mcpProvenance(tool string) protocol.Provenance {
	return protocol.Provenance{
		AgentID: os.Getenv("MNEMO_AGENT"), SourceKindID: "mcp", ToolID: tool,
		ModelID: os.Getenv("MNEMO_MODEL"),
		ModelProvider: os.Getenv("MNEMO_MODEL_PROVIDER"),
		MCPClientID: os.Getenv("MNEMO_MCP_CLIENT"),
		MCPClientName: os.Getenv("MNEMO_MCP_CLIENT_NAME"),
		MCPClientVersion: os.Getenv("MNEMO_MCP_CLIENT_VERSION"),
		MCPTransport: "stdio",
	}
}
