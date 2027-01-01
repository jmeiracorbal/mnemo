package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/protocol"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
)

const (
	AgentUnknown = "unknown"
	AgentCLI     = "cli"

	SourceUnknown      = "unknown"
	SourceMCP          = "mcp"
	SourceDurableEvent = "durable_event"

	ToolUnknown = "unknown"

	ModelUnknown     = "unknown"
	MCPClientNone    = "none"
	MCPClientUnknown = "unknown"
)

func (s *Store) ensureProvenanceTx(ctx context.Context, tx WriteTransaction, input ProvenanceInput) (int64, error) {
	q := tx.writeQueries()
	normalized, err := prepareProvenance(input)
	if err != nil {
		return 0, err
	}

	if err := q.UpsertAgent(ctx, dbgen.UpsertAgentParams{
		ID: normalized.AgentID, DisplayName: displayName(normalized.AgentID), Kind: agentKind(normalized.AgentID),
	}); err != nil {
		return 0, err
	}
	if err := q.UpsertSourceKind(ctx, dbgen.UpsertSourceKindParams{
		ID: normalized.SourceKindID, DisplayName: displayName(normalized.SourceKindID),
	}); err != nil {
		return 0, err
	}
	if err := q.UpsertTool(ctx, dbgen.UpsertToolParams{
		ID: normalized.ToolID, DisplayName: displayName(normalized.ToolID),
	}); err != nil {
		return 0, err
	}
	if err := q.UpsertModel(ctx, dbgen.UpsertModelParams{
		ID: normalized.ModelID, Provider: normalized.ModelProvider, DisplayName: displayName(normalized.ModelID),
	}); err != nil {
		return 0, err
	}
	if err := q.UpsertMCPClient(ctx, dbgen.UpsertMCPClientParams{
		ID: normalized.MCPClientID, Name: normalized.MCPClientName,
		Version: normalized.MCPClientVersion, Transport: normalized.MCPTransport,
	}); err != nil {
		return 0, err
	}

	params := dbgen.InsertProvenanceContextParams{
		AgentID: normalized.AgentID, SourceKindID: normalized.SourceKindID, ToolID: normalized.ToolID,
		ModelID: normalized.ModelID, McpClientID: normalized.MCPClientID,
	}
	id, err := q.InsertProvenanceContext(ctx, params)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	return q.GetProvenanceContextID(ctx, dbgen.GetProvenanceContextIDParams(params))
}

func (s *Store) optionalProvenanceTx(ctx context.Context, tx WriteTransaction, input ProvenanceInput) (sql.NullInt64, error) {
	if !hasProvenanceInput(input) {
		return sql.NullInt64{}, nil
	}
	id, err := s.ensureProvenanceTx(ctx, tx, input)
	if err != nil {
		return sql.NullInt64{}, err
	}
	return sqlNullInt64(id), nil
}

// readProvenance resolves an explicitly stored foreign identity. A missing
// associated row is a persistence integrity failure, not an absent owner.
func readProvenance(ctx context.Context, q readQueries, id int64) (*Provenance, error) {
	row, err := q.GetProvenanceContext(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("stored provenance %d is missing", id)
	}
	if err != nil {
		return nil, fmt.Errorf("read provenance %d: %w", id, err)
	}
	provenance := provenanceFromDB(row)
	return &provenance, nil
}

func (s *readStore) attachObservationProvenance(ctx context.Context, obs *Observation, provenanceID sql.NullInt64) error {
	if obs == nil || !provenanceID.Valid {
		return nil
	}
	provenance, err := readProvenance(ctx, s.q, provenanceID.Int64)
	if err != nil {
		return err
	}
	obs.Provenance = provenance
	return nil
}

