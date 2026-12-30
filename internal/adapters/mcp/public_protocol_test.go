package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	gomcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type recordingProtocolBackend struct {
	MemoryBackend
	session protocol.SessionResolveInput
	created   protocol.ObservationCreateInput
	requestID string
	updated protocol.ObservationUpdateInput
	getRef    protocol.ResourceRef
	contextInput protocol.ContextBuildInput
	contextCalled bool
}

func (b *recordingProtocolBackend) WriteSession(_ context.Context, id string, input protocol.SessionWriteInput) (protocol.SessionWriteOutput, error) {
	var output protocol.SessionWriteOutput
	if strings.TrimSpace(id) == "" {
		return output, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "request ID missing"}
	}
	if err := input.Validate(); err != nil {
		return output, err
	}
	if input.Observation == nil {
		return output, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "expected observation"}
	}
	b.created = *input.Observation
	b.session = input.Session
	b.requestID = id
	ref, err := protocol.NewObservationRef(input.Session.ProjectID, "obs-recorder")
	if err != nil {
		return output, err
	}
	output.Observation = &protocol.ObservationCreateOutput{Ref: ref}
	return output, nil
}

func (*recordingProtocolBackend) CheckProjectOwnership(_ context.Context, input protocol.ProjectOwnershipCheckInput) error {
	if input.ProjectID != input.ReferenceProjectID {
		return &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "foreign project"}
	}
	return nil
}

func (b *recordingProtocolBackend) Update(_ context.Context, id string, input protocol.ObservationUpdateInput) (protocol.Observation, error) {
	b.requestID = id
	b.updated = input
	return protocol.Observation{Ref: input.Ref}, nil
}

func (b *recordingProtocolBackend) Get(_ context.Context, ref protocol.ResourceRef) (protocol.Observation, error) {
	b.getRef = ref
	return protocol.Observation{
		Ref: ref, SessionID: "session-1", Type: "manual", Title: "Title",
		Content: "Complete content", Scope: "project",
	}, nil
}

func (*recordingProtocolBackend) Limits(context.Context) (protocol.LimitsOutput, error) {
	return protocol.LimitsOutput{MaxObservationLength: 10000}, nil
}

func (b *recordingProtocolBackend) Search(_ context.Context, _ protocol.ObservationSearchInput) ([]protocol.ObservationMatch, error) {
	ref, _ := protocol.NewObservationRef("project-1", "obs-record")
	return []protocol.ObservationMatch{{Observation: protocol.Observation{
		Ref: ref, Type: "manual", Title: "Title", Content: "Complete content",
	}}}, nil
}

func makeProtocolToolRequest(t *testing.T, name string, args map[string]any) gomcp.CallToolRequest {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"params": map[string]any{"name": name, "arguments": args},
	})
	if err != nil {
		t.Fatal(err)
	}
	var request gomcp.CallToolRequest
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatal(err)
	}
	return request
}

