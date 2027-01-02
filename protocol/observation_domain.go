package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// ObservationListInput enumerates live observations without textual ranking.
// The fixed order is created_at DESC, stable observation identity DESC.
// Temporal bounds use RFC3339 instants: from is inclusive, before exclusive.
type ObservationListInput struct {
	Provenance *ProvenanceFilter `json:"provenance,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	Type string `json:"type,omitempty"`
	Scope string `json:"scope,omitempty"`
	TopicKey string `json:"topic_key,omitempty"`
	Tags []string `json:"tags,omitempty"`
	ExtensionFilters []ExtensionFilter `json:"extension_filters,omitempty"`
	CreatedFrom string `json:"created_from,omitempty"`
	CreatedBefore string `json:"created_before,omitempty"`
	UpdatedFrom string `json:"updated_from,omitempty"`
	UpdatedBefore string `json:"updated_before,omitempty"`
	Limit int `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// DecodeObservationListInput rejects unknown fields on every public surface.
func DecodeObservationListInput(raw []byte) (ObservationListInput, error) {
	var input ObservationListInput
	data := bytes.TrimSpace(raw)
	if !json.Valid(data) || len(data) == 0 || data[0] != '{' {
		return input, &Error{Code: CodeInvalidRequest, Message: "expected a JSON observation.list object"}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return input, &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf("invalid observation.list input: %v", err)}
	}
	return input, nil
}

type ObservationListOutput struct {
	Observations []Observation `json:"observations"`
	TotalCount int64 `json:"total_count"`
	NextCursor string `json:"next_cursor,omitempty"`
}

// ObservationSearchInput scopes a search to a Mnemo project when ProjectID is
// present; an omitted project explicitly requests an installation-wide search.
type ObservationSearchInput struct {
	Provenance *ProvenanceFilter `json:"provenance,omitempty"`
	ExtensionFilters []ExtensionFilter `json:"extension_filters,omitempty"`
	Query      string   `json:"query"`
	ProjectID  string   `json:"project_id,omitempty"`
	Type       string   `json:"type,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	TopicKey   string   `json:"topic_key,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	PreferTags []string `json:"prefer_tags,omitempty"`
	Limit      int      `json:"limit,omitempty"`
}

type ObservationMatch struct {
	Observation Observation `json:"observation"`
	Rank        float64     `json:"rank"`
}

type ObservationSearchOutput struct {
	Matches []ObservationMatch `json:"matches"`
}

// ObservationChanges can update observation content and organization. Project
// identity is intentionally not writable here; cross-project moves belong to
// project-level operations, never an accidental observation patch.
type ObservationChanges struct {
	// Omit to preserve attached namespaces; an empty map removes all.
	Extensions *Extensions `json:"extensions,omitempty"`
	Type     *string   `json:"type,omitempty"`
	Title    *string   `json:"title,omitempty"`
	Content  *string   `json:"content,omitempty"`
	Scope    *string   `json:"scope,omitempty"`
	TopicKey *string   `json:"topic_key,omitempty"`
	Tags     *[]string `json:"tags,omitempty"`
}

type ObservationUpdateInput struct {
	WriteMode ObservationWriteMode `json:"write_mode,omitempty"`
	ContentFormat ObservationContentFormat `json:"content_format,omitempty"`
	ExpectedRevision *int `json:"expected_revision,omitempty"`
	Ref     ResourceRef        `json:"ref"`
	Changes ObservationChanges `json:"changes"`
}

type ObservationDeleteInput struct {
	Ref ResourceRef `json:"ref"`
}

type ObservationTimelineInput struct {
	Ref    ResourceRef `json:"ref"`
	Before int         `json:"before,omitempty"`
	After  int         `json:"after,omitempty"`
}

type ObservationTimelineOutput struct {
	Focus        Observation   `json:"focus"`
	Before       []Observation `json:"before"`
	After        []Observation `json:"after"`
	SessionID    string        `json:"session_id"`
	SessionStart string        `json:"session_started_at"`
	SessionSummary string      `json:"session_summary,omitempty"`
	TotalInRange int           `json:"total_in_range"`
}

type ContextBuildInput struct {
	// Limit bounds recent observations only. Non-positive values use the
	// configured maximum; positive values are capped by it.
	Limit      int      `json:"limit,omitempty"`
	ProjectID  string   `json:"project_id,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	TopicKey   string   `json:"topic_key,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	PreferTags []string `json:"prefer_tags,omitempty"`
}

type ContextBuildOutput struct {
	Text string `json:"text"`
}

type LimitsOutput struct {
	// MaxObservationLength is the maximum UTF-8 byte length of observation
	// content before any ordinary capture truncation marker is appended.
	MaxObservationLength int `json:"max_observation_length"`
}

type StatsOutput struct {
	TotalSessions     int      `json:"total_sessions"`
	TotalObservations int      `json:"total_observations"`
	TotalPrompts      int      `json:"total_prompts"`
	Projects          []string `json:"projects"`
}
