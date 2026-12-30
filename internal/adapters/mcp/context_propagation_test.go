package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	gomcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type ctxKey struct{}

type contextCaptureBackend struct {
	MemoryBackend
	writeInput protocol.SessionWriteInput
	closeCtx   context.Context
	opCtx      context.Context
	limitsCtx  context.Context
	writeCalls int
}

func (b *contextCaptureBackend) CloseSession(ctx context.Context, _ string, _ protocol.SessionCloseInput) error {
	b.closeCtx = ctx
	return ctx.Err()
}

func (b *contextCaptureBackend) Limits(ctx context.Context) (protocol.LimitsOutput, error) {
	b.limitsCtx = ctx
	if err := ctx.Err(); err != nil {
		return protocol.LimitsOutput{}, err
	}
	return protocol.LimitsOutput{MaxObservationLength: 10000}, nil
}

func (b *contextCaptureBackend) WriteSession(ctx context.Context, _ string, input protocol.SessionWriteInput) (protocol.SessionWriteOutput, error) {
	b.writeCalls++
	b.opCtx = ctx
	b.writeInput = input
	var output protocol.SessionWriteOutput
	if err := ctx.Err(); err != nil {
		return output, err
	}
	if err := input.Validate(); err != nil {
		return output, err
	}
	switch {
	case input.Observation != nil:
		ref, err := protocol.NewObservationRef(input.Session.ProjectID, "obs-ctx")
		if err != nil {
			return output, err
		}
		output.Observation = &protocol.ObservationCreateOutput{Ref: ref}
	case input.Prompt != nil:
		output.Prompt = &protocol.PromptCreateOutput{Created: true}
	case input.Passive != nil:
		output.Passive = &protocol.CapturePassiveOutput{}
	}
	return output, nil
}

func resultText(result *gomcp.CallToolResult) string {
	if result == nil {
		return ""
	}
	var b strings.Builder
	for _, item := range result.Content {
		if text, ok := item.(gomcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

func TestMCPRequestContextPropagation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-ctx"}`), 0600); err != nil {
		t.Fatal(err)
	}

	t.Run("write handlers and runtime forward request context", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_SESSION_ID", "claude-ctx-session")
		runtime := &Runtime{instanceID: "mcp-ctx", pid: 1, agent: agents.AgentClaudeCode}
		reqCtx := context.WithValue(context.Background(), ctxKey{}, "req-writes")

		cases := []struct {
			name    string
			handler func(MemoryBackend) server.ToolHandlerFunc
			args    map[string]any
		}{
			{
				name:    "mem_save",
				handler: func(b MemoryBackend) server.ToolHandlerFunc { return handleSave(b, runtime) },
				args:    map[string]any{"title": "Title", "content": "Content", "project": "project-ctx", "directory": dir},
			},
			{
				name:    "mem_save_prompt",
				handler: func(b MemoryBackend) server.ToolHandlerFunc { return handleSavePrompt(b, runtime) },
				args:    map[string]any{"content": "Prompt body", "project": "project-ctx", "directory": dir},
			},
			{
				name:    "mem_session_summary",
				handler: func(b MemoryBackend) server.ToolHandlerFunc { return handleSessionSummary(b, runtime) },
				args:    map[string]any{"content": "Summary body", "project": "project-ctx", "directory": dir},
			},
			{
				name:    "mem_capture_passive",
				handler: func(b MemoryBackend) server.ToolHandlerFunc { return handleCapturePassive(b, runtime) },
				args:    map[string]any{"content": "## Key Learnings\n- Always propagate context", "project": "project-ctx", "directory": dir},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				backend := &contextCaptureBackend{}
				req := makeProtocolToolRequest(t, tc.name, tc.args)
				res, err := tc.handler(backend)(reqCtx, req)
				if err != nil || res == nil || res.IsError {
					t.Fatalf("%s failed: res=%+v err=%v", tc.name, res, err)
				}
				if backend.opCtx != reqCtx || backend.writeCalls != 1 {
					t.Fatalf("%s did not issue exactly one write with the original context", tc.name)
				}
				input := backend.writeInput.Session
				if input.AgentID != string(agents.AgentClaudeCode) || input.NativeID != "claude-ctx-session" || input.InstanceID != "mcp-ctx" || input.ProjectID != "project-ctx" || input.Directory != dir {
					t.Fatalf("%s lost execution identity in session.write: %+v", tc.name, input)
				}
				switch tc.name {
				case "mem_save":
					if backend.writeInput.Observation == nil || backend.writeInput.Observation.Content != "Content" {
						t.Fatalf("wrong observation: %+v", backend.writeInput)
					}
				case "mem_session_summary":
					if backend.writeInput.Observation == nil || backend.writeInput.Observation.Type != "session_summary" {
						t.Fatalf("wrong summary: %+v", backend.writeInput)
					}
				case "mem_save_prompt":
					if backend.writeInput.Prompt == nil || backend.writeInput.Prompt.Content != "Prompt body" {
						t.Fatalf("wrong prompt: %+v", backend.writeInput)
					}
				case "mem_capture_passive":
					if backend.writeInput.Passive == nil || backend.writeInput.Passive.Source != "mcp-passive" {
						t.Fatalf("wrong capture: %+v", backend.writeInput)
					}
				}
			})
		}

		closeBackend := &contextCaptureBackend{}
		if err := runtime.Close(reqCtx, closeBackend); err != nil {
			t.Fatalf("runtime.Close: %v", err)
		}
		if closeBackend.closeCtx != reqCtx {
			t.Fatal("runtime.Close did not propagate context")
		}
	})

	t.Run("save stops before write when request context is already canceled", func(t *testing.T) {
		backend := &contextCaptureBackend{}
		runtime := &Runtime{instanceID: "mcp-ctx", pid: 1}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		req := makeProtocolToolRequest(t, "mem_save", map[string]any{
			"title": "Title", "content": "Content", "project": "project-ctx", "directory": dir,
		})
		res, err := handleSave(backend, runtime)(ctx, req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res == nil || !res.IsError || !strings.Contains(resultText(res), context.Canceled.Error()) {
			t.Fatalf("expected canceled tool error, got %+v", res)
		}
		if backend.limitsCtx != ctx {
			t.Fatal("Limits did not receive canceled request context")
		}
		if backend.writeCalls != 0 {
			t.Fatal("session.write was called after the canceled query")
		}
	})
}