func TestMCPSaveUsesPublicContractWithActualAgentSession(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	backend := &recordingProtocolBackend{}
	runtime := &Runtime{instanceID: "test-mcp", pid: 1}
	request := makeProtocolToolRequest(t, "mem_save", map[string]any{
		"title": "Decision", "content": "Persisted decision",
		"project": "project-1", "directory": dir, "type": "decision",
		"extensions": `{"inventory":{"version":1,"fields":{"serial":"ABC"}}}`,
	})
	result, err := handleSave(backend, runtime)(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.IsError {
		t.Fatalf("MCP save failed: %+v", result)
	}
	input := backend.created
	if input.SessionID != "" || backend.session.InstanceID != "test-mcp" || backend.session.Directory != dir ||
		backend.session.ProjectID != "project-1" || input.ProjectID != "project-1" ||
		input.Type != "decision" || input.Title != "Decision" {
		t.Fatalf("MCP lost session or observation fields: %+v", input)
	}
	if string(input.Extensions["inventory"].Fields["serial"])!=`"ABC"` {
		t.Fatal("MCP lost extension data")
	}
	if input.Provenance.ToolID == "" {
		t.Fatalf("MCP lost memory provenance: %+v", input.Provenance)
	}
}

func TestMCPGetObservationRequiresCanonicalRef(t *testing.T) {
	backend := &recordingProtocolBackend{}
	raw := "mnemo://project-1/observations/obs-record"
	request := makeProtocolToolRequest(t, "mem_get_observation", map[string]any{"ref": raw})
	result, err := handleGetObservation(backend)(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.IsError || backend.getRef.String() != raw {
		t.Fatalf("get did not use canonical Mnemo ref: %+v, ref=%s", result, backend.getRef.String())
	}

	legacy := makeProtocolToolRequest(t, "mem_get_observation", map[string]any{"id": 123})
	result, err = handleGetObservation(backend)(context.Background(), legacy)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || !result.IsError {
		t.Fatal("legacy numeric ID accepted as a ref")
	}
}

func TestMCPSearchProvidesStableRef(t *testing.T) {
	backend := &recordingProtocolBackend{}
	request := makeProtocolToolRequest(t, "mem_search", map[string]any{"query": "Title"})
	result, err := handleSearch(backend)(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.IsError {
		t.Fatalf("MCP search failed: %+v", result)
	}
	text := ""
	for _, item := range result.Content {
		if content, ok := item.(gomcp.TextContent); ok {
			text += content.Text
		}
	}
	if !strings.Contains(text, "mnemo://project-1/observations/obs-record") {
		t.Fatalf("MCP search omitted canonical reference: %s", text)
	}
}

func TestMCPSaveStrictCreationRequiresStableRequestIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	backend := &recordingProtocolBackend{}
	runtime := &Runtime{instanceID: "test-mcp", pid: 1}
	args := map[string]any{
		"title": "Strict", "content": "Create once", "project": "project-1",
		"directory": dir, "mode": "strict", "topic_key": "identity/1",
	}
	handler := handleSave(backend, runtime)
	result, err := handler(context.Background(), makeProtocolToolRequest(t, "mem_save", args))
	if err != nil || result == nil || !result.IsError || backend.requestID != "" {
		t.Fatalf("strict creation without a request ID was accepted: %+v %v", result, err)
	}
	args["request_id"] = "strict-save-1"
	result, err = handler(context.Background(), makeProtocolToolRequest(t, "mem_save", args))
	if err != nil || result == nil || result.IsError || backend.created.Mode != protocol.CreateStrict || backend.requestID != "strict-save-1" {
		t.Fatalf("strict creation not forwarded: %+v %v, input=%+v", result, err, backend.created)
	}
}

func TestMCPExactWritesForwardTextFormatAndRequestID(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	backend := &recordingProtocolBackend{}
	runtime := &Runtime{instanceID: "test-mcp", pid: 1}
	content := "  {\n  \"value\": \"é\"\n}\n"
	args := map[string]any{
		"title": " Exact ", "content": content, "project": "project-1",
		"directory": dir, "write_mode": "exact", "content_format": "json",
	}
	save := handleSave(backend, runtime)
	result, err := save(context.Background(), makeProtocolToolRequest(t, "mem_save", args))
	if err != nil || result == nil || !result.IsError || backend.requestID != "" {
		t.Fatalf("exact save without ID accepted: %+v %v", result, err)
	}
	args["request_id"] = "exact-save"
	result, err = save(context.Background(), makeProtocolToolRequest(t, "mem_save", args))
	if err != nil || result == nil || result.IsError || backend.created.Content != content ||
		backend.created.Title != " Exact " || backend.created.WriteMode != protocol.WriteExact ||
		backend.created.ContentFormat != protocol.ContentJSON || backend.requestID != "exact-save" {
		t.Fatalf("exact save changed input: %+v %v", backend.created, err)
	}
	update := handleUpdate(backend)
	args = map[string]any{"ref": "mnemo://project-1/observations/obs-recorder", "content": content,
		"project": "project-1", "directory": dir,
		"write_mode": "exact", "content_format": "json", "expected_revision": 1}
	result, err = update(context.Background(), makeProtocolToolRequest(t, "mem_update", args))
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("exact update without ID accepted: %+v %v", result, err)
	}
	args["request_id"] = "exact-update"
	result, err = update(context.Background(), makeProtocolToolRequest(t, "mem_update", args))
	if err != nil || result == nil || result.IsError || backend.updated.Changes.Content == nil ||
		*backend.updated.Changes.Content != content || backend.updated.WriteMode != protocol.WriteExact ||
		backend.updated.ContentFormat != protocol.ContentJSON || backend.requestID != "exact-update" ||
		backend.updated.ExpectedRevision == nil || *backend.updated.ExpectedRevision != 1 {
		t.Fatalf("exact update changed input: %+v %v", backend.updated, err)
	}
}

func (b *recordingProtocolBackend) Context(_ context.Context, input protocol.ContextBuildInput) (string, error) {
	b.contextInput = input
	b.contextCalled = true
	return "", nil
}

func TestMCPContextForwardsObservationLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want int
		invalid bool
	}{
		{name: "omitted", args: map[string]any{}},
		{name: "custom", args: map[string]any{"limit": 3}, want: 3},
		{name: "zero", args: map[string]any{"limit": 0}},
		{name: "negative", args: map[string]any{"limit": -2}, want: -2},
		{name: "fractional", args: map[string]any{"limit": 1.5}, invalid: true},
		{name: "string", args: map[string]any{"limit": "3"}, invalid: true},
		{name: "null", args: map[string]any{"limit": nil}, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &recordingProtocolBackend{}
			tc.args["project"] = "project-1"
			tc.args["tags"] = "auth,backend"
			result, err := handleContext(backend)(context.Background(), makeProtocolToolRequest(t, "mem_context", tc.args))
			if err != nil || result == nil || result.IsError != tc.invalid {
				t.Fatalf("unexpected result: %+v %v", result, err)
			}
			if tc.invalid {
				if backend.contextCalled {
					t.Fatal("invalid limit reached the controller")
				}
				return
			}
			got := backend.contextInput
			if !backend.contextCalled || got.Limit != tc.want || got.ProjectID != "project-1" ||
				strings.Join(got.Tags, ",") != "auth,backend" {
				t.Fatalf("unexpected context input: %+v", got)
			}
		})
	}
}

