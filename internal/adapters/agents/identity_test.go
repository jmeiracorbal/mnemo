package agents_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-claude"
	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-codex"
	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-cursor"
	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-opencode"
	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-pi"
)

func TestExecutionKeysRemainStable(t *testing.T) {
	cases := []struct {
		agent   agents.Agent
		project string
		native  string
		want    string
	}{
		{agents.AgentCodex, "project-codex", "codex-session", "d35459bf7e66fce2fc9be610afe5ac283ccebdea92d0d764fd40424ec943e3dc"},
		{agents.AgentClaudeCode, "project-claude", "claude-session", "5d71b91a4702cb6d9d60208e0bb64a868216e6db4d56db26dc7ca46018caa6ad"},
		{agents.AgentCursor, "project-cursor", "conversation-1", "f22fac9b34f0d6f9b687824e0441cba06f17c7c9d2ffb0c6deff5418cffa6341"},
		{agents.AgentOpenCode, "project-opencode", "opencode-1", "01470ab095fbaa0643282603b401f674c1cb7d3a126de31e1e1324ef7a5ad7b3"},
		{agents.AgentPi, "project-pi", "pi-1", "3d3df5c8a8ae7b360a12a69270211896a1fb7184232fb98f6af584991cc50364"},
	}
	for _, tc := range cases {
		t.Run(string(tc.agent), func(t *testing.T) {
			got, err := agents.NewIdentity(tc.agent, tc.project, tc.native)
			if err != nil {
				t.Fatal(err)
			}
			if got.Execution != tc.want || got.Agent != tc.agent || got.Project != tc.project || got.NativeID != tc.native {
				t.Fatalf("execution identity changed: %+v", got)
			}
		})
	}
}

func TestSupportsReflectsNativeIdentityCapabilities(t *testing.T) {
	cases := map[agents.Agent]bool{
		agents.AgentCodex:      true,
		agents.AgentClaudeCode: true,
		agents.AgentOpenCode:   true,
		agents.AgentPi:         true,
		agents.AgentCursor:     true,
	}
	for agent, want := range cases {
		if got := agents.Supports(agent); got != want {
			t.Errorf("Supports(%s) = %v, want %v", agent, got, want)
		}
	}
	a, _ := agents.AdapterFor(agents.AgentCursor)
	if !a.Capabilities().JSONHookPayload {
		t.Error("cursor must still declare its hook payload")
	}
}

func TestCodexMetadataIdentity(t *testing.T) {
	adapter, ok := agents.ToolCallAdapterFor(agents.AgentCodex)
	if !ok {
		t.Fatal("Codex metadata adapter was not registered")
	}
	got, err := adapter.ParseToolCall(agents.ToolCall{Metadata: map[string]any{
		"x-codex-turn-metadata": map[string]any{"session_id": "codex-session"},
	}}, "project-codex")
	if err != nil {
		t.Fatal(err)
	}
	if got.Execution != "d35459bf7e66fce2fc9be610afe5ac283ccebdea92d0d764fd40424ec943e3dc" {
		t.Fatalf("unexpected Codex execution identity: %s", got.Execution)
	}
	if _, err := adapter.ParseToolCall(agents.ToolCall{Arguments: map[string]any{"session_id": "unverified"}}, "project-codex"); err == nil {
		t.Fatal("missing Codex session ID must be rejected")
	}
}

func TestClaudeEnvironmentAndHook(t *testing.T) {
	environment, ok := agents.EnvironmentAdapterFor(agents.AgentClaudeCode)
	if !ok || environment.NativeIDEnvironmentVariable() != "CLAUDE_CODE_SESSION_ID" {
		t.Fatal("Claude environment contract changed")
	}
	hook, ok := agents.HookAdapterFor(agents.AgentClaudeCode)
	if !ok {
		t.Fatal("Claude hook adapter is missing")
	}
	got, err := hook.ParseHook([]byte("{\"session_id\":\"claude-session\"}"), "project-claude")
	if err != nil {
		t.Fatal(err)
	}
	if got.Execution != "5d71b91a4702cb6d9d60208e0bb64a868216e6db4d56db26dc7ca46018caa6ad" {
		t.Fatalf("unexpected Claude execution identity: %s", got.Execution)
	}
}

func TestOpenCodeMetadataIdentity(t *testing.T) {
	adapter, ok := agents.ToolCallAdapterFor(agents.AgentOpenCode)
	if !ok {
		t.Fatal("OpenCode metadata adapter was not registered")
	}
	got, err := adapter.ParseToolCall(agents.ToolCall{Metadata: map[string]any{"ai.opencode/sessionID": "opencode-1"}}, "project-opencode")
	if err != nil || got.Execution != "01470ab095fbaa0643282603b401f674c1cb7d3a126de31e1e1324ef7a5ad7b3" {
		t.Fatalf("OpenCode identity = %+v (%v)", got, err)
	}
	for _, meta := range []map[string]any{
		{}, {"ai.opencode/sessionID": ""}, {"ai.opencode/sessionID": " "},
		{"ai.opencode/sessionID": 42}, {"session_id": "unverified"},
	} {
		if _, err := adapter.ParseToolCall(agents.ToolCall{Metadata: meta, Arguments: map[string]any{"ai.opencode/sessionID": "unverified"}}, "project-opencode"); err == nil {
			t.Fatalf("invalid carrier accepted: %+v", meta)
		}
	}
}

