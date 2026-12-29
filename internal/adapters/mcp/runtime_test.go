package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	gomcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type recordingSessionBackend struct {
	MemoryBackend
	sessionID string
	resolved  protocol.SessionResolveInput
	calls     int
}

func (b *recordingSessionBackend) ResolveSession(_ context.Context, _ string, input protocol.SessionResolveInput) (string, error) {
	b.resolved = input
	b.calls++
	return b.sessionID, nil
}

func TestRuntimeUsesCodexToolCallSessionIdentity(t *testing.T) {
	runtime := Runtime{agent: agents.AgentCodex}
	var request gomcp.CallToolRequest
	if err := json.Unmarshal([]byte(`{
		"params": {
			"name": "mem_save",
			"_meta": {
				"x-codex-turn-metadata": {
					"session_id": "codex-session",
					"thread_id": "codex-session"
				}
			}
		}
	}`), &request); err != nil {
		t.Fatalf("decode Codex tools/call: %v", err)
	}
	identity, binds, _, err := runtime.executionIdentity("project-codex", request)
	if err != nil {
		t.Fatal(err)
	}
	if !binds {
		t.Fatal("Codex tools/call identity did not require an execution binding")
	}
	want, err := domain.NewExecutionIdentity(string(agents.AgentCodex), "project-codex", "codex-session")
	if err != nil {
		t.Fatal(err)
	}
	if identity != want {
		t.Fatalf("identity = %#v, want %#v", identity, want)
	}
}

func TestRuntimeRejectsCodexToolCallWithoutSessionIdentity(t *testing.T) {
	runtime := Runtime{agent: agents.AgentCodex}
	_, binds, _, err := runtime.executionIdentity("project-codex", gomcp.CallToolRequest{})
	if !binds {
		t.Fatal("Codex tools/call did not require an execution binding")
	}
	if err == nil {
		t.Fatal("Codex tools/call without metadata was accepted")
	}
}