// The shared decoder owns detailed validation. These checks ensure that an
// invalid request is rejected at the MCP boundary, before any backend call.
func TestMCPRejectsMalformedArgumentsBeforeDispatch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool string
		handler server.ToolHandlerFunc
		args map[string]any
	}{
		{"mem_search", handleSearch(nil), map[string]any{"project": true}},
		{"mem_list_tags", handleListTags(nil), map[string]any{"project": nil}},
		{"mem_tag_stats", handleTagStats(nil), map[string]any{"limit": 1.5}},
		{"mem_related_tags", handleRelatedTags(nil), map[string]any{"tag": "auth", "include_sessions": "false"}},
		{"mem_timeline", handleTimeline(nil), map[string]any{"ref": "mnemo://project-1/observations/obs-1", "before": "5"}},
		{"mem_save_prompt", handleSavePrompt(nil, nil), map[string]any{"project": "project-1", "directory": dir, "content": false}},
		{"mem_session_summary", handleSessionSummary(nil, nil), map[string]any{"project": "project-1", "directory": dir}},
		{"mem_capture_passive", handleCapturePassive(nil, nil), map[string]any{"project": "project-1", "directory": dir, "content": "valid", "source": nil}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			result, err := tc.handler(context.Background(), makeProtocolToolRequest(t, tc.tool, tc.args))
			if err != nil || result == nil || !result.IsError {
				t.Fatalf("malformed call was not rejected: %+v %v", result, err)
			}
		})
	}
}