func cursorCredentialAdapter(t *testing.T) agents.CredentialAdapter {
	t.Helper()
	adapter, ok := agents.CredentialAdapterFor(agents.AgentCursor)
	if !ok {
		t.Fatal("Cursor credential adapter not registered")
	}
	return adapter
}

func TestCursorCredentialHookParsing(t *testing.T) {
	adapter := cursorCredentialAdapter(t)
	workspace := t.TempDir()
	got, err := adapter.ParseToolCallHook([]byte(`{
		"conversation_id": "conversation-1", "tool_name": "MCP:mem_save",
		"tool_input": {"title": "t", "count": 2}, "workspace_roots": [` + strconv.Quote(workspace) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.NativeID != "conversation-1" || got.Action != "mem_save" || got.Workspace != workspace || got.Arguments["title"] != "t" {
		t.Fatalf("unexpected hook call: %+v", got)
	}
	identity, err := adapter.Identity("project-cursor", got.NativeID)
	want, _ := agents.NewIdentity(agents.AgentCursor, "project-cursor", "conversation-1")
	if err != nil || identity != want {
		t.Fatalf("identity = %+v (%v), want %+v", identity, err, want)
	}
}

func TestCursorCredentialHookRejectsIncompletePayloads(t *testing.T) {
	adapter := cursorCredentialAdapter(t)
	for name, payload := range map[string]string{
		"not json":              `nope`,
		"no conversation":       `{"tool_name":"MCP:mem_save","workspace_roots":["/w"]}`,
		"padded identity":       `{"conversation_id":" c ","tool_name":"MCP:mem_save","workspace_roots":["/w"]}`,
		"not an mcp tool":       `{"conversation_id":"c","tool_name":"Shell","workspace_roots":["/w"]}`,
		"empty tool":            `{"conversation_id":"c","tool_name":"MCP:","workspace_roots":["/w"]}`,
		"relative workspace":    `{"conversation_id":"c","tool_name":"MCP:mem_save","workspace_roots":["project"]}`,
		"missing workspace dir": `{"conversation_id":"c","tool_name":"MCP:mem_save","workspace_roots":["/nonexistent/mnemo-workspace"]}`,
		"no workspace":          `{"conversation_id":"c","tool_name":"MCP:mem_save"}`,
		"input not object":      `{"conversation_id":"c","tool_name":"MCP:mem_save","tool_input":"text","workspace_roots":["/w"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := adapter.ParseToolCallHook([]byte(payload)); err == nil {
				t.Fatal("incomplete payload accepted")
			}
		})
	}
}

func TestCursorCredentialHookResponses(t *testing.T) {
	adapter := cursorCredentialAdapter(t)
	call := agents.HookToolCall{Arguments: map[string]any{"title": "t", adapter.CredentialArgument(): "supplied-by-model"}}
	raw, err := adapter.CredentialHookResponse(call, "signed")
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Permission   string         `json:"permission"`
		UpdatedInput map[string]any `json:"updated_input"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	if response.Permission != "allow" || response.UpdatedInput["title"] != "t" || response.UpdatedInput[adapter.CredentialArgument()] != "signed" {
		t.Fatalf("a model-supplied credential must be replaced: %s", raw)
	}
	if call.Arguments[adapter.CredentialArgument()] != "supplied-by-model" {
		t.Fatal("the hook response must not mutate the parsed call")
	}
	var denial struct {
		Permission string `json:"permission"`
		Message    string `json:"user_message"`
	}
	if err := json.Unmarshal(adapter.DenyHookResponse("no key"), &denial); err != nil || denial.Permission != "deny" || denial.Message != "no key" {
		t.Fatalf("unexpected denial: %+v (%v)", denial, err)
	}
}

func TestSupportsReflectsVerifiedCarriers(t *testing.T) {
	for _, agent := range []agents.Agent{agents.AgentCodex, agents.AgentClaudeCode, agents.AgentOpenCode, agents.AgentPi, agents.AgentCursor} {
		if !agents.Supports(agent) {
			t.Errorf("Supports(%s) = false", agent)
		}
	}
}

func TestOnlyCursorUsesHookCredentials(t *testing.T) {
	if _, ok := agents.CredentialAdapterFor(agents.AgentCursor); !ok {
		t.Error("Cursor must use hook credentials")
	}
	for _, agent := range []agents.Agent{agents.AgentCodex, agents.AgentClaudeCode, agents.AgentOpenCode, agents.AgentPi} {
		if _, ok := agents.CredentialAdapterFor(agent); ok {
			t.Errorf("%s must not use hook credentials", agent)
		}
	}
}
