package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestProvenanceIsStoredInQueryableTables(t *testing.T) {
	s := newTestStore(t)
	provenance := ProvenanceInput{
		AgentID:          "codex",
		SourceKindID:     SourceMCP,
		ToolID:           "mem_save",
		ModelID:          "gpt-5.1-codex",
		ModelProvider:    "openai",
		MCPClientID:      "codex",
		MCPClientName:    "Codex",
		MCPClientVersion: "1.2.3",
		MCPTransport:     "stdio",
	}

	sProvenance, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-provenance", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	session, err := s.GetSession(context.Background(), sProvenance)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if session.Provenance != nil {
		t.Fatalf("CreateSession stored provenance: %+v", session.Provenance)
	}
	obsID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID:  sProvenance,
		Type:       "decision",
		Title:      "Provenance",
		Content:    "Record provenance in normalized tables",
		Project:    "mnemo",
		Scope:      "project",
		Provenance: provenance,
	})
	if err != nil {
		t.Fatalf("add observation: %v", err)
	}
	if _, err := s.AddPrompt(context.Background(), AddPromptParams{
		SessionID:  sProvenance,
		Content:    "Remember which agent wrote this",
		Project:    "mnemo",
		Provenance: provenance,
	}); err != nil {
		t.Fatalf("add prompt: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), obsID)
	if err != nil {
		t.Fatalf("get observation: %v", err)
	}
	if obs.Provenance == nil {
		t.Fatal("expected observation provenance")
	}
	if obs.Provenance.AgentID != "codex" || obs.Provenance.ToolID != "mem_save" || obs.Provenance.ModelID != "gpt-5.1-codex" {
		t.Fatalf("unexpected observation provenance: %+v", obs.Provenance)
	}

	afterID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID:  sProvenance,
		Type:       "decision",
		Title:      "Provenance read paths",
		Content:    "Keep provenance visible from list and timeline read paths",
		Project:    "mnemo",
		Scope:      "project",
		Provenance: provenance,
	})
	if err != nil {
		t.Fatalf("add second observation: %v", err)
	}
	assertCodexProvenance := func(t *testing.T, got *Provenance) {
		t.Helper()
		if got == nil {
			t.Fatal("expected provenance")
		}
		if got.AgentID != "codex" || got.SourceKindID != SourceMCP || got.ToolID != "mem_save" {
			t.Fatalf("unexpected provenance: %+v", got)
		}
	}
	recent, err := s.RecentObservations(context.Background(), "mnemo", "project", 10)
	if err != nil {
		t.Fatalf("recent observations: %v", err)
	}
	if len(recent) != 2 {
		t.Fatalf("expected 2 recent observations, got %d", len(recent))
	}
	for _, observation := range recent {
		assertCodexProvenance(t, observation.Provenance)
	}
	search, err := s.Search(context.Background(), "provenance", SearchOptions{Project: "mnemo", Scope: "project", Limit: 10})
	if err != nil {
		t.Fatalf("search observations: %v", err)
	}
	if len(search) == 0 {
		t.Fatal("expected search results")
	}
	assertCodexProvenance(t, search[0].Provenance)
	timeline, err := s.Timeline(context.Background(), obsID, 1, 1)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	if timeline.Focus.Provenance == nil || len(timeline.After) != 1 || timeline.After[0].ID != afterID {
		t.Fatalf("unexpected timeline provenance/result: %+v", timeline)
	}
	assertCodexProvenance(t, timeline.Focus.Provenance)
	assertCodexProvenance(t, timeline.After[0].Provenance)
	recentPrompts, err := s.RecentPrompts(context.Background(), "mnemo", 10)
	if err != nil {
		t.Fatalf("recent prompts: %v", err)
	}
	if len(recentPrompts) != 1 {
		t.Fatalf("expected 1 recent prompt, got %d", len(recentPrompts))
	}
	assertCodexProvenance(t, recentPrompts[0].Provenance)
	promptSearch, err := s.SearchPrompts(context.Background(), "agent", "mnemo", 10)
	if err != nil {
		t.Fatalf("search prompts: %v", err)
	}
	if len(promptSearch) != 1 {
		t.Fatalf("expected 1 prompt search result, got %d", len(promptSearch))
	}
	assertCodexProvenance(t, promptSearch[0].Provenance)
	recentSessions, err := s.RecentSessions(context.Background(), "mnemo", 10)
	if err != nil {
		t.Fatalf("recent sessions: %v", err)
	}
	if len(recentSessions) != 1 {
		t.Fatalf("expected 1 recent session, got %d", len(recentSessions))
	}

	var agentID, sourceID, toolID, modelID, provider, clientVersion string
	err = s.db.QueryRow(`
		SELECT p.agent_id, p.source_kind_id, p.tool_id, p.model_id, m.provider, mc.version
		FROM observations o
		JOIN provenance_contexts p ON p.id = o.provenance_id
		JOIN models m ON m.id = p.model_id
		JOIN mcp_clients mc ON mc.id = p.mcp_client_id
		WHERE o.id = ?`, obsID).Scan(&agentID, &sourceID, &toolID, &modelID, &provider, &clientVersion)
	if err != nil {
		t.Fatalf("query observation provenance: %v", err)
	}
	if agentID != "codex" || sourceID != SourceMCP || toolID != "mem_save" ||
		modelID != "gpt-5.1-codex" || provider != "openai" || clientVersion != "1.2.3" {
		t.Fatalf("unexpected SQL provenance: agent=%s source=%s tool=%s model=%s provider=%s client=%s",
			agentID, sourceID, toolID, modelID, provider, clientVersion)
	}
}

