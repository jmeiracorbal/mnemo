package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const domain = "mnemo.execution.v1"

// Identity is the only cross-agent input to the event controller. NativeID is
// adapter-owned: it must come from the platform event, never a path or PID.
type Identity struct {
	Agent     Agent
	Project   string
	NativeID  string
	Execution string
}

// Capabilities describes what an adapter's platform can provide today. Every
// supported agent has an adapter; a missing platform feature is explicit here,
// never represented by a missing adapter or a guessed identity.
type Capabilities struct {
	NativeExecutionID bool
	JSONHookPayload   bool
}

// Adapter is the common contract for every agent integration.
type Adapter interface {
	Agent() Agent
	Capabilities() Capabilities
	Identity(project, nativeID string) (Identity, error)
}

// HookAdapter is implemented only by integrations whose hook payload is JSON.
type HookAdapter interface {
	Adapter
	ParseHook(payload []byte, project string) (Identity, error)
}

// ToolCall is the agent-neutral view of a single inbound MCP invocation.
// Adapters extract identity from their platform carrier. Carrier provenance
// must be verified before an integration is released.
type ToolCall struct {
	Name      string
	Metadata  map[string]any
	Arguments map[string]any
}

// ToolCallAdapter extracts the native execution identity from an individual
// MCP invocation. It must not infer identity from earlier invocations.
type ToolCallAdapter interface {
	Adapter
	ParseToolCall(call ToolCall, project string) (Identity, error)
}

// HookToolCall is what an agent's pre-tool hook reports about one tool call:
// the native execution identity, the tool being called and its arguments.
type HookToolCall struct {
	NativeID  string
	Action    string
	Workspace string
	Arguments map[string]any
}

// CredentialAdapter is implemented by integrations whose runtime lets a hook
// rewrite tool arguments, so the hook can attach a signed credential for the
// native execution identity. Implementing it is what makes the installation's
// request authentication key mandatory for the agent: its MCP server refuses
// to start without the key, setup provisions it and doctor checks it. The adapter only translates its platform's hook
// formats: signing and verification belong to the shared request
// authentication, and an unsigned or invalid credential is never accepted.
type CredentialAdapter interface {
	Adapter
	// CredentialArgument names the reserved argument that carries the credential.
	CredentialArgument() string
	// ParseToolCallHook interprets the platform's pre-tool hook payload.
	ParseToolCallHook(payload []byte) (HookToolCall, error)
	// CredentialHookResponse encodes the hook output that forwards the original
	// arguments together with the credential.
	CredentialHookResponse(call HookToolCall, credential string) ([]byte, error)
	// DenyHookResponse encodes the hook output that rejects the call.
	DenyHookResponse(reason string) []byte
}

// EnvironmentAdapter declares the process environment variable through which
// an agent supplies its native execution identity to its MCP child process.
type EnvironmentAdapter interface {
	Adapter
	NativeIDEnvironmentVariable() string
}

// BaseJSONAdapter provides a reusable base for agents whose hook payloads are
// JSON objects. Agent sub-packages embed this and extend it with their specific
// interface implementations.
type BaseJSONAdapter struct {
	AgentType Agent
	Field     string
}

func (a BaseJSONAdapter) Agent() Agent { return a.AgentType }

func (a BaseJSONAdapter) Capabilities() Capabilities {
	return Capabilities{NativeExecutionID: true, JSONHookPayload: true}
}

func (a BaseJSONAdapter) Identity(project, nativeID string) (Identity, error) {
	return DeriveIdentity(a.AgentType, project, nativeID)
}

func (a BaseJSONAdapter) ParseHook(payload []byte, project string) (Identity, error) {
	var input map[string]json.RawMessage
	if err := json.Unmarshal(payload, &input); err != nil {
		return Identity{}, fmt.Errorf("parse %s hook payload: %w", a.AgentType, err)
	}
	raw, ok := input[a.Field]
	if !ok {
		return Identity{}, fmt.Errorf("%s hook payload requires %q", a.AgentType, a.Field)
	}
	var nativeID string
	if err := json.Unmarshal(raw, &nativeID); err != nil {
		return Identity{}, fmt.Errorf("%s hook payload %q must be a string", a.AgentType, a.Field)
	}
	return a.Identity(project, nativeID)
}

// BaseDirectAdapter provides a reusable base for agents that supply their
// native ID directly through their context API (no JSON hook payload).
type BaseDirectAdapter struct {
	AgentType Agent
}

func (a BaseDirectAdapter) Agent() Agent { return a.AgentType }

func (a BaseDirectAdapter) Capabilities() Capabilities {
	return Capabilities{NativeExecutionID: true}
}

func (a BaseDirectAdapter) Identity(project, nativeID string) (Identity, error) {
	return DeriveIdentity(a.AgentType, project, nativeID)
}

// DeriveIdentity computes the deterministic opaque execution key from the
// project, agent type and native session identifier. Agent sub-packages use
// this when building their concrete Identity implementations.
func DeriveIdentity(agent Agent, project, nativeID string) (Identity, error) {
	if strings.TrimSpace(project) == "" {
		return Identity{}, errors.New("project id must not be empty")
	}
	if strings.TrimSpace(nativeID) == "" {
		return Identity{}, fmt.Errorf("%s native execution id must not be empty", agent)
	}
	h := sha256.New()
	_, _ = h.Write([]byte(domain))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(agent))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(project))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(nativeID))
	return Identity{Agent: agent, Project: project, NativeID: nativeID, Execution: hex.EncodeToString(h.Sum(nil))}, nil
}
