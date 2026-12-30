package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/toolargs"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func handleSessionSummary(s MemoryBackend, runtime *Runtime) server.ToolHandlerFunc {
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
		provenance := mcpProvenance("mem_session_summary")

		_, err = s.WriteSession(ctx, session.requestID("mem_session_summary"), protocol.SessionWriteInput{
			Session: session.Session,
			Observation: &protocol.ObservationCreateInput{
				ProjectID: project, Type: "session_summary",
				Title: fmt.Sprintf("Session summary: %s", project),
				Content: content, Provenance: provenance,
			},
		})
		if err != nil {
			return mcp.NewToolResultError("Failed to save session summary: " + err.Error()), nil
		}

		return mcp.NewToolResultText(fmt.Sprintf("Session summary saved for project %q", project)), nil
	}
}

func handleCapturePassive(s MemoryBackend, runtime *Runtime) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		project, directory, err := toolargs.Workspace(args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		input, err := toolargs.Passive(args, project, "mcp-passive")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		session, err := runtime.sessionWriteContext(project, directory, req)
		if err != nil {
			return mcp.NewToolResultError("Invalid execution identity: " + err.Error()), nil
		}

		input.Provenance = mcpProvenance("mem_capture_passive")
		written, err := s.WriteSession(ctx, session.requestID("mem_capture_passive"), protocol.SessionWriteInput{
			Session: session.Session, Passive: &input,
		})
		if err != nil {
			return mcp.NewToolResultError("Passive capture failed: " + err.Error()), nil
		}

		result := written.Passive
		msg := fmt.Sprintf(
			"Passive capture complete: extracted=%d saved=%d duplicates=%d",
			result.Extracted, result.Saved, result.Duplicates,
		)
		if len(result.SuggestedTags) > 0 {
			msg += fmt.Sprintf("\nSuggested tags: %s", strings.Join(result.SuggestedTags, ", "))
		}
		return mcp.NewToolResultText(msg), nil
	}
}
