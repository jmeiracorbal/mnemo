// Package mcp implements the Model Context Protocol server for mnemo.
//
// This exposes memory tools via MCP stdio transport so any agent
// (Claude Code, OpenCode, Gemini CLI, Codex, etc.) can use mnemo's
// persistent memory just by adding it as an MCP server.
//
// Tool profiles allow agents to load only the tools they need:
//
//	mnemo mcp                    → all tools (default)
//	mnemo mcp --tools=agent      → tools for agent memory workflows and diagnostics
//	mnemo mcp --tools=admin      → tools for memory curation and inspection
//	mnemo mcp --tools=mem_save,mem_search → individual tool names
//
// Profile membership is defined in profiles.go.
package mcp

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Runtime owns one MCP stdio server process. Its per-process instance ID is
// distinct from an agent execution identity; an adapter may bind a session to
// a documented native execution ID carried by a tools/call request.
type Runtime struct {
	instanceID string
	pid        int
	agent      agents.Agent
	verifier   *requestauth.Verifier
}

// RuntimeOption configures a Runtime before its tools are registered.
type RuntimeOption func(*Runtime) error

// WithRequestAuth loads the installation's request authentication key from
// dataDir. Only agents whose adapter is a CredentialAdapter need it; for them a
// missing or unsafe key stops startup instead of weakening the check. Other
// agents are unaffected.
func WithRequestAuth(dataDir string) RuntimeOption {
	return func(r *Runtime) error {
		if _, ok := agents.CredentialAdapterFor(r.agent); !ok {
			return nil
		}
		key, err := requestauth.LoadKey(dataDir)
		if err != nil {
			return err
		}
		verifier, err := requestauth.NewVerifier(key, requestauth.DefaultWindow)
		if err != nil {
			return err
		}
		r.verifier = verifier
		return nil
	}
}

// NewServer creates an MCP server with ALL tools registered.
func NewServer(s MemoryBackend, version string) (*server.MCPServer, error) {
	return NewServerWithTools(s, version, nil)
}

// NewServerWithTools creates an MCP server registering only the tools in
// the allowlist. If allowlist is nil, all tools are registered.
// version is the binary version advertised to MCP clients; it is required.
func NewServerWithTools(s MemoryBackend, version string, allowlist map[string]bool) (*server.MCPServer, error) {
	srv, _, err := NewServerWithRuntime(s, version, allowlist)
	return srv, err
}

// NewServerWithRuntime creates an MCP server and the runtime that owns its
// sessions. Call Close after the stdio transport terminates.
func NewServerWithRuntime(s MemoryBackend, version string, allowlist map[string]bool, opts ...RuntimeOption) (*server.MCPServer, *Runtime, error) {
	if strings.TrimSpace(version) == "" {
		return nil, nil, fmt.Errorf("mcp server version is required")
	}
	agent := agents.Agent(strings.TrimSpace(os.Getenv("MNEMO_AGENT")))
	if agent != "" {
		if _, ok := agents.AdapterFor(agent); !ok {
			return nil, nil, fmt.Errorf("unknown MCP agent %q", agent)
		}
	}
	runtime := &Runtime{instanceID: uuid.NewString(), pid: os.Getpid(), agent: agent}
	for _, opt := range opts {
		if err := opt(runtime); err != nil {
			return nil, nil, fmt.Errorf("request authentication: %w", err)
		}
	}
	if _, ok := agents.CredentialAdapterFor(agent); ok && runtime.verifier == nil {
		return nil, nil, fmt.Errorf("%s requires request authentication to be configured", agent)
	}

	srv := server.NewMCPServer(
		"mnemo",
		version,
		server.WithToolCapabilities(true),
		server.WithInstructions(strings.TrimSpace(serverInstructions)),
	)

	registerTools(srv, s, allowlist, runtime)
	return srv, runtime, nil
}

// Close releases all open sessions owned by this runtime. It is safe to call
// after a read-only MCP connection that never created a session.
func (r *Runtime) Close(ctx context.Context, s MemoryBackend) error {
	return s.CloseSession(ctx, uuid.NewString(), protocol.SessionCloseInput{InstanceID: r.instanceID})
}

// sessionWriteContext verifies the call and builds the explicit execution
// context. No controller mutation takes place before the memory write.
func (r *Runtime) sessionWriteContext(project, directory string, req mcp.CallToolRequest) (sessionWriteContext, error) {
	identity, native, nonce, err := r.executionIdentity(project, req)
	if err != nil {
		return sessionWriteContext{}, err
	}
	input := protocol.SessionResolveInput{
		ProjectID: project, Directory: directory, InstanceID: r.instanceID, PID: r.pid,
	}
	if native {
		input.AgentID = identity.Agent
		input.NativeID = identity.NativeID
	}
	if err := input.Validate(); err != nil {
		return sessionWriteContext{}, err
	}
	return sessionWriteContext{Session: input, nonce: nonce}, nil
}

