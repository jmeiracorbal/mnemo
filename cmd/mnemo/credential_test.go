package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-cursor"
	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
)

func credentialFixture(t *testing.T) (agents.CredentialAdapter, string, []byte) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if _, err := requestauth.EnsureKey(filepath.Join(home, ".mnemo")); err != nil {
		t.Fatal(err)
	}
	key, err := requestauth.LoadKey(filepath.Join(home, ".mnemo"))
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, ".mnemo"), []byte(`{"id":"project-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter, ok := agents.CredentialAdapterFor(agents.AgentCursor)
	if !ok {
		t.Fatal("Cursor credential adapter not registered")
	}
	return adapter, workspace, key
}

func hookPayload(t *testing.T, workspace string, input map[string]any) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"conversation_id": "conversation-1", "tool_name": "MCP:mem_save",
		"tool_input": input, "workspace_roots": []string{workspace},
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// The hook and the MCP server compute the argument digest independently; a
// credential is only usable if both agree on every kind of JSON value.
func TestHookCredentialIsAcceptedByTheMCPVerifier(t *testing.T) {
	adapter, workspace, key := credentialFixture(t)
	input := map[string]any{
		"project": "project-1", "title": "Decisión: <b>áé</b> & \"quotes\"", "count": 2, "ratio": 1.5, "big": 9007199254740993,
		"flag": true, "none": nil, "list": []any{"x", 3, map[string]any{"z": 1, "a": []any{}}},
		"nested": map[string]any{"b": "2", "a": "1"},
	}
	response, err := signToolCall(adapter, hookPayload(t, workspace, input))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Permission   string         `json:"permission"`
		UpdatedInput map[string]any `json:"updated_input"`
	}
	if err := json.Unmarshal(response, &out); err != nil {
		t.Fatal(err)
	}
	if out.Permission != "allow" {
		t.Fatalf("response = %s", response)
	}
	verifier, err := requestauth.NewVerifier(key, 0)
	if err != nil {
		t.Fatal(err)
	}
	credential, _ := out.UpdatedInput[adapter.CredentialArgument()].(string)
	claims, err := verifier.Verify(credential, requestauth.Request{
		Agent: "cursor", Project: "project-1", Action: "mem_save",
		Arguments: out.UpdatedInput, Omit: []string{adapter.CredentialArgument()},
	})
	if err != nil {
		t.Fatalf("the MCP side rejected the hook's credential: %v", err)
	}
	if claims.Subject != "conversation-1" {
		t.Fatalf("subject = %q", claims.Subject)
	}
}

func TestHookCredentialIsRefusedWithoutProjectOrKey(t *testing.T) {
	adapter, workspace, _ := credentialFixture(t)
	if err := os.Remove(filepath.Join(workspace, ".mnemo")); err != nil {
		t.Fatal(err)
	}
	if _, err := signToolCall(adapter, hookPayload(t, workspace, map[string]any{"title": "t"})); err == nil {
		t.Fatal("a call outside an initialized project must not be signed")
	}

	adapter, workspace, _ = credentialFixture(t)
	if err := os.Remove(filepath.Join(os.Getenv("HOME"), ".mnemo", requestauth.KeyFilename)); err != nil {
		t.Fatal(err)
	}
	if _, err := signToolCall(adapter, hookPayload(t, workspace, map[string]any{"title": "t"})); err == nil {
		t.Fatal("a call must not be signed without a provisioned key")
	}
	if _, err := signToolCall(adapter, []byte("not json")); err == nil {
		t.Fatal("an invalid hook payload must not be signed")
	}
}
