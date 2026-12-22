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

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	gomcp "github.com/mark3labs/mcp-go/mcp"
)

type ctxKey struct{}

type contextCaptureBackend struct {
	MemoryBackend
	resolveCtx   context.Context
	bindCtx      context.Context
	createCtx    context.Context
	searchCtx    context.Context
	promptCtx    context.Context
	passiveCtx   context.Context
	createCalled bool
}

func (b *contextCaptureBackend) ResolveSession(ctx context.Context, _ string, _ protocol.SessionResolveInput) (string, error) {
	b.resolveCtx = ctx
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "session-ctx", nil
}

func (b *contextCaptureBackend) BindExecutionSession(ctx context.Context, _ string, _ protocol.SessionBindExecutionInput) error {
	b.bindCtx = ctx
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
	b.createCtx = ctx
	if err := ctx.Err(); err != nil {
		return protocol.ResourceRef{}, err
	}
	return protocol.NewObservationRef(input.ProjectID, "obs-ctx")
}

func (b *contextCaptureBackend) Search(ctx context.Context, _ protocol.ObservationSearchInput) ([]protocol.ObservationMatch, error) {
	b.searchCtx = ctx
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

func (b *contextCaptureBackend) CreatePrompt(ctx context.Context, _ string, _ protocol.PromptCreateInput) error {
	b.promptCtx = ctx
	return ctx.Err()
}

func (b *contextCaptureBackend) CapturePassive(ctx context.Context, _ string, _ protocol.CapturePassiveInput) (protocol.CapturePassiveOutput, error) {
	b.passiveCtx = ctx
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

func TestRuntimeResolveSessionPropagatesRequestContext(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SESSION_ID", "claude-ctx-session")
	runtime := &Runtime{instanceID: "mcp-ctx", pid: 1, agent: agents.AgentClaudeCode}
	backend := &contextCaptureBackend{}

	reqCtx := context.WithValue(context.Background(), ctxKey{}, "req-1")
	sessionID, err := runtime.resolveSession(reqCtx, backend, "project-ctx", "/workspace", gomcp.CallToolRequest{})
	if err != nil {
		t.Fatalf("resolveSession: %v", err)
	}
	if sessionID != "session-ctx" {
		t.Fatalf("sessionID = %q, want session-ctx", sessionID)
	}
	if backend.resolveCtx != reqCtx {
		t.Fatal("ResolveSession did not receive request context")
	}
	if backend.bindCtx != reqCtx {
		t.Fatal("BindExecutionSession did not receive request context")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runtime.resolveSession(canceledCtx, backend, "project-ctx", "/workspace", gomcp.CallToolRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("resolveSession with canceled context = %v, want context.Canceled", err)
	}
}

func TestMCPHandlersPropagateRequestContextAndCancel(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-ctx"}`), 0600); err != nil {
		t.Fatal(err)
	}

	t.Run("save stops on canceled request context during session resolution", func(t *testing.T) {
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

	t.Run("write handlers forward request context through resolveSession and backend calls", func(t *testing.T) {
		runtime := &Runtime{instanceID: "mcp-ctx", pid: 1}
		reqCtx := context.WithValue(context.Background(), ctxKey{}, "req-writes")

		backend := &contextCaptureBackend{}
		saveReq := makeProtocolToolRequest(t, "mem_save", map[string]any{
			"title": "Title", "content": "Content", "project": "project-ctx", "directory": dir,
		})
		if res, err := handleSave(backend, runtime)(reqCtx, saveReq); err != nil || res.IsError {
			t.Fatalf("handleSave: res=%+v err=%v", res, err)
		}
		if backend.resolveCtx != reqCtx || backend.createCtx != reqCtx {
			t.Fatal("handleSave did not propagate request context to ResolveSession and Create")
		}

		backend = &contextCaptureBackend{}
		promptReq := makeProtocolToolRequest(t, "mem_save_prompt", map[string]any{
			"content": "Prompt body", "project": "project-ctx", "directory": dir,
		})
		if res, err := handleSavePrompt(backend, runtime)(reqCtx, promptReq); err != nil || res.IsError {
			t.Fatalf("handleSavePrompt: res=%+v err=%v", res, err)
		}
		if backend.resolveCtx != reqCtx || backend.promptCtx != reqCtx {
			t.Fatal("handleSavePrompt did not propagate request context")
		}

		backend = &contextCaptureBackend{}
		summaryReq := makeProtocolToolRequest(t, "mem_session_summary", map[string]any{
			"content": "Summary body", "project": "project-ctx", "directory": dir,
		})
		if res, err := handleSessionSummary(backend, runtime)(reqCtx, summaryReq); err != nil || res.IsError {
			t.Fatalf("handleSessionSummary: res=%+v err=%v", res, err)
		}
		if backend.resolveCtx != reqCtx || backend.createCtx != reqCtx {
			t.Fatal("handleSessionSummary did not propagate request context")
		}

		backend = &contextCaptureBackend{}
		passiveReq := makeProtocolToolRequest(t, "mem_capture_passive", map[string]any{
			"content": "## Key Learnings\n- Always propagate context", "project": "project-ctx", "directory": dir,
		})
		if res, err := handleCapturePassive(backend, runtime)(reqCtx, passiveReq); err != nil || res.IsError {
			t.Fatalf("handleCapturePassive: res=%+v err=%v", res, err)
		}
		if backend.resolveCtx != reqCtx || backend.passiveCtx != reqCtx {
			t.Fatal("handleCapturePassive did not propagate request context")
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

func (*blockingControllerStore) ApplyDurableEvent(events.DurableEvent) error {
	return nil
}

func (*blockingControllerStore) ApplyCommandContext(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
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

func TestMCPControllerBackendPropagatesCancellationEndToEnd(t *testing.T) {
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
		<-runDone
		controller.Close()
	})
	select {
	case <-controller.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("controller did not become ready")
	}

	backend, err := NewControllerBackend(cfg)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	type callOut struct {
		res *gomcp.CallToolResult
		err error
	}
	done := make(chan callOut, 1)
	go func() {
		req := makeProtocolToolRequest(t, "mem_search", map[string]any{"query": "blocking"})
		res, err := handleSearch(backend)(ctx, req)
		done <- callOut{res: res, err: err}
	}()

	select {
	case <-store.started:
	case <-time.After(3 * time.Second):
		t.Fatal("controller store never received search request")
	}

	cancel()

	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("unexpected handler error: %v", out.err)
		}
		if out.res == nil || !out.res.IsError || !strings.Contains(resultText(out.res), context.Canceled.Error()) {
			t.Fatalf("expected canceled search tool error, got %+v", out.res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handleSearch did not return after context cancellation")
	}

	select {
	case storeErr := <-store.doneErr:
		if !errors.Is(storeErr, context.Canceled) {
			t.Fatalf("controller store error = %v, want context.Canceled", storeErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("controller store did not observe request cancellation")
	}
}