func TestMCPRejectsUnverifiedSessionWritesBeforeDispatch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-ctx"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []agents.Agent{agents.AgentCodex, agents.AgentOpenCode, agents.AgentCursor} {
		t.Run(string(agent), func(t *testing.T) {
			runtime := &Runtime{instanceID: "mcp-ctx", pid: 1, agent: agent}
			backend := &contextCaptureBackend{}
			for name, handler := range map[string]server.ToolHandlerFunc{
				"mem_save": handleSave(backend, runtime),
				"mem_save_prompt": handleSavePrompt(backend, runtime),
				"mem_session_summary": handleSessionSummary(backend, runtime),
				"mem_capture_passive": handleCapturePassive(backend, runtime),
			} {
				req := makeProtocolToolRequest(t, name, map[string]any{
					"project": "project-ctx", "directory": dir, "title": "Title", "content": "Content",
					"session_id": "unverified", "conversation_id": "unverified",
				})
				result, err := handler(context.Background(), req)
				if err != nil || result == nil || !result.IsError || backend.writeCalls != 0 {
					t.Fatalf("%s accepted an unverified call: %+v (%v)", name, result, err)
				}
			}
		})
	}
}

type blockingControllerStore struct {
	started chan struct{}
	doneErr chan error
}

func (*blockingControllerStore) InstallExtensionSchemas(context.Context, []protocol.ExtensionSchema) error {
	return nil
}

func (*blockingControllerStore) RecordRejectedDelivery(context.Context, protocol.DeliveryKind, protocol.DeliveryIdentity, protocol.DeliveryReason) (json.RawMessage, error) {
	return nil, nil
}

func (*blockingControllerStore) ApplyDurableEvent(context.Context, protocol.DeliveryIdentity, protocol.Event) error {
	return nil
}

func (*blockingControllerStore) ApplyCommand(ctx context.Context, _ protocol.DeliveryIdentity, _ json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.RawMessage(`null`), nil
}

func (s *blockingControllerStore) ExecuteProtocolRequest(ctx context.Context, payload json.RawMessage) (json.RawMessage, error) {
	var req protocol.Request
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, err
	}
	if req.Operation == protocol.OperationHealth {
		return json.Marshal(protocol.Response{
			Version: protocol.Version,
			Payload: json.RawMessage(`{"ready":true}`),
		})
	}
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case s.doneErr <- ctx.Err():
	default:
	}
	return nil, ctx.Err()
}

func freeLocalPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestMCPControllerBackendPropagatesDeadlineEndToEnd(t *testing.T) {
	root := t.TempDir()
	port := freeLocalPort(t)
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n", port)), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := events.LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	store := &blockingControllerStore{
		started: make(chan struct{}, 2),
		doneErr: make(chan error, 2),
	}
	controller, err := events.NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- controller.Run(runCtx) }()
	t.Cleanup(func() {
		stopRun()
		if runErr := <-runDone; runErr != nil {
			t.Errorf("controller Run error = %v", runErr)
		}
		controller.Close()
	})
	select {
	case <-controller.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("controller did not become ready")
	}

	backend, err := client.New(root)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	req := makeProtocolToolRequest(t, "mem_search", map[string]any{"query": "blocking"})
	res, err := handleSearch(backend)(ctx, req)
	if err != nil {
		t.Fatalf("unexpected handler error: %v", err)
	}
	if res == nil || !res.IsError || !strings.Contains(resultText(res), context.DeadlineExceeded.Error()) {
		t.Fatalf("expected deadline exceeded tool error, got %+v", res)
	}

	select {
	case storeErr := <-store.doneErr:
		if !errors.Is(storeErr, context.DeadlineExceeded) {
			t.Fatalf("controller store error = %v, want context.DeadlineExceeded", storeErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("controller store did not observe request deadline")
	}
}