func TestRuntimeUsesClaudeCodeEnvironmentSessionIdentity(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SESSION_ID", "claude-session")
	runtime := Runtime{agent: agents.AgentClaudeCode}
	identity, binds, _, err := runtime.executionIdentity("project-claude", gomcp.CallToolRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !binds {
		t.Fatal("Claude Code environment carrier did not require an execution binding")
	}
	want, err := domain.NewExecutionIdentity(string(agents.AgentClaudeCode), "project-claude", "claude-session")
	if err != nil {
		t.Fatal(err)
	}
	if identity != want {
		t.Fatalf("identity = %#v, want %#v", identity, want)
	}
}

func TestRuntimeResolvesClaudeCodeIdentityInOneCommand(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SESSION_ID", "claude-session")
	runtime := Runtime{instanceID: "mcp-instance", pid: 1, agent: agents.AgentClaudeCode}
	backend := &recordingSessionBackend{sessionID: "mcp-session"}
	session, err := runtime.resolveSession(context.Background(), backend, "project-claude", "/workspace", gomcp.CallToolRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if session.ID != "mcp-session" {
		t.Fatalf("session ID = %q", session.ID)
	}
	want := protocol.SessionResolveInput{
		ProjectID: "project-claude", Directory: "/workspace", InstanceID: "mcp-instance", PID: 1,
		AgentID: string(agents.AgentClaudeCode), NativeID: "claude-session",
	}
	if backend.calls != 1 || backend.resolved != want {
		t.Fatalf("resolution = %+v (%d calls), want %+v", backend.resolved, backend.calls, want)
	}
}

func TestRuntimeRejectsClaudeCodeWithoutEnvironmentSessionIdentity(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	runtime := Runtime{agent: agents.AgentClaudeCode}
	_, binds, _, err := runtime.executionIdentity("project-claude", gomcp.CallToolRequest{})
	if !binds {
		t.Fatal("Claude Code environment carrier did not require an execution binding")
	}
	if err == nil {
		t.Fatal("Claude Code without CLAUDE_CODE_SESSION_ID was accepted")
	}
}

func TestRuntimeResolvesOpenCodePerRequestIdentity(t *testing.T) {
	runtime := Runtime{instanceID: "shared-instance", pid: 1, agent: agents.AgentOpenCode}
	backend := &recordingSessionBackend{sessionID: "resolved"}
	for _, nativeID := range []string{"session-a", "session-b", "session-a"} {
		var request gomcp.CallToolRequest
		body, err := json.Marshal(map[string]any{
			"params": map[string]any{
				"name":      "mem_save",
				"arguments": map[string]any{"ai.opencode/sessionID": "unverified"},
				"_meta":     map[string]any{"ai.opencode/sessionID": nativeID},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Fatal(err)
		}
		if _, err := runtime.resolveSession(context.Background(), backend, "project-opencode", "/workspace", request); err != nil {
			t.Fatal(err)
		}
		if backend.resolved.NativeID != nativeID || backend.resolved.AgentID != string(agents.AgentOpenCode) ||
			backend.resolved.InstanceID != runtime.instanceID {
			t.Fatalf("request identity was not preserved: %+v", backend.resolved)
		}
	}
	if _, err := runtime.resolveSession(context.Background(), backend, "project-opencode", "/workspace", gomcp.CallToolRequest{}); err == nil || backend.calls != 3 {
		t.Fatalf("missing metadata reached controller: %v, %d calls", err, backend.calls)
	}
}

func TestRuntimeDoesNotExposeSessionWritesWithoutCarrier(t *testing.T) {
	t.Setenv("MNEMO_AGENT", string(agents.AgentPi))
	srv, runtime, err := NewServerWithRuntime(nil, "test", ResolveTools("agent"))
	if err != nil {
		t.Fatal(err)
	}
	tools := srv.ListTools()
	for _, name := range []string{"mem_save", "mem_save_prompt", "mem_session_summary", "mem_capture_passive"} {
		if _, ok := tools[name]; ok {
			t.Fatalf("session-dependent tool registered without identity: %s", name)
		}
	}
	for _, name := range []string{"mem_search", "mem_context", "mem_get_observation", "mem_doctor"} {
		if _, ok := tools[name]; !ok {
			t.Fatalf("independent tool lost: %s", name)
		}
	}
	backend := &recordingSessionBackend{}
	if _, err := runtime.resolveSession(context.Background(), backend, "project-pi", "/workspace", gomcp.CallToolRequest{}); err == nil || backend.calls != 0 {
		t.Fatalf("unverified identity reached controller: %v, %d calls", err, backend.calls)
	}
}

func TestRuntimeRejectsArgumentIdentityWithoutVerifiedCarrier(t *testing.T) {
	for _, agent := range []agents.Agent{agents.AgentCodex, agents.AgentOpenCode, agents.AgentCursor} {
		t.Run(string(agent), func(t *testing.T) {
			runtime := Runtime{instanceID: "shared-instance", pid: 1, agent: agent}
			var req gomcp.CallToolRequest
			if err := json.Unmarshal([]byte(`{
				"params": {
					"name": "mem_save",
					"arguments": {
						"session_id": "unverified",
						"conversation_id": "unverified",
						"ai.opencode/sessionID": "unverified",
						"x-codex-turn-metadata": {"session_id": "unverified"}
					}
				}
			}`), &req); err != nil {
				t.Fatal(err)
			}
			backend := &recordingSessionBackend{}
			if _, err := runtime.resolveSession(context.Background(), backend, "project", "/workspace", req); err == nil || backend.calls != 0 {
				t.Fatalf("unverified argument reached controller: %v, %d calls", err, backend.calls)
			}
		})
	}
}

func credentialRuntime(t *testing.T) (*server.MCPServer, *Runtime, *requestauth.Signer, func(name string, args map[string]any) gomcp.CallToolRequest) {
	t.Helper()
	dataDir := t.TempDir()
	if _, err := requestauth.EnsureKey(dataDir); err != nil {
		t.Fatal(err)
	}
	return credentialRuntimeAt(t, dataDir)
}

// credentialRuntimeAt starts another MCP process that shares dataDir's key.
func credentialRuntimeAt(t *testing.T, dataDir string) (*server.MCPServer, *Runtime, *requestauth.Signer, func(name string, args map[string]any) gomcp.CallToolRequest) {
	t.Helper()
	key, err := requestauth.LoadKey(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := requestauth.NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MNEMO_AGENT", string(agents.AgentCursor))
	srv, runtime, err := NewServerWithRuntime(nil, "test", ResolveTools("agent"), WithRequestAuth(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	request := func(name string, args map[string]any) gomcp.CallToolRequest {
		raw, err := json.Marshal(map[string]any{"params": map[string]any{"name": name, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		var req gomcp.CallToolRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatal(err)
		}
		return req
	}
	return srv, runtime, signer, request
}

func signedArgs(t *testing.T, signer *requestauth.Signer, nativeID, project, tool string, args map[string]any) map[string]any {
	t.Helper()
	token, err := signer.Sign(nativeID, requestauth.Request{
		Agent: string(agents.AgentCursor), Project: project, Action: tool, Arguments: args, Omit: []string{"_mnemo_credential"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{"_mnemo_credential": token}
	for key, value := range args {
		out[key] = value
	}
	return out
}

func TestRuntimeResolvesCursorIdentityFromSignedCredential(t *testing.T) {
	srv, runtime, signer, request := credentialRuntime(t)
	for _, name := range []string{"mem_save", "mem_save_prompt", "mem_session_summary", "mem_capture_passive"} {
		tool, ok := srv.ListTools()[name]
		if !ok {
			t.Fatalf("missing tool: %s", name)
		}
		raw, _ := json.Marshal(tool.Tool)
		var schema struct {
			InputSchema struct{ Properties map[string]any }
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		if _, ok := schema.InputSchema.Properties["_mnemo_credential"]; !ok {
			t.Fatalf("missing credential argument in %s schema", name)
		}
	}
	backend := &recordingSessionBackend{sessionID: "resolved"}
	for i, nativeID := range []string{"conversation-a", "conversation-b", "conversation-a"} {
		args := map[string]any{"project": "project", "title": "call-" + string(rune('0'+i))}
		req := request("mem_save", signedArgs(t, signer, nativeID, "project", "mem_save", args))
		if _, err := runtime.resolveSession(context.Background(), backend, "project", "/workspace", req); err != nil {
			t.Fatal(err)
		}
		if backend.resolved.NativeID != nativeID || backend.resolved.AgentID != string(agents.AgentCursor) || backend.resolved.InstanceID != runtime.instanceID {
			t.Fatalf("identity not preserved: %+v", backend.resolved)
		}
	}
	if backend.calls != 3 {
		t.Fatalf("calls = %d, want 3", backend.calls)
	}
}

func TestRuntimeRejectsCursorCallsWithoutAValidCredential(t *testing.T) {
	_, runtime, signer, request := credentialRuntime(t)
	args := map[string]any{"project": "project", "title": "t"}
	signed := func() map[string]any { return signedArgs(t, signer, "conversation-a", "project", "mem_save", args) }

	replayed := request("mem_save", signed())
	cases := map[string]struct {
		req     gomcp.CallToolRequest
		project string
		priming bool
	}{
		"missing":           {req: request("mem_save", args), project: "project"},
		"unsigned identity": {req: request("mem_save", map[string]any{"project": "project", "title": "t", "_mnemo_credential": "conversation-a"}), project: "project"},
		"tampered args": {req: request("mem_save", func() map[string]any {
			a := signed()
			a["title"] = "changed after signing"
			return a
		}()), project: "project"},
		"other tool":    {req: request("mem_session_summary", signed()), project: "project"},
		"other project": {req: request("mem_save", signed()), project: "another-project"},
		"replay":        {req: replayed, project: "project", priming: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			backend := &recordingSessionBackend{}
			if tc.priming {
				if _, err := runtime.resolveSession(context.Background(), backend, tc.project, "/workspace", tc.req); err != nil {
					t.Fatal(err)
				}
				backend.calls = 0
			}
			if _, err := runtime.resolveSession(context.Background(), backend, tc.project, "/workspace", tc.req); err == nil || backend.calls != 0 {
				t.Fatalf("invalid credential reached controller: %v, %d calls", err, backend.calls)
			}
		})
	}
}

func TestRuntimeStartupRequiresKeyOnlyForCredentialAgents(t *testing.T) {
	empty := t.TempDir()
	t.Setenv("MNEMO_AGENT", string(agents.AgentCursor))
	if _, _, err := NewServerWithRuntime(nil, "test", ResolveTools("agent"), WithRequestAuth(empty)); !errors.Is(err, requestauth.ErrKeyMissing) {
		t.Fatalf("missing key must stop a credential agent: %v", err)
	}
	if _, _, err := NewServerWithRuntime(nil, "test", ResolveTools("agent")); err == nil {
		t.Fatal("a credential agent must not start without request authentication")
	}
	t.Setenv("MNEMO_AGENT", string(agents.AgentCodex))
	if _, _, err := NewServerWithRuntime(nil, "test", ResolveTools("agent"), WithRequestAuth(empty)); err != nil {
		t.Fatalf("other agents must not need the key: %v", err)
	}
}

func TestRequestIDsDeriveFromTheVerifiedNonce(t *testing.T) {
	dataDir := t.TempDir()
	if _, err := requestauth.EnsureKey(dataDir); err != nil {
		t.Fatal(err)
	}
	_, runtime, signer, request := credentialRuntimeAt(t, dataDir)
	_, other, _, _ := credentialRuntimeAt(t, dataDir)
	args := map[string]any{"project": "project", "title": "t"}
	call := request("mem_save", signedArgs(t, signer, "conversation-a", "project", "mem_save", args))
	first, err := runtime.resolveSession(context.Background(), &recordingSessionBackend{sessionID: "s"}, "project", "/workspace", call)
	if err != nil {
		t.Fatal(err)
	}
	// The same process rejects a replay, another process with the same key
	// accepts it and derives the same keys from the nonce.
	if _, err := runtime.resolveSession(context.Background(), &recordingSessionBackend{sessionID: "s"}, "project", "/workspace", call); err == nil {
		t.Fatal("a replay in the same process must be rejected")
	}
	replayed, err := other.resolveSession(context.Background(), &recordingSessionBackend{sessionID: "s2"}, "project", "/workspace", call)
	if err != nil {
		t.Fatal(err)
	}
	if first.requestID("mem_save") != replayed.requestID("mem_save") {
		t.Fatal("a replay must derive the same key")
	}
	if first.requestID("mem_save") == first.requestID("mem_save_prompt") {
		t.Fatal("operations must not share a key")
	}
	next, err := runtime.resolveSession(context.Background(), &recordingSessionBackend{sessionID: "s"}, "project", "/workspace",
		request("mem_save", signedArgs(t, signer, "conversation-a", "project", "mem_save", args)))
	if err != nil {
		t.Fatal(err)
	}
	if first.requestID("mem_save") == next.requestID("mem_save") {
		t.Fatal("distinct credentials must not share a key")
	}
}

func TestRequestIDsStayRandomWithoutAnAuthenticatedCall(t *testing.T) {
	var session resolvedSession
	first := session.requestID("mem_save")
	second := session.requestID("mem_save")
	if first == second {
		t.Fatal("agents without credentials must keep unique request keys")
	}
}