func TestProvenanceMigrationKeepsLegacyRowsWritable(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "memory.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY,
			project TEXT NOT NULL,
			directory TEXT NOT NULL,
			started_at TEXT NOT NULL DEFAULT (datetime('now')),
			ended_at TEXT,
			summary TEXT
		);
		CREATE TABLE observations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			type TEXT NOT NULL,
			title TEXT NOT NULL,
			content TEXT NOT NULL,
			tool_name TEXT,
			project TEXT,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE user_prompts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			content TEXT NOT NULL,
			project TEXT,
			created_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		INSERT INTO sessions (id, project, directory) VALUES ('s1', 'mnemo', '/tmp/mnemo');
		INSERT INTO observations (session_id, type, title, content, project) VALUES ('s1', 'legacy', 'Legacy', 'Legacy content', 'mnemo');
		INSERT INTO user_prompts (session_id, content, project) VALUES ('s1', 'Legacy prompt', 'mnemo');
	`)
	if err != nil {
		_ = db.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	cfg := mustDefaultConfig(t)
	cfg.DataDir = dataDir
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("new store after legacy schema: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	for _, check := range []struct {
		table  string
		column string
	}{
		{"sessions", "provenance_id"},
		{"observations", "provenance_id"},
		{"user_prompts", "provenance_id"},
	} {
		var found int
		err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, check.table, check.column).Scan(&found)
		if err != nil {
			t.Fatalf("pragma %s.%s: %v", check.table, check.column, err)
		}
		if found != 1 {
			t.Fatalf("expected %s.%s to exist", check.table, check.column)
		}
	}

	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: "s1",
		Type:      "decision",
		Title:     "Modern",
		Content:   "Modern content after migration",
		Scope:     "project",
	}); err != nil {
		t.Fatalf("add observation without provenance after migration: %v", err)
	}
}

func TestProvenancePreservesSuppliedIdentitiesAndRejectsMalformedOnes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	session := newTestSession(t, s, "provenance-identity", "mnemo")
	for _, model := range []string{"Model:A", "model-a"} {
		id, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: session, Project: "mnemo", Type: "note",
			Title: model, Content: model, Strict: true,
			Provenance: ProvenanceInput{AgentID: "codex", SourceKindID: SourceMCP, ToolID: "mem_save", ModelID: model},
		})
		if err != nil {
			t.Fatal(err)
		}
		observation, err := s.GetObservation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if observation.Provenance == nil || observation.Provenance.ModelID != model ||
			observation.Provenance.MCPClientID != MCPClientUnknown || observation.Provenance.MCPClientName != "Unknown" {
			t.Fatalf("provenance identity substituted: %+v", observation.Provenance)
		}
	}
	for _, invalid := range []string{" ", " bad-id", "bad\nidentity"} {
		_, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: session, Project: "mnemo", Type: "note",
			Title: "invalid", Content: "must not be stored",
			Provenance: ProvenanceInput{AgentID: invalid},
		})
		var coded *protocol.Error
		if !errors.As(err, &coded) || coded.Code != protocol.CodeInvalidRequest {
			t.Fatalf("malformed provenance was accepted: %v", err)
		}
	}
	count, err := s.ObsCount(ctx, session)
	if err != nil || count != 2 {
		t.Fatalf("invalid provenance left effects: %d (%v)", count, err)
	}
}

// Catalog metadata updates are partial: omission is not an instruction to
// erase known metadata. Exercise the real SQL through the observation path.
func TestProvenanceCatalogPreservesOmittedMetadata(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	session := newTestSession(t, s, "catalog-metadata", "mnemo")
	identity := ProvenanceInput{
		AgentID: "codex", SourceKindID: SourceMCP, ToolID: "mem_save",
		ModelID: "catalog-model", MCPClientID: "catalog-client",
	}
	write := func(title string, input ProvenanceInput) int64 {
		t.Helper()
		id, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: session, Project: "mnemo", Type: "note",
			Title: title, Content: title, Strict: true, Provenance: input,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	check := func(id int64, want ProvenanceInput) {
		t.Helper()
		obs, err := s.GetObservation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		p := obs.Provenance
		if p == nil || p.ModelID != want.ModelID || p.MCPClientID != want.MCPClientID ||
			p.ModelProvider != want.ModelProvider || p.MCPClientName != want.MCPClientName ||
			p.MCPClientVersion != want.MCPClientVersion || p.MCPClientTransport != want.MCPTransport {
			t.Fatalf("unexpected catalog metadata: %+v, want %+v", p, want)
		}
	}
	first := write("initial identity without metadata", identity)
	check(first, identity)

	complete := identity
	complete.ModelProvider = "provider-a"
	complete.MCPClientName = "client-a"
	complete.MCPClientVersion = "1.0"
	complete.MCPTransport = "stdio"
	second := write("explicit catalog metadata", complete)
	check(first, complete)
	check(second, complete)

	third := write("metadata omitted", identity)
	check(first, complete)
	check(second, complete)
	check(third, complete)

	update := identity
	update.MCPClientVersion = "2.0"
	update.ModelProvider = "provider-b"
	fourth := write("explicit partial update", update)
	complete.MCPClientVersion = update.MCPClientVersion
	complete.ModelProvider = update.ModelProvider
	for _, id := range []int64{first, second, third, fourth} {
		check(id, complete)
	}

	other := identity
	other.ModelID = "unrelated-model"
	other.MCPClientID = "unrelated-client"
	check(write("unrelated identity", other), other)
	check(first, complete)
}