func TestMCPSuggestionsDoNotExposePrivateText(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	runtime := &Runtime{instanceID: "test-mcp", pid: 1}
	for _, tc := range []struct {
		name, tool, title, content, format string
		wantError bool
	}{
		{"suggest", "mem_suggest_topic_key", "Public note", "ordinary <private>panic postgres secret</private> prose", "", false},
		{"save", "mem_save", "Public note <private>secret</private>", "ordinary <private>panic postgres secret</private> prose", "", false},
		{"save JSON", "mem_save", "Public note", `{"text":"ordinary \u003cprivate\u003epanic postgres secret\u003c/private\u003e prose"}`, "json", false},
		{"invalid suggestion", "mem_suggest_topic_key", "Public note", "<private>secret", "", true},
		{"invalid save", "mem_save", "Public note", "<private>secret", "", true},
		{"invalid JSON", "mem_save", "Public note", `{"text":"\u003cprivate\u003esecret"}`, "json", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &recordingProtocolBackend{}
			args := map[string]any{
				"project": "project-1", "directory": dir, "type": "manual",
				"title": tc.title, "content": tc.content,
			}
			if tc.format != "" {
				args["content_format"] = tc.format
			}
			handler := handleSuggestTopicKey()
			if tc.tool == "mem_save" {
				handler = handleSave(backend, runtime)
			}
			result, err := handler(context.Background(), makeProtocolToolRequest(t, tc.tool, args))
			if err != nil || result == nil || result.IsError != tc.wantError {
				t.Fatalf("unexpected result: %+v (%v)", result, err)
			}
			var message strings.Builder
			for _, item := range result.Content {
				if content, ok := item.(gomcp.TextContent); ok {
					message.WriteString(content.Text)
				}
			}
			if strings.Contains(message.String(), "secret") || strings.Contains(message.String(), "postgres") || strings.Contains(message.String(), "panic") {
				t.Fatal("private text influenced tool feedback")
			}
			if tc.wantError {
				if backend.requestID != "" || !strings.Contains(message.String(), "unresolved private markers") {
					t.Fatal("ambiguous private text was not rejected before dispatch")
				}
				return
			}
			if !strings.Contains(message.String(), "Suggested topic_key: topic/public-note") {
				t.Fatalf("unexpected public topic suggestion: %q", message.String())
			}
			if tc.tool == "mem_save" && (backend.created.Content != tc.content || backend.created.Title != tc.title) {
				t.Fatal("suggestion preparation modified the durable request")
			}
		})
	}
}

func TestMCPSaveUsesFinalAuthenticatedRequestIdentity(t *testing.T) {
	dataDir := t.TempDir()
	if _, err := requestauth.EnsureKey(dataDir); err != nil {
		t.Fatal(err)
	}
	_, first, signer, request := credentialRuntimeAt(t, dataDir)
	_, second, _, _ := credentialRuntimeAt(t, dataDir)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"title": "Title", "content": "Content", "project": "project-1", "directory": dir}
	call := request("mem_save", signedArgs(t, signer, "native-session", "project-1", "mem_save", args))
	var ids []string
	for _, runtime := range []*Runtime{first, second} {
		backend := &recordingProtocolBackend{}
		result, err := handleSave(backend, runtime)(context.Background(), call)
		if err != nil || result == nil || result.IsError || backend.requestID == "" {
			t.Fatalf("authenticated save failed: %+v (%v)", result, err)
		}
		ids = append(ids, backend.requestID)
	}
	if ids[0] != ids[1] {
		t.Fatalf("authenticated request identity changed between transports: %v", ids)
	}
}

func TestMCPAssignsOptionalRequestIDsForUnauthenticatedWrites(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	runtime := &Runtime{instanceID: "test-mcp", pid: 1}
	backend := &recordingProtocolBackend{}
	for _, tool := range []string{"mem_save", "mem_update"} {
		args := map[string]any{"project": "project-1", "directory": dir, "title": "Title", "content": "Content"}
		handler := handleSave(backend, runtime)
		if tool == "mem_update" {
			args["ref"] = "mnemo://project-1/observations/obs-recorder"
			handler = handleUpdate(backend)
		}
		previous := ""
		for range 2 {
			result, err := handler(context.Background(), makeProtocolToolRequest(t, tool, args))
			if err != nil || result == nil || result.IsError || backend.requestID == "" || backend.requestID == previous {
				t.Fatalf("%s did not assign a fresh request ID: %+v (%v)", tool, result, err)
			}
			previous = backend.requestID
		}
	}
}