// supportsSessionWrites is a transport capability, not a platform exception.
func (r *Runtime) supportsSessionWrites() bool {
	if r.agent == "" {
		return true // explicitly transport-scoped MCP client
	}
	_, perCall := agents.ToolCallAdapterFor(r.agent)
	_, credential := agents.CredentialAdapterFor(r.agent)
	_, environment := agents.EnvironmentAdapterFor(r.agent)
	return perCall || credential || environment
}

// verifiedIdentity accepts a native identity only when the hook's signed
// credential matches this exact call: agent, project, tool and arguments.
func (r *Runtime) verifiedIdentity(adapter agents.CredentialAdapter, project string, req mcp.CallToolRequest) (domain.ExecutionIdentity, string, error) {
	if r.verifier == nil {
		return domain.ExecutionIdentity{}, "", fmt.Errorf("%s requires request authentication to be configured", r.agent)
	}
	argument := adapter.CredentialArgument()
	arguments := req.GetArguments()
	credential, ok := arguments[argument].(string)
	if !ok || credential == "" {
		return domain.ExecutionIdentity{}, "", fmt.Errorf("%s tool call has no credential from its hook; session-associated writes require it", r.agent)
	}
	claims, err := r.verifier.Verify(credential, requestauth.Request{
		Agent: string(r.agent), Project: project, Action: req.Params.Name,
		Arguments: arguments, Omit: []string{argument},
	})
	if err != nil {
		return domain.ExecutionIdentity{}, "", fmt.Errorf("%s credential rejected: %w", r.agent, err)
	}
	identity, err := domain.NewExecutionIdentity(string(adapter.Agent()), project, claims.Subject)
	if err != nil {
		return domain.ExecutionIdentity{}, "", err
	}
	return identity, claims.Nonce, nil
}

// sessionTool exposes only the identity argument declared by the selected
// adapter. Other tool schemas and agents are unchanged.
func (r *Runtime) sessionTool(name string, opts ...mcp.ToolOption) mcp.Tool {
	if adapter, ok := agents.CredentialAdapterFor(r.agent); ok {
		opts = append(opts, mcp.WithString(adapter.CredentialArgument(),
			mcp.Description("Reserved for the agent runtime hook; never supply a value.")))
	}
	return mcp.NewTool(name, opts...)
}

// executionIdentity returns the native identity of the call, whether the agent
// supplies one, and, for authenticated calls, the verified request nonce.
func (r *Runtime) executionIdentity(project string, req mcp.CallToolRequest) (domain.ExecutionIdentity, bool, string, error) {
	if adapter, ok := agents.CredentialAdapterFor(r.agent); ok {
		identity, nonce, err := r.verifiedIdentity(adapter, project, req)
		return identity, true, nonce, err
	}
	if adapter, ok := agents.ToolCallAdapterFor(r.agent); ok {
		call := agents.ToolCall{
			Name:      req.Params.Name,
			Arguments: req.GetArguments(),
		}
		if req.Params.Meta != nil {
			call.Metadata = req.Params.Meta.AdditionalFields
		}
		identity, err := adapter.ParseToolCall(call, project)
		if err != nil {
			return domain.ExecutionIdentity{}, true, "", err
		}
		return identity, true, "", nil
	}
	if adapter, ok := agents.EnvironmentAdapterFor(r.agent); ok {
		variable := adapter.NativeIDEnvironmentVariable()
		nativeID := strings.TrimSpace(os.Getenv(variable))
		if nativeID == "" {
			return domain.ExecutionIdentity{}, true, "", fmt.Errorf("%s requires %s", r.agent, variable)
		}
		identity, err := domain.NewExecutionIdentity(string(adapter.Agent()), project, nativeID)
		if err != nil {
			return domain.ExecutionIdentity{}, true, "", err
		}
		return identity, true, "", nil
	}
	if r.agent != "" {
		return domain.ExecutionIdentity{}, true, "", fmt.Errorf("%s has no verified MCP execution identity carrier; session-associated writes are unavailable", r.agent)
	}
	// Unclassified, explicitly configured MCP clients use the transport
	// session contract. A known agent never falls back to this identity.
	return domain.ExecutionIdentity{}, false, "", nil
}

// requestIDNamespace scopes the identifiers derived from authenticated requests.
var requestIDNamespace = uuid.NewSHA1(uuid.NameSpaceOID, []byte("mnemo.requestauth.v1"))

// sessionWriteContext carries the verified execution and request identity.
type sessionWriteContext struct {
	Session protocol.SessionResolveInput
	nonce   string
}

// requestID returns the idempotency key of one of the call's writes. When the
// call was authenticated it derives from the verified nonce and the
// operation, so a replay of the same credential in another MCP process reaches
// the controller with the same key and has no second effect. Agents that do
// not authenticate their calls have no nonce and keep a fresh random key.
func (s sessionWriteContext) requestID(operation string) string {
	if s.nonce == "" {
		return uuid.NewString()
	}
	return uuid.NewSHA1(requestIDNamespace, []byte(s.nonce+"\x00"+operation)).String()
}
