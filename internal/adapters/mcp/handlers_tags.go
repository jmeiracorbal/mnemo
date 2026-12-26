package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/toolargs"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func handleListTags(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		project, err := toolargs.String(req.GetArguments(), "project")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tags, err := s.ListTags(ctx, project)
		if err != nil {
			return mcp.NewToolResultError("Failed to list tags: " + err.Error()), nil
		}

		if len(tags) == 0 {
			msg := "No tags found"
			if project != "" {
				msg += " for project " + project
			}
			return mcp.NewToolResultText(msg + "."), nil
		}

		var b strings.Builder
		if project != "" {
			fmt.Fprintf(&b, "Tags for project %q (%d total):\n\n", project, len(tags))
		} else {
			fmt.Fprintf(&b, "Tags across all projects (%d total):\n\n", len(tags))
		}
		for _, ti := range tags {
			fmt.Fprintf(&b, "  %-30s %d uses  (last: %s)\n", ti.Tag, ti.Count, ti.LastUsedAt)
		}
		return mcp.NewToolResultText(b.String()), nil
	}
}

func handleTagStats(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		input, err := toolargs.TagStats(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		project := input.ProjectID
		tags, err := s.TagStats(ctx, input)
		if err != nil {
			return mcp.NewToolResultError("Failed to get tag stats: " + err.Error()), nil
		}

		if len(tags) == 0 {
			msg := "No tags match the given filters"
			if project != "" {
				msg += " for project " + project
			}
			return mcp.NewToolResultText(msg + "."), nil
		}

		var b strings.Builder
		label := "all projects"
		if project != "" {
			label = fmt.Sprintf("project %q", project)
		}
		fmt.Fprintf(&b, "Tag stats for %s (%d tags):\n\n", label, len(tags))
		fmt.Fprintf(&b, "  %-30s %6s   %s\n", "Tag", "Count", "Last used")
		fmt.Fprintf(&b, "  %-30s %6s   %s\n", strings.Repeat("-", 30), "------", "---------")
		for _, ti := range tags {
			fmt.Fprintf(&b, "  %-30s %6d   %s\n", ti.Tag, ti.Count, ti.LastUsedAt)
		}
		return mcp.NewToolResultText(b.String()), nil
	}
}

func handleMergeTags(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		project, _, err := toolargs.Workspace(args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		input, err := toolargs.MergeTags(args, project)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		merged, err := s.MergeTags(ctx, uuid.NewString(), input)
		if err != nil {
			return mcp.NewToolResultError("merge failed: " + err.Error()), nil
		}
		msg := fmt.Sprintf("Merged %q → %q: %d observation(s), %d session(s) updated.", input.From, merged.CanonicalTo, merged.Observations, merged.Sessions)
		return mcp.NewToolResultText(msg), nil
	}
}

func handleRelatedTags(s MemoryBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		input, err := toolargs.RelatedTags(req.GetArguments())
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tag, project := input.Tag, input.ProjectID
		related, err := s.RelatedTags(ctx, input)
		if err != nil {
			return mcp.NewToolResultError("Failed to get related tags: " + err.Error()), nil
		}

		if len(related) == 0 {
			msg := fmt.Sprintf("No tags co-occur with %q", tag)
			if project != "" {
				msg += " in project " + project
			}
			return mcp.NewToolResultText(msg + "."), nil
		}

		var b strings.Builder
		label := "all projects"
		if project != "" {
			label = fmt.Sprintf("project %q", project)
		}
		fmt.Fprintf(&b, "Tags related to %q in %s (%d results):\n\n", tag, label, len(related))
		fmt.Fprintf(&b, "  %-30s %12s   %s\n", "Tag", "Cooccurrences", "Last seen")
		fmt.Fprintf(&b, "  %-30s %12s   %s\n", strings.Repeat("-", 30), "-------------", "---------")
		for _, rt := range related {
			fmt.Fprintf(&b, "  %-30s %12d   %s\n", rt.Tag, rt.CooccurrenceCount, rt.LastSeenAt)
		}
		return mcp.NewToolResultText(b.String()), nil
	}
}
