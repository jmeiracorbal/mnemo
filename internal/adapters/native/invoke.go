// Package native adapts native agent tool invocations to Mnemo's public client.
package native

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/toolargs"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// Invoke is the native agent presentation adapter. It invokes
// only Mnemo's public domain operations, never controller action-string RPCs.
func Invoke(ctx context.Context, api *client.Client,
	project, directory, agent, nativeID, tool string, args map[string]any,
) (string, error) {
	if err := projectmarker.Validate(project, directory); err != nil {
		return "", err
	}
	if _, ok := agents.AdapterFor(agents.Agent(agent)); !ok {
		return "", fmt.Errorf("unknown agent %q", agent)
	}
	if _, err := domain.NewExecutionIdentity(agent, project, nativeID); err != nil {
		return "", err
	}
	// Project and directory are explicit transport metadata validated above.
	// Native callers may omit them from the tool payload; any explicitly
	// supplied conflicting metadata is invalid.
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
	// Native callers provide identity; the controller resolves it inside a
	// durable memory write, never in a preceding mutation.
	session := protocol.SessionResolveInput{
		ProjectID: project, Directory: directory, AgentID: agent, NativeID: nativeID,
	}
	provenance := protocol.Provenance{AgentID: agent, SourceKindID: "agent_adapter", ToolID: tool}
	switch tool {
	case "mem_search":
		// Native callers have already validated the workspace project.
		input, err := toolargs.Search(args)
		if err != nil { return "", err }
		input.ProjectID = project
		value, err := api.Search(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_list_observations":
		input, err := toolargs.List(args)
		if err != nil { return "", err }
		if input.ProjectID != "" && input.ProjectID != project {
			return "", &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "observation list project does not match the validated workspace"}
		}
		input.ProjectID = project
		value, err := api.ListObservations(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_suggest_topic_key":
		input, err := toolargs.Suggestion(args)
		if err != nil { return "", err }
		suggestions, err := domain.Suggest(input.Type, input.Title, input.Content)
		if err != nil {
			return "", &protocol.Error{Code: protocol.CodePrivacyRestricted, Message: err.Error()}
		}
		return jsonText(map[string]any{
			"topic_key": suggestions.TopicKey,
			"suggested_tags": suggestions.Tags,
		})
	case "mem_context":
		input, err := toolargs.Context(args)
		if err != nil {
			return "", err
		}
		input.ProjectID = project
		value, err := api.Context(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_get_observation":
		ref, err := toolargs.Reference(args)
		if err != nil { return "", err }
		if err := api.CheckProjectOwnership(ctx, protocol.ProjectOwnershipCheckInput{ProjectID: project, ReferenceProjectID: ref.ProjectID}); err != nil { return "", err }
		value, err := api.Get(ctx, ref)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_list_tags":
		value, err := api.ListTags(ctx, project)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_tag_stats":
		input, err := toolargs.TagStats(args)
		if err != nil { return "", err }
		input.ProjectID = project
		value, err := api.TagStats(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_related_tags":
		input, err := toolargs.RelatedTags(args)
		if err != nil { return "", err }
		input.ProjectID = project
		value, err := api.RelatedTags(ctx, input)
		if err != nil { return "", err }
		return jsonText(value)
	case "mem_update":
		input, requestID, err := toolargs.Update(args)
		if err != nil { return "", err }
		if err := api.CheckProjectOwnership(ctx, protocol.ProjectOwnershipCheckInput{ProjectID: project, ReferenceProjectID: input.Ref.ProjectID}); err != nil {
			return "", err
		}
		if requestID == "" {
			requestID = uuid.NewString()
		}
		updated, err := api.Update(ctx, requestID, input)
		if err != nil { return "", err }
		return jsonText(updated)
	case "mem_merge_tags":
		input, err := toolargs.MergeTags(args, project)
		if err != nil { return "", err }
		merged, err := api.MergeTags(ctx, uuid.NewString(), input)
		if err != nil { return "", err }
		return jsonText(merged)
	case "mem_save":
		input, requestID, err := toolargs.Create(args, project)
		if err != nil { return "", err }
		publicTitle, err := protocol.RedactCaptureText(input.Title)
		if err != nil { return "", err }
		publicType, err := protocol.RedactCaptureText(input.Type)
		if err != nil { return "", err }
		input.Provenance = provenance
		if requestID == "" {
			requestID = uuid.NewString()
		}
		written, err := api.WriteSession(ctx, requestID, protocol.SessionWriteInput{Session: session, Observation: &input})
		if err != nil { return "", err }
		ref := written.Observation.Ref
		return fmt.Sprintf("Memory saved: %q (%s)\nReference: %s", publicTitle, publicType, ref.String()), nil
	case "mem_save_prompt":
		content, err := toolargs.RequiredString(args, "content")
		if err != nil { return "", err }
		if _, err := api.WriteSession(ctx, uuid.NewString(), protocol.SessionWriteInput{
			Session: session,
			Prompt: &protocol.PromptCreateInput{ProjectID: project, Content: content, Provenance: provenance},
		}); err != nil { return "", err }
		return fmt.Sprintf("Prompt saved: %q", content), nil
	case "mem_session_summary":
		content, err := toolargs.RequiredString(args, "content")
		if err != nil { return "", err }
		_, err = api.WriteSession(ctx, uuid.NewString(), protocol.SessionWriteInput{
			Session: session,
			Observation: &protocol.ObservationCreateInput{
				ProjectID: project, Type: "session_summary",
				Title: fmt.Sprintf("Session summary: %s", project),
				Content: content, Provenance: provenance,
			},
		})
		if err != nil { return "", err }
		return fmt.Sprintf("Session summary saved for project %q", project), nil
	case "mem_capture_passive":
		input, err := toolargs.Passive(args, project, "pi-extension")
		if err != nil { return "", err }
		input.Provenance = provenance
		written, err := api.WriteSession(ctx, uuid.NewString(), protocol.SessionWriteInput{Session: session, Passive: &input})
		if err != nil { return "", err }
		return jsonText(written.Passive)
	default:
		return "", fmt.Errorf("unknown native Mnemo tool %q", tool)
	}
}
