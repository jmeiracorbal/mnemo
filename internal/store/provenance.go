package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
)

const (
	AgentUnknown    = "unknown"
	AgentCLI        = "cli"
	AgentCodex      = "codex"
	AgentClaudeCode = "claudecode"
	AgentCursor     = "cursor"
	AgentOpenCode   = "opencode"
	AgentPi         = "pi"

	SourceUnknown = "unknown"
	SourceCLI     = "cli"
	SourceMCP     = "mcp"
	// SourceAgentAdapter identifies operations sent by an agent-native adapter
	// directly to the controller rather than through MCP stdio.
	SourceAgentAdapter   = "agent_adapter"
	SourcePassiveCapture = "passive_capture"
	SourceDurableEvent   = "durable_event"
	SourceSkill          = "skill"

	ToolUnknown           = "unknown"
	ToolMnemoSave         = "mnemo_save"
	ToolMemSave           = "mem_save"
	ToolMemSavePrompt     = "mem_save_prompt"
	ToolMemSessionSummary = "mem_session_summary"
	ToolMemCapturePassive = "mem_capture_passive"
	ToolMnemoCapture      = "mnemo_capture"

	ModelUnknown     = "unknown"
	MCPClientNone    = "none"
	MCPClientUnknown = "unknown"
)

func CLIProvenance(tool string) ProvenanceInput {
	agent := normalizeCatalogID(firstNonEmpty(getenv("MNEMO_AGENT"), AgentCLI), AgentCLI)
	source := normalizeCatalogID(firstNonEmpty(getenv("MNEMO_SOURCE"), SourceCLI), SourceCLI)
	return ProvenanceInput{
		AgentID:       agent,
		SourceKindID:  source,
		ToolID:        tool,
		ModelID:       getenv("MNEMO_MODEL"),
		ModelProvider: getenv("MNEMO_MODEL_PROVIDER"),
	}
}

func MCPProvenance(tool string) ProvenanceInput {
	agent := normalizeCatalogID(firstNonEmpty(getenv("MNEMO_AGENT"), AgentUnknown), AgentUnknown)
	clientID := normalizeCatalogID(firstNonEmpty(getenv("MNEMO_MCP_CLIENT"), agent), MCPClientUnknown)
	return ProvenanceInput{
		AgentID:          agent,
		SourceKindID:     SourceMCP,
		ToolID:           tool,
		ModelID:          getenv("MNEMO_MODEL"),
		ModelProvider:    getenv("MNEMO_MODEL_PROVIDER"),
		MCPClientID:      clientID,
		MCPClientName:    firstNonEmpty(getenv("MNEMO_MCP_CLIENT_NAME"), displayName(clientID)),
		MCPClientVersion: getenv("MNEMO_MCP_CLIENT_VERSION"),
		MCPTransport:     firstNonEmpty(getenv("MNEMO_MCP_TRANSPORT"), "stdio"),
	}
}

// AgentAdapterProvenance records calls made by a native agent extension. The
// controller receives the adapter identity, so this must not depend on the
// controller process environment.
func AgentAdapterProvenance(agent, tool string) ProvenanceInput {
	return ProvenanceInput{
		AgentID:      normalizeCatalogID(agent, AgentUnknown),
		SourceKindID: SourceAgentAdapter,
		ToolID:       tool,
	}
}

func (s *Store) ensureProvenanceTx(ctx context.Context, tx WriteTransaction, input ProvenanceInput) (int64, error) {
	q := tx.writeQueries()
	normalized := normalizeProvenance(input)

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
	return strings.TrimSpace(input.AgentID) != "" ||
		strings.TrimSpace(input.SourceKindID) != "" ||
		strings.TrimSpace(input.ToolID) != "" ||
		strings.TrimSpace(input.ModelID) != "" ||
		strings.TrimSpace(input.ModelProvider) != "" ||
		strings.TrimSpace(input.MCPClientID) != "" ||
		strings.TrimSpace(input.MCPClientName) != "" ||
		strings.TrimSpace(input.MCPClientVersion) != "" ||
		strings.TrimSpace(input.MCPTransport) != ""
}

func normalizeProvenance(input ProvenanceInput) ProvenanceInput {
	agentID := normalizeCatalogID(input.AgentID, AgentUnknown)
	sourceID := normalizeCatalogID(input.SourceKindID, SourceUnknown)
	toolID := normalizeCatalogID(input.ToolID, ToolUnknown)
	modelID := normalizeCatalogID(input.ModelID, ModelUnknown)
	mcpClientID := normalizeCatalogID(input.MCPClientID, MCPClientNone)
	if sourceID == SourceMCP && mcpClientID == MCPClientNone {
		mcpClientID = MCPClientUnknown
	}
	mcpName := strings.TrimSpace(input.MCPClientName)
	if mcpName == "" {
		mcpName = displayName(mcpClientID)
	}
	return ProvenanceInput{
		AgentID:          agentID,
		SourceKindID:     sourceID,
		ToolID:           toolID,
		ModelID:          modelID,
		ModelProvider:    strings.TrimSpace(input.ModelProvider),
		MCPClientID:      mcpClientID,
		MCPClientName:    mcpName,
		MCPClientVersion: strings.TrimSpace(input.MCPClientVersion),
		MCPTransport:     strings.TrimSpace(input.MCPTransport),
	}
}

func normalizeCatalogID(value, fallback string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return fallback
	}
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/' {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	normalized := strings.Trim(b.String(), "-")
	if normalized == "" {
		return fallback
	}
	return normalized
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

var getenv = func(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