func (s *readStore) attachObservationsProvenance(ctx context.Context, observations []Observation, provenanceIDs []sql.NullInt64) error {
	if len(observations) != len(provenanceIDs) {
		return fmt.Errorf("provenance count does not match stored rows")
	}
	for i := range observations {
		if err := s.attachObservationProvenance(ctx, &observations[i], provenanceIDs[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *readStore) attachSearchResultsProvenance(ctx context.Context, results []SearchResult, provenanceIDs []sql.NullInt64) error {
	if len(results) != len(provenanceIDs) {
		return fmt.Errorf("provenance count does not match stored rows")
	}
	for i := range results {
		if err := s.attachObservationProvenance(ctx, &results[i].Observation, provenanceIDs[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *readStore) attachPromptProvenance(ctx context.Context, prompt *Prompt, provenanceID sql.NullInt64) error {
	if prompt == nil || !provenanceID.Valid {
		return nil
	}
	provenance, err := readProvenance(ctx, s.q, provenanceID.Int64)
	if err != nil {
		return err
	}
	prompt.Provenance = provenance
	return nil
}

func (s *readStore) attachPromptsProvenance(ctx context.Context, prompts []Prompt, provenanceIDs []sql.NullInt64) error {
	if len(prompts) != len(provenanceIDs) {
		return fmt.Errorf("provenance count does not match stored rows")
	}
	for i := range prompts {
		if err := s.attachPromptProvenance(ctx, &prompts[i], provenanceIDs[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *readStore) attachSessionSummariesProvenance(ctx context.Context, summaries []SessionSummary, provenanceIDs []sql.NullInt64) error {
	if len(summaries) != len(provenanceIDs) {
		return fmt.Errorf("provenance count does not match stored rows")
	}
	for i := range summaries {
		if !provenanceIDs[i].Valid {
			continue
		}
		provenance, err := readProvenance(ctx, s.q, provenanceIDs[i].Int64)
		if err != nil {
			return err
		}
		summaries[i].Provenance = provenance
	}
	return nil
}

func (s *readStore) attachTimelineEntryProvenance(ctx context.Context, entry *TimelineEntry, provenanceID sql.NullInt64) error {
	if entry == nil || !provenanceID.Valid {
		return nil
	}
	provenance, err := readProvenance(ctx, s.q, provenanceID.Int64)
	if err != nil {
		return err
	}
	entry.Provenance = provenance
	return nil
}

func attachObservationProvenanceTx(ctx context.Context, q readQueries, obs *Observation, provenanceID sql.NullInt64) error {
	if obs == nil || !provenanceID.Valid {
		return nil
	}
	provenance, err := readProvenance(ctx, q, provenanceID.Int64)
	if err != nil {
		return err
	}
	obs.Provenance = provenance
	return nil
}

func hasProvenanceInput(input ProvenanceInput) bool {
	return input != (ProvenanceInput{})
}

// prepareProvenance preserves supplied identities. The existing catalog
// explicitly represents missing information as unknown, and an inapplicable
// MCP client as none. Neither value is a replacement for malformed input.
func prepareProvenance(input ProvenanceInput) (ProvenanceInput, error) {
	if err := protocol.ValidateProvenanceIdentities(input.AgentID, input.SourceKindID, input.ToolID, input.ModelID, input.MCPClientID); err != nil {
		return ProvenanceInput{}, err
	}
	if input.AgentID == "" {
		input.AgentID = AgentUnknown
	}
	if input.SourceKindID == "" {
		input.SourceKindID = SourceUnknown
	}
	if input.ToolID == "" {
		input.ToolID = ToolUnknown
	}
	if input.ModelID == "" {
		input.ModelID = ModelUnknown
	}
	if input.MCPClientID == "" {
		if input.SourceKindID == SourceMCP {
			input.MCPClientID = MCPClientUnknown
		} else {
			input.MCPClientID = MCPClientNone
		}
	}
	if input.SourceKindID == SourceMCP && input.MCPClientID == MCPClientNone {
		return ProvenanceInput{}, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "MCP provenance requires an applicable client identity"}
	}
	return input, nil
}

func displayName(id string) string {
	names := map[string]string{
		"unknown":         "Unknown",
		"none":            "None",
		"cli":             "CLI",
		"codex":           "Codex",
		"claudecode":      "Claude Code",
		"cursor":          "Cursor",
		"opencode":        "OpenCode",
		"pi":              "Pi",
		"mcp":             "MCP",
		"hook":            "Hook",
		"passive_capture": "Passive Capture",
		"import":          "Import",
		"skill":           "Skill",
	}
	if name, ok := names[id]; ok {
		return name
	}
	return strings.ReplaceAll(id, "_", " ")
}

func agentKind(agentID string) string {
	if agentID == AgentCLI {
		return "cli"
	}
	if agentID == AgentUnknown {
		return "unknown"
	}
	return "agent"
}


// matchingProvenanceIDs resolves a filter once in the caller's read snapshot.
// JSON null denotes an unrestricted query; an empty array denotes no matches.
// The catalog and the observation query remain entirely in sqlc.
func matchingProvenanceIDs(ctx context.Context, q readQueries, filter protocol.ProvenanceFilter) (string, error) {
	if filter == (protocol.ProvenanceFilter{}) {
		return "null", nil
	}
	return q.GetMatchingProvenanceIDs(ctx, dbgen.GetMatchingProvenanceIDsParams{
		AgentID: filter.AgentID, SourceKindID: filter.SourceKindID, ToolID: filter.ToolID,
		ModelID: filter.ModelID, McpClientID: filter.MCPClientID,
	})
}
