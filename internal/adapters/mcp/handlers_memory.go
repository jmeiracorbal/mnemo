package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/toolargs"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func handleSearch(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		input, err := toolargs.Search(args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		query := input.Query
		results, err := s.Search(ctx, input)
		if err != nil {
			return mcp.NewToolResultError("Search error: " + err.Error()), nil
		}
		if len(results) == 0 {
			if query == "" { return mcp.NewToolResultText("No memories found matching the specified filters."), nil }
			return mcp.NewToolResultText(fmt.Sprintf("No memories found for: %q", query)), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Found %d memories:\n\n", len(results))
		truncated := false
		for i, match := range results {
			o := match.Observation
			preview := truncate(o.Content, 300)
			if len(o.Content) > 300 {
				truncated = true
				preview += " [truncated — use mem_get_observation(ref) for full content]"
			}
			fmt.Fprintf(&b, "[%d] (%s) — %s\n    %s\n    ref: %s\n    %s | project: %s | scope: %s\n\n",
				i+1, o.Type, o.Title, preview, o.Ref.String(),
				o.CreatedAt, o.Ref.ProjectID, o.Scope)
			if len(o.Extensions)>0 {
				raw,err:=json.Marshal(o.Extensions)
				if err!=nil { return mcp.NewToolResultError(err.Error()),nil }
				fmt.Fprintf(&b,"    Extensions: %s\n\n",raw)
			}
		}
		if truncated {
			b.WriteString("---\nSearch results are previews. Use mem_get_observation(ref: <RESOURCE_REF>) to read the full memory.\n")
		}
		return mcp.NewToolResultText(b.String()), nil
	}
}

func handleSave(s MemoryBackend, runtime *Runtime) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		project, directory, err := toolargs.Workspace(args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		input, requestID, err := toolargs.Create(args, project)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		title, content, typ := input.Title, input.Content, input.Type
		topicKey, tags, writeMode := input.TopicKey, input.Tags, input.WriteMode

		// Prepare feedback without changing the original durable request.
		publicTitle, err := protocol.RedactCaptureText(title)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		publicType, err := protocol.RedactCaptureText(typ)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		suggestionContent := content
		if input.ContentFormat == protocol.ContentJSON {
			suggestionContent, err = protocol.PrepareJSONContent(content, writeMode)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
		}
		suggestions, err := domain.Suggest(typ, title, suggestionContent)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		session, err := runtime.sessionWriteContext(project, directory, req)
		if err != nil {
			return mcp.NewToolResultError("Invalid execution identity: " + err.Error()), nil
		}
		provenance := mcpProvenance("mem_save")

		var limits protocol.LimitsOutput
		if writeMode != protocol.WriteExact {
			limits, err = s.Limits(ctx)
			if err != nil {
				return mcp.NewToolResultError("Failed to read observation limits: " + err.Error()), nil
			}
		}
		truncated := writeMode != protocol.WriteExact && len(content) > limits.MaxObservationLength

		input.Provenance = provenance
		if requestID == "" {
			requestID = session.requestID("mem_save")
		}
		written, err := s.WriteSession(ctx, requestID, protocol.SessionWriteInput{Session: session.Session, Observation: &input})
		if err != nil {
			return mcp.NewToolResultError("Failed to save: " + err.Error()), nil
		}

		ref := written.Observation.Ref
		msg := fmt.Sprintf("Memory saved: %q (%s)\nReference: %s", publicTitle, publicType, ref.String())
		if topicKey == "" && suggestions.TopicKey != "" {
			msg += fmt.Sprintf("\nSuggested topic_key: %s", suggestions.TopicKey)
		}
		if len(tags) == 0 && len(suggestions.Tags) > 0 {
			msg += fmt.Sprintf("\nSuggested tags: %s", strings.Join(suggestions.Tags, ", "))
		}
		if truncated {
			msg += fmt.Sprintf("\nWARNING: Content was truncated from %d to %d bytes. Consider splitting into smaller observations.", len(content), limits.MaxObservationLength)
		}
		return mcp.NewToolResultText(msg), nil
	}
}

func handleSuggestTopicKey() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		input, err := toolargs.Suggestion(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		typ, title, content := input.Type, input.Title, input.Content
		suggestions, err := domain.Suggest(typ, title, content)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		msg := fmt.Sprintf("Suggested topic_key: %s", suggestions.TopicKey)
		if len(suggestions.Tags) > 0 {
			msg += fmt.Sprintf("\nSuggested tags: %s", strings.Join(suggestions.Tags, ", "))
		}
		return mcp.NewToolResultText(msg), nil
	}
}

