// Package mnemo_cursor registers the Cursor agent adapter.
package mnemo_cursor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
)

const (
	credentialArgument = "_mnemo_credential"
	toolPrefix         = "MCP:"
)

// cursorAdapter reads the native identity from Cursor's hook payloads.
// Cursor does not send it to MCP servers, so the preToolUse hook attaches it
// to each session-associated tool call as a signed credential.
type cursorAdapter struct{ agents.BaseJSONAdapter }

var _ agents.CredentialAdapter = cursorAdapter{}

func (cursorAdapter) CredentialArgument() string { return credentialArgument }

func (a cursorAdapter) ParseToolCallHook(payload []byte) (agents.HookToolCall, error) {
	var input struct {
		ConversationID string          `json:"conversation_id"`
		ToolName       string          `json:"tool_name"`
		ToolInput      json.RawMessage `json:"tool_input"`
		WorkspaceRoots []string        `json:"workspace_roots"`
	}
	if err := json.Unmarshal(payload, &input); err != nil {
		return agents.HookToolCall{}, errors.New("cursor hook payload is not valid JSON")
	}
	if strings.TrimSpace(input.ConversationID) == "" || strings.TrimSpace(input.ConversationID) != input.ConversationID {
		return agents.HookToolCall{}, errors.New("cursor hook payload requires a conversation_id")
	}
	action := strings.TrimPrefix(input.ToolName, toolPrefix)
	if action == input.ToolName || strings.TrimSpace(action) == "" {
		return agents.HookToolCall{}, errors.New("cursor hook payload requires an MCP tool_name")
	}
	if len(input.WorkspaceRoots) == 0 {
		return agents.HookToolCall{}, errors.New("cursor hook payload requires workspace_roots")
	}
	workspace := input.WorkspaceRoots[0]
	if !filepath.IsAbs(workspace) {
		return agents.HookToolCall{}, errors.New("cursor workspace_roots must be an absolute path")
	}
	if info, err := os.Stat(workspace); err != nil || !info.IsDir() {
		return agents.HookToolCall{}, errors.New("cursor workspace_roots must be an existing directory")
	}
	arguments := map[string]any{}
	if len(input.ToolInput) > 0 && string(input.ToolInput) != "null" {
		if err := json.Unmarshal(input.ToolInput, &arguments); err != nil {
			return agents.HookToolCall{}, errors.New("cursor hook tool_input must be a JSON object")
		}
	}
	return agents.HookToolCall{
		NativeID: input.ConversationID, Action: action, Workspace: workspace, Arguments: arguments,
	}, nil
}

func (a cursorAdapter) CredentialHookResponse(call agents.HookToolCall, credential string) ([]byte, error) {
	updated := make(map[string]any, len(call.Arguments)+1)
	for key, value := range call.Arguments {
		updated[key] = value
	}
	// Any value the model supplied for the reserved argument is replaced.
	updated[credentialArgument] = credential
	return json.Marshal(map[string]any{"permission": "allow", "updated_input": updated})
}

func (cursorAdapter) DenyHookResponse(reason string) []byte {
	out, _ := json.Marshal(map[string]any{"permission": "deny", "user_message": reason})
	return out
}

func init() {
	agents.RegisterAdapter(agents.AgentCursor, cursorAdapter{
		BaseJSONAdapter: agents.BaseJSONAdapter{AgentType: agents.AgentCursor, Field: "conversation_id"},
	})
}
