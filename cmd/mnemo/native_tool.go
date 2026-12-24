package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/observationargs"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// invokeNativeMnemoTool is the native agent presentation adapter. It invokes
// only Mnemo's public domain operations, never controller action-string RPCs.
func invokeNativeMnemoTool(ctx context.Context, api *client.Client,
	project, directory, agent, nativeID, tool string, args map[string]any,
) (string, error) {
	if _, err := agents.NewIdentity(agents.Agent(agent), project, nativeID); err != nil {
		return "", err
	}
	// Project and directory are authoritative CLI metadata, validated against
	// the workspace marker before dispatch. Pi strips these fields from its
	// payload; any explicitly supplied conflicting metadata is invalid.
	if raw, ok := args["project"]; ok {
		if value, valid := raw.(string); !valid || value != project {
			return "", &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "project does not match the validated workspace"}
		}
	}
	if raw, ok := args["directory"]; ok {
		if value, valid := raw.(string); !valid || value != directory {
			return "", &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "directory does not match the validated workspace"}
		}
	}
	jsonText := func(value any) (string, error) {
		data, err := json.MarshalIndent(value, "", "  ")
		return string(data), err
	}
	stringArg := func(key string) string {
		value, _ := args[key].(string)
		return value
	}
	limitArg := func(key string, fallback int) int {
		value, ok := args[key].(float64)
		if !ok { return fallback }
		return int(value)
	}
	// These tools only read Mnemo data; no execution session is created.
	switch tool {
	case "mem_search":
		// Native callers have already validated the workspace project.
		input, err := observationargs.Search(args, project)
		if err != nil { return "", err }
		value, err := api.Search(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_list_observations":
		input, err := observationargs.List(args)
		if err != nil { return "", err }
		if input.ProjectID != "" && input.ProjectID != project {
			return "", &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "observation list project does not match the validated workspace"}
		}
		input.ProjectID = project
		value, err := api.ListObservations(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_suggest_topic_key":
		title, content := stringArg("title"), stringArg("content")
		if title == "" && content == "" { return "", fmt.Errorf("title or content is required") }
		return jsonText(map[string]any{
			"topic_key": store.SuggestTopicKey(stringArg("type"), title, content),
			"suggested_tags": store.SuggestTags(stringArg("type"), title, content),
		})
	case "mem_context":
		input, err := observationargs.Context(args)
		if err != nil {
			return "", err
		}
		input.ProjectID = project
		value, err := api.Context(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_get_observation":
		ref, err := protocol.ParseResourceRef(stringArg("ref"))
		if err != nil { return "", err }
		if err := observationargs.RequireProject(ref, project); err != nil { return "", err }
		value, err := api.Get(ctx, ref)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_list_tags":
		value, err := api.ListTags(ctx, project)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_tag_stats":
		unused, err := nativeToolDate(stringArg("unused_since"))
		if err != nil { return "", err }
		value, err := api.TagStats(ctx, protocol.TagStatsInput{
			ProjectID: project,
			Options: protocol.TagStatsOptions{
				MinCount: limitArg("min_count", 0), MaxCount: limitArg("max_count", 0),
				UnusedSince: unused, Limit: limitArg("limit", 20),
				SortBy: stringArg("sort_by"),
			},
		})
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_related_tags":
		since, err := nativeToolDate(stringArg("since"))
		if err != nil { return "", err }
		includeObservations, _ := args["include_observations"].(bool)
		includeSessions, _ := args["include_sessions"].(bool)
		if _, ok := args["include_observations"]; !ok { includeObservations = true }
		if _, ok := args["include_sessions"]; !ok { includeSessions = true }
		value, err := api.RelatedTags(ctx, protocol.TagRelatedInput{
			ProjectID: project, Tag: stringArg("tag"),
			Options: protocol.TagRelatedOptions{
				Limit: limitArg("limit", 20), Since: since,
				MinCooccurrence: limitArg("min_cooccurrence", 0),
				IncludeObservations: includeObservations, IncludeSessions: includeSessions,
			},
		})
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_update":
		input, requestID, err := observationargs.Update(args)
		if err != nil { return "", err }
		if err := observationargs.RequireProject(input.Ref, project); err != nil {
			return "", err
		}
		updated, err := api.Update(ctx, requestID, input)
		if err != nil { return "", err }
		return jsonText(updated)
	case "mem_merge_tags":
		merged, err := api.MergeTags(ctx, uuid.NewString(), protocol.TagMergeInput{
			ProjectID: project, From: stringArg("from"), To: stringArg("to"),
		})
		if err != nil { return "", err }
		return jsonText(merged)

	}

	var saveInput protocol.ObservationCreateInput
	var saveRequestID string
	if tool == "mem_save" {
		var err error
		saveInput, saveRequestID, err = observationargs.Create(args, project)
		if err != nil { return "", err }
	}
	// Mutating tools resolve the real native agent execution session, preserving
	// its identity rather than allocating an unrelated MCP session.
	sessionID, err := api.ResolveSession(ctx, uuid.NewString(), protocol.SessionResolveInput{
		ProjectID: project, Directory: directory, AgentID: agent, NativeID: nativeID,
	})
	if err != nil { return "", err }
	provenance := protocol.Provenance{AgentID: agent, SourceKindID: "agent_adapter", ToolID: tool}
	switch tool {
	case "mem_save":
		saveInput.SessionID = sessionID
		saveInput.Provenance = provenance
		ref, err := api.Create(ctx, saveRequestID, saveInput)
		if err != nil { return "", err }
		return fmt.Sprintf("Memory saved: %q (%s)\nReference: %s", saveInput.Title, saveInput.Type, ref.String()), nil
	case "mem_save_prompt":
		content := stringArg("content")
		if err := api.CreatePrompt(ctx, uuid.NewString(), protocol.PromptCreateInput{
			ProjectID: project, SessionID: sessionID, Content: content, Provenance: provenance,
		}); err != nil { return "", err }
		return fmt.Sprintf("Prompt saved: %q", content), nil
	case "mem_session_summary":
		content := stringArg("content")
		_, err := api.Create(ctx, uuid.NewString(), protocol.ObservationCreateInput{
			ProjectID: project, SessionID: sessionID, Type: "session_summary",
			Title: fmt.Sprintf("Session summary: %s", project),
			Content: content, Provenance: provenance,
		})
		if err != nil { return "", err }
		return fmt.Sprintf("Session summary saved for project %q", project), nil
	case "mem_capture_passive":
		source := stringArg("source")
		if source == "" { source = "pi-extension" }
		value, err := api.CapturePassive(ctx, uuid.NewString(), protocol.CapturePassiveInput{
			ProjectID: project, SessionID: sessionID, Content: stringArg("content"),
			Source: source, Provenance: provenance,
		})
		if err != nil { return "", err }
		return jsonText(value)
	default:
		return "", fmt.Errorf("unknown native Mnemo tool %q", tool)
	}
}

func nativeToolDate(value string) (time.Time, error) {
	if value == "" { return time.Time{}, nil }
	if t, err := time.Parse(time.RFC3339, value); err == nil { return t, nil }
	t, err := time.Parse("2006-01-02", value)
	if err != nil { return time.Time{}, fmt.Errorf("invalid date %q", value) }
	return t, nil
}
