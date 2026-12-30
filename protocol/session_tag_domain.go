package protocol

import (
	"encoding/hex"
	"strings"
	"time"
)

// Typed session and tag contracts are independent of transport and SQLite.

// SessionResolveInput carries explicit native identity, transport ownership,
// or both. When both are present the controller resolves and binds the
// execution within a single durable command.
type SessionResolveInput struct {
	ProjectID string `json:"project_id"`
	Directory string `json:"directory"`
	InstanceID string `json:"instance_id,omitempty"`
	PID int `json:"pid,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
	NativeID string `json:"native_id,omitempty"`
}

// Validate requires an explicit native execution, a transport instance, or
// both. A partially supplied identity never selects a transport-only session.
func (input SessionResolveInput) Validate() error {
	if strings.TrimSpace(input.ProjectID) == "" || strings.TrimSpace(input.Directory) == "" {
		return &Error{Code: CodeInvalidRequest, Message: "project_id and directory are required"}
	}
	mcpIdentity := strings.TrimSpace(input.InstanceID) != ""
	nativeIdentity := strings.TrimSpace(input.AgentID) != "" && strings.TrimSpace(input.NativeID) != ""
	if (input.AgentID != "" || input.NativeID != "") && !nativeIdentity ||
		(input.InstanceID != "" && !mcpIdentity) ||
		(!mcpIdentity && (!nativeIdentity || input.PID != 0)) {
		return &Error{Code: CodeInvalidRequest, Message: "session identity requires complete native identity, MCP instance identity, or both"}
	}
	return nil
}

type SessionResolveOutput struct {
	SessionID string `json:"session_id"`
}

type SessionCloseInput struct {
	InstanceID     string   `json:"instance_id"`
	ExpectedPID    *int     `json:"expected_pid,omitempty"`
	ObservedTokens []string `json:"observed_tokens,omitempty"`
}

// Validate requires an explicit owner. Guarded closure also requires the
// observed positive PID and opaque session tokens returned by the inventory.
func (input SessionCloseInput) Validate() error {
	if strings.TrimSpace(input.InstanceID) == "" {
		return &Error{Code: CodeInvalidRequest, Message: "instance_id is required"}
	}
	if input.ExpectedPID == nil && len(input.ObservedTokens) == 0 {
		return nil
	}
	if input.ExpectedPID == nil || *input.ExpectedPID <= 0 || len(input.ObservedTokens) == 0 {
		return &Error{Code: CodeInvalidRequest, Message: "guarded closure requires expected_pid and observed_tokens"}
	}
	seen := make(map[string]bool, len(input.ObservedTokens))
	for _, token := range input.ObservedTokens {
		decoded, err := hex.DecodeString(token)
		if err != nil || len(decoded) != 32 || token != hex.EncodeToString(decoded) || seen[token] {
			return &Error{Code: CodeInvalidRequest, Message: "invalid or duplicated observed session token"}
		}
		seen[token] = true
	}
	return nil
}

// MCPInstance identifies an open transport and its recorded process ID.
// A non-positive PID is not evidence that a process has exited.
// CloseRequestID identifies the observed open session set for a guarded
// session.close request; it is stable across repeated reads and restarts.
// ObservedTokens are opaque ownership tokens, not database or session IDs.
// The detector forwards them unchanged; only the controller interprets them.
type MCPInstance struct {
	InstanceID     string   `json:"instance_id"`
	PID            int      `json:"pid"`
	CloseRequestID string   `json:"close_request_id"`
	ObservedTokens []string `json:"observed_tokens"`
}

type MCPInstancesListOutput struct {
	Instances []MCPInstance `json:"instances"`
}

type SessionIDInput struct {
	SessionID string `json:"session_id"`
}

type SessionExistsOutput struct {
	Exists bool `json:"exists"`
}

type SessionCountOutput struct {
	Count int `json:"count"`
}

type TagListInput struct {
	ProjectID string `json:"project_id"`
}

type TagInfo struct {
	Tag string `json:"tag"`
	Count int `json:"count"`
	LastUsedAt string `json:"last_used_at"`
}

type TagListOutput struct {
	Tags []TagInfo `json:"tags"`
}

type TagStatsOptions struct {
	MinCount int `json:"min_count,omitempty"`
	MaxCount int `json:"max_count,omitempty"`
	UnusedSince time.Time `json:"unused_since,omitempty"`
	Limit int `json:"limit,omitempty"`
	SortBy string `json:"sort_by,omitempty"`
}

type TagStatsInput struct {
	ProjectID string `json:"project_id"`
	Options TagStatsOptions `json:"options"`
}

type TagRelatedOptions struct {
	Limit int `json:"limit,omitempty"`
	Since time.Time `json:"since,omitempty"`
	MinCooccurrence int `json:"min_cooccurrence,omitempty"`
	IncludeObservations bool `json:"include_observations"`
	IncludeSessions bool `json:"include_sessions"`
}

type TagRelatedInput struct {
	ProjectID string `json:"project_id"`
	Tag string `json:"tag"`
	Options TagRelatedOptions `json:"options"`
}

type RelatedTag struct {
	Tag string `json:"tag"`
	CooccurrenceCount int `json:"cooccurrence_count"`
	Score float64 `json:"score"`
	LastSeenAt string `json:"last_seen_at"`
}

type TagRelatedOutput struct {
	Tags []RelatedTag `json:"tags"`
}

type TagMergeInput struct {
	ProjectID string `json:"project_id"`
	From string `json:"from"`
	To string `json:"to"`
}

type TagMergeOutput struct {
	Observations int `json:"observations"`
	Sessions int `json:"sessions"`
	CanonicalTo string `json:"canonical_to"`
}

type TagStatsOutput struct {
	Tags []TagInfo `json:"tags"`
}
