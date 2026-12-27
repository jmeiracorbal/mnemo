package mcp

import (
	"context"

	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// MemoryBackend exposes only the Mnemo public domain contract to MCP.
// No MCP consumer needs SQLite, store types or action-string RPCs.
type MemoryBackend interface {
	Search(context.Context, protocol.ObservationSearchInput) ([]protocol.ObservationMatch, error)
	ListObservations(context.Context, protocol.ObservationListInput) (protocol.ObservationListOutput, error)
	ResolveSession(context.Context, string, protocol.SessionResolveInput) (string, error)
	CloseSession(context.Context, string, protocol.SessionCloseInput) error
	Create(context.Context, string, protocol.ObservationCreateInput) (protocol.ResourceRef, error)
	Update(context.Context, string, protocol.ObservationUpdateInput) (protocol.Observation, error)
	Delete(context.Context, string, protocol.ResourceRef) error
	CreatePrompt(context.Context, string, protocol.PromptCreateInput) error
	CapturePassive(context.Context, string, protocol.CapturePassiveInput) (protocol.CapturePassiveOutput, error)
	Context(context.Context, protocol.ContextBuildInput) (string, error)
	ListTags(context.Context, string) ([]protocol.TagInfo, error)
	TagStats(context.Context, protocol.TagStatsInput) ([]protocol.TagInfo, error)
	MergeTags(context.Context, string, protocol.TagMergeInput) (protocol.TagMergeOutput, error)
	RelatedTags(context.Context, protocol.TagRelatedInput) ([]protocol.RelatedTag, error)
	Stats(context.Context) (protocol.StatsOutput, error)
	Timeline(context.Context, protocol.ObservationTimelineInput) (protocol.ObservationTimelineOutput, error)
	Get(context.Context, protocol.ResourceRef) (protocol.Observation, error)
	Limits(context.Context) (protocol.LimitsOutput, error)
	CheckProjectOwnership(context.Context, protocol.ProjectOwnershipCheckInput) error
}

var _ MemoryBackend = (*client.Client)(nil)
