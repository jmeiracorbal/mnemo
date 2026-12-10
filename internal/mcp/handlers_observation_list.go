package mcp

import (
	"context"
	"encoding/json"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func handleListObservations(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		raw, ok := req.GetArguments()["input"].(string)
		if !ok {
			return mcp.NewToolResultError("input must be a JSON observation.list object"), nil
		}
		input, err := protocol.DecodeObservationListInput([]byte(raw))
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		page, err := s.ListObservations(ctx, input)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		encoded, err := json.Marshal(page)
		if err != nil {
			return nil, err
		}
		return mcp.NewToolResultText(string(encoded)), nil
	}
}