func handleUpdate(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		project, _, err := toolargs.Workspace(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		input, requestID, err := toolargs.Update(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if err := s.CheckProjectOwnership(ctx, protocol.ProjectOwnershipCheckInput{ProjectID: project, ReferenceProjectID: input.Ref.ProjectID}); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		writeMode, changes := input.WriteMode, input.Changes
		var limits protocol.LimitsOutput
		if writeMode != protocol.WriteExact && changes.Content != nil {
			limits, err = s.Limits(ctx)
			if err != nil { return mcp.NewToolResultError("Failed to read observation limits: " + err.Error()), nil }
		}
		if requestID == "" {
			requestID = uuid.NewString()
		}
		obs, err := s.Update(ctx, requestID, input)
		if err != nil { return mcp.NewToolResultError("Failed to update memory: " + err.Error()), nil }
		msg := fmt.Sprintf("Memory updated: %s %q (%s, scope=%s)", obs.Ref.String(), obs.Title, obs.Type, obs.Scope)
		if writeMode != protocol.WriteExact && changes.Content != nil && len(*changes.Content) > limits.MaxObservationLength {
			msg += fmt.Sprintf("\nWARNING: Content was truncated from %d to %d bytes.", len(*changes.Content), limits.MaxObservationLength)
		}
		return mcp.NewToolResultText(msg), nil
	}
}

func handleDelete(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		project, _, err := toolargs.Workspace(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		ref, err := toolargs.Reference(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if err := s.CheckProjectOwnership(ctx, protocol.ProjectOwnershipCheckInput{ProjectID: project, ReferenceProjectID: ref.ProjectID}); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if err := s.Delete(ctx, uuid.NewString(), ref); err != nil {
			return mcp.NewToolResultError("Failed to delete memory: " + err.Error()), nil
		}
		return mcp.NewToolResultText(fmt.Sprintf("Memory %s soft-deleted", ref.String())), nil
	}
}

func handleSavePrompt(s MemoryBackend, runtime *Runtime) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		project, directory, err := toolargs.Workspace(args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		content, err := toolargs.RequiredString(args, "content")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		session, err := runtime.sessionWriteContext(project, directory, req)
		if err != nil {
			return mcp.NewToolResultError("Invalid execution identity: " + err.Error()), nil
		}
		provenance := mcpProvenance("mem_save_prompt")

		_, err = s.WriteSession(ctx, session.requestID("mem_save_prompt"), protocol.SessionWriteInput{
			Session: session.Session,
			Prompt: &protocol.PromptCreateInput{
				ProjectID: project, Content: content, Provenance: provenance,
			},
		})
		if err != nil {
			return mcp.NewToolResultError("Failed to save prompt: " + err.Error()), nil
		}

		return mcp.NewToolResultText(fmt.Sprintf("Prompt saved: %q", truncate(content, 80))), nil
	}
}

func handleContext(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		input, err := toolargs.Context(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		contextText, err := s.Context(ctx, input)
		if err != nil { return mcp.NewToolResultError("Failed to get context: " + err.Error()), nil }
		if contextText == "" { return mcp.NewToolResultText("No previous session memories found."), nil }
		stats, err := s.Stats(ctx)
		if err != nil { return mcp.NewToolResultError("Failed to get memory statistics: " + err.Error()), nil }
		projects := "none"
		if len(stats.Projects) > 0 { projects = strings.Join(stats.Projects, ", ") }
		return mcp.NewToolResultText(fmt.Sprintf("%s\n---\nMemory stats: %d sessions, %d observations across projects: %s",
			contextText, stats.TotalSessions, stats.TotalObservations, projects)), nil
	}
}

func handleGetObservation(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ref, err := toolargs.Reference(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError("Invalid Mnemo resource reference: " + err.Error()), nil
		}
		obs, err := s.Get(ctx, ref)
		if err != nil {
			return mcp.NewToolResultError("Failed to get observation: " + err.Error()), nil
		}

		topic := ""
		if obs.TopicKey != "" {
			topic = fmt.Sprintf("\nTopic: %s", obs.TopicKey)
		}
		tool := ""
		if obs.ToolName != "" {
			tool = fmt.Sprintf("\nTool: %s", obs.ToolName)
		}
		result := fmt.Sprintf("%s [%s] %s\n%s\nSession: %s\nProject: %s\nScope: %s%s%s\nDuplicates: %d\nRevisions: %d\nCreated: %s",
			obs.Ref.String(), obs.Type, obs.Title, obs.Content,
			obs.SessionID, obs.Ref.ProjectID, obs.Scope, topic, tool,
			obs.DuplicateCount, obs.RevisionCount, obs.CreatedAt,
		)
		if len(obs.Extensions)>0 {
			raw,err:=json.Marshal(obs.Extensions)
			if err!=nil { return mcp.NewToolResultError(err.Error()),nil }
			result+="\nExtensions: "+string(raw)
		}
		return mcp.NewToolResultText(result), nil
	}
}
