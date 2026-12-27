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
	resolveCtx   context.Context
	resolveInput protocol.SessionResolveInput
	closeCtx     context.Context
	opCtx        context.Context
	createCalled bool
}

func (b *contextCaptureBackend) ResolveSession(ctx context.Context, _ string, input protocol.SessionResolveInput) (string, error) {
	b.resolveCtx = ctx
	b.resolveInput = input
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "session-ctx", nil
}

func (b *contextCaptureBackend) CloseSession(ctx context.Context, _ string, _ protocol.SessionCloseInput) error {
	b.closeCtx = ctx
	return ctx.Err()
}

func (b *contextCaptureBackend) Limits(ctx context.Context) (protocol.LimitsOutput, error) {
	if err := ctx.Err(); err != nil {
		return protocol.LimitsOutput{}, err
	}
	return protocol.LimitsOutput{MaxObservationLength: 10000}, nil
}

func (b *contextCaptureBackend) Create(ctx context.Context, _ string, input protocol.ObservationCreateInput) (protocol.ResourceRef, error) {
	b.createCalled = true
	b.opCtx = ctx
	if err := ctx.Err(); err != nil {
		return protocol.ResourceRef{}, err
	}
	return protocol.NewObservationRef(input.ProjectID, "obs-ctx")
}

func (b *contextCaptureBackend) CreatePrompt(ctx context.Context, _ string, _ protocol.PromptCreateInput) error {
	b.opCtx = ctx
	return ctx.Err()
}

func (b *contextCaptureBackend) CapturePassive(ctx context.Context, _ string, _ protocol.CapturePassiveInput) (protocol.CapturePassiveOutput, error) {
	b.opCtx = ctx
	if err := ctx.Err(); err != nil {
		return protocol.CapturePassiveOutput{}, err
	}
	return protocol.CapturePassiveOutput{}, nil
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
				if backend.resolveCtx != reqCtx || backend.opCtx != reqCtx {
					t.Fatalf("%s did not propagate request context across resolve/op", tc.name)
				}
				if backend.resolveInput.AgentID != string(agents.AgentClaudeCode) || backend.resolveInput.NativeID != "claude-ctx-session" || backend.resolveInput.InstanceID != "mcp-ctx" {
					t.Fatalf("%s did not preserve atomic execution identity in ResolveSession: %+v", tc.name, backend.resolveInput)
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

	t.Run("save stops before Create when request context is already canceled", func(t *testing.T) {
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
		if backend.resolveCtx != ctx {
			t.Fatal("ResolveSession did not receive canceled request context")
		}
		if backend.createCalled {
			t.Fatal("Create was called after ResolveSession failed with canceled context")
		}
	})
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
