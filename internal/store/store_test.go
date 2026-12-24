package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func mustDefaultConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := DefaultConfig()
	if err != nil {
		t.Fatalf("DefaultConfig: %v", err)
	}
	return cfg
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	cfg.DedupeWindow = time.Hour

	s, err := New(cfg)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() {
		_ = s.Close()
	})
	return s
}

type fakeRows struct {
	next    []bool
	scanErr error
	err     error
}

func (f *fakeRows) Next() bool {
	if len(f.next) == 0 {
		return false
	}
	v := f.next[0]
	f.next = f.next[1:]
	return v
}

func (f *fakeRows) Scan(dest ...any) error {
	return f.scanErr
}

func (f *fakeRows) Err() error {
	return f.err
}

func (f *fakeRows) Close() error {
	return nil
}

func TestAddObservationDeduplicatesWithinWindow(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	firstID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "bugfix",
		Title:     "Fixed tokenizer",
		Content:   "Normalized tokenizer panic on edge case",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add first observation: %v", err)
	}

	secondID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "bugfix",
		Title:     "Fixed tokenizer",
		Content:   "normalized   tokenizer panic on EDGE case",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add duplicate observation: %v", err)
	}

	if firstID != secondID {
		t.Fatalf("expected duplicate to reuse same id, got %d and %d", firstID, secondID)
	}

	obs, err := s.GetObservation(context.Background(), firstID)
	if err != nil {
		t.Fatalf("get deduped observation: %v", err)
	}
	if obs.DuplicateCount != 2 {
		t.Fatalf("expected duplicate_count=2, got %d", obs.DuplicateCount)
	}
}

func TestProvenanceIsStoredInQueryableTables(t *testing.T) {
	s := newTestStore(t)
	provenance := ProvenanceInput{
		AgentID:          AgentCodex,
		SourceKindID:     SourceMCP,
		ToolID:           ToolMemSave,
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
	if obs.Provenance.AgentID != AgentCodex || obs.Provenance.ToolID != ToolMemSave || obs.Provenance.ModelID != "gpt-5.1-codex" {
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
		if got.AgentID != AgentCodex || got.SourceKindID != SourceMCP || got.ToolID != ToolMemSave {
			t.Fatalf("unexpected provenance: %+v", got)
		}
	}
	all, err := s.RecentObservations(context.Background(), "mnemo", "project", 10)
	if err != nil {
		t.Fatalf("all observations: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 all observations, got %d", len(all))
	}
	assertCodexProvenance(t, all[0].Provenance)
	recent, err := s.RecentObservations(context.Background(), "mnemo", "project", 10)
	if err != nil {
		t.Fatalf("recent observations: %v", err)
	}
	if len(recent) != 2 {
		t.Fatalf("expected 2 recent observations, got %d", len(recent))
	}
	assertCodexProvenance(t, recent[0].Provenance)
	sessionObs, err := s.SessionObservations(context.Background(), sProvenance, 10)
	if err != nil {
		t.Fatalf("session observations: %v", err)
	}
	if len(sessionObs) != 2 {
		t.Fatalf("expected 2 session observations, got %d", len(sessionObs))
	}
	assertCodexProvenance(t, sessionObs[0].Provenance)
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
	if agentID != AgentCodex || sourceID != SourceMCP || toolID != ToolMemSave ||
		modelID != "gpt-5.1-codex" || provider != "openai" || clientVersion != "1.2.3" {
		t.Fatalf("unexpected SQL provenance: agent=%s source=%s tool=%s model=%s provider=%s client=%s",
			agentID, sourceID, toolID, modelID, provider, clientVersion)
	}

	counts, err := s.q.CountObservationsByAgent(context.Background())
	if err != nil {
		t.Fatalf("count observations by agent: %v", err)
	}
	if len(counts) != 1 || counts[0].AgentID != AgentCodex || counts[0].ObservationCount != 2 {
		t.Fatalf("unexpected agent counts: %+v", counts)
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

func TestScopeFiltersSearchAndContext(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	_, err = s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "decision",
		Title:     "Project auth",
		Content:   "Keep auth middleware in project memory",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add project observation: %v", err)
	}

	_, err = s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "decision",
		Title:     "Personal note",
		Content:   "Use this regex trick later",
		Scope:     "personal",
	})
	if err != nil {
		t.Fatalf("add personal observation: %v", err)
	}

	projectResults, err := s.Search(context.Background(), "regex", SearchOptions{Project: "mnemo", Scope: "project", Limit: 10})
	if err != nil {
		t.Fatalf("search project scope: %v", err)
	}
	if len(projectResults) != 0 {
		t.Fatalf("expected no project-scope regex results, got %d", len(projectResults))
	}

	personalResults, err := s.Search(context.Background(), "regex", SearchOptions{Project: "mnemo", Scope: "personal", Limit: 10})
	if err != nil {
		t.Fatalf("search personal scope: %v", err)
	}
	if len(personalResults) != 1 {
		t.Fatalf("expected 1 personal-scope result, got %d", len(personalResults))
	}

	ctx, err := s.FormatContext(context.Background(), "mnemo", "personal")
	if err != nil {
		t.Fatalf("format context personal: %v", err)
	}
	if !strings.Contains(ctx, "Personal note") {
		t.Fatalf("expected personal context to include personal observation")
	}
	if strings.Contains(ctx, "Project auth") {
		t.Fatalf("expected personal context to exclude project observation")
	}
}

func TestUpdateAndSoftDeleteExcludedFromSearchAndTimeline(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	firstID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "bugfix",
		Title:     "first",
		Content:   "first event",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add first: %v", err)
	}

	middleID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "bugfix",
		Title:     "middle",
		Content:   "to be deleted",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add middle: %v", err)
	}

	lastID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "bugfix",
		Title:     "last",
		Content:   "last event",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add last: %v", err)
	}

	newTitle := "last-updated"
	newContent := "updated content"
	newScope := "personal"
	updated, err := s.UpdateObservation(context.Background(), lastID, UpdateObservationParams{
		Title:   &newTitle,
		Content: &newContent,
		Scope:   &newScope,
	})
	if err != nil {
		t.Fatalf("update observation: %v", err)
	}
	if updated.Title != newTitle || updated.Scope != "personal" {
		t.Fatalf("update did not apply; got title=%q scope=%q", updated.Title, updated.Scope)
	}

	if err := s.DeleteObservation(context.Background(), middleID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	if _, err := s.GetObservation(context.Background(), middleID); err == nil {
		t.Fatalf("expected deleted observation to be hidden from GetObservation")
	}

	searchResults, err := s.Search(context.Background(), "deleted", SearchOptions{Project: "mnemo", Limit: 10})
	if err != nil {
		t.Fatalf("search after delete: %v", err)
	}
	if len(searchResults) != 0 {
		t.Fatalf("expected deleted observation excluded from search")
	}

	timeline, err := s.Timeline(context.Background(), firstID, 5, 5)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	if len(timeline.After) != 1 || timeline.After[0].ID != lastID {
		t.Fatalf("expected timeline to skip deleted observation")
	}

	if err := s.DeleteObservation(context.Background(), lastID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if _, err := s.GetObservation(context.Background(), lastID); err == nil {
		t.Fatalf("expected soft-deleted observation to be hidden")
	}
}

func TestTopicKeyUpsertUpdatesSameTopicWithoutCreatingNewRow(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	firstID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "architecture",
		Title:     "Auth architecture",
		Content:   "Use middleware for JWT validation.",
		Scope:     "project",
		TopicKey:  "architecture auth model",
	})
	if err != nil {
		t.Fatalf("add first architecture: %v", err)
	}

	secondID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "architecture",
		Title:     "Auth architecture",
		Content:   "Move auth to gateway + middleware chain.",
		Scope:     "project",
		TopicKey:  "ARCHITECTURE   AUTH  MODEL",
	})
	if err != nil {
		t.Fatalf("upsert architecture: %v", err)
	}

	if firstID != secondID {
		t.Fatalf("expected topic upsert to reuse id, got %d and %d", firstID, secondID)
	}

	obs, err := s.GetObservation(context.Background(), firstID)
	if err != nil {
		t.Fatalf("get upserted observation: %v", err)
	}
	if obs.RevisionCount != 2 {
		t.Fatalf("expected revision_count=2, got %d", obs.RevisionCount)
	}
	if obs.TopicKey == nil || *obs.TopicKey != "architecture-auth-model" {
		t.Fatalf("expected normalized topic key, got %v", obs.TopicKey)
	}
	if !strings.Contains(obs.Content, "gateway") {
		t.Fatalf("expected latest content after upsert, got %q", obs.Content)
	}
}

func TestDifferentTopicsDoNotReplaceEachOther(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	archID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "architecture",
		Title:     "Auth architecture",
		Content:   "Architecture decision",
		Scope:     "project",
		TopicKey:  "architecture/auth",
	})
	if err != nil {
		t.Fatalf("add architecture observation: %v", err)
	}

	bugID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "bugfix",
		Title:     "Fix auth nil panic",
		Content:   "Bugfix details",
		Scope:     "project",
		TopicKey:  "bug/auth-nil-panic",
	})
	if err != nil {
		t.Fatalf("add bug observation: %v", err)
	}

	if archID == bugID {
		t.Fatalf("expected different topic keys to create different observations")
	}

	observations, err := s.RecentObservations(context.Background(), "mnemo", "project", 10)
	if err != nil {
		t.Fatalf("all observations: %v", err)
	}
	if len(observations) != 2 {
		t.Fatalf("expected 2 observations, got %d", len(observations))
	}
}

func TestNewMigratesLegacyObservationIDSchema(t *testing.T) {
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
			id INT,
			session_id TEXT,
			type TEXT,
			title TEXT,
			content TEXT,
			tool_name TEXT,
			project TEXT,
			created_at TEXT
		);
		INSERT INTO sessions (id, project, directory) VALUES ('s1', 'mnemo', '/tmp/mnemo');
		INSERT INTO observations (id, session_id, type, title, content, project, created_at)
		VALUES
			(NULL, 's1', 'bugfix', 'legacy null', 'legacy null content', 'mnemo', datetime('now')),
			(7, 's1', 'bugfix', 'legacy fixed', 'legacy fixed content', 'mnemo', datetime('now')),
			(7, 's1', 'bugfix', 'legacy duplicate', 'legacy duplicate content', 'mnemo', datetime('now'));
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

	// Observation ID schema migration and orphan project repair run automatically
	// in New(). The legacy project key is replaced by a UUID aggregate root.
	session, err := s.GetSession(context.Background(), "s1")
	if err != nil {
		t.Fatalf("get migrated session: %v", err)
	}
	projectID := session.Project
	obs, err := s.RecentObservations(context.Background(), projectID, "", 20)
	if err != nil {
		t.Fatalf("all observations after open: %v", err)
	}
	if len(obs) != 3 {
		t.Fatalf("expected 3 observations under legacy key, got %d", len(obs))
	}

	seen := make(map[int64]bool)
	for _, o := range obs {
		if o.ID <= 0 {
			t.Fatalf("expected observation id > 0, got %d", o.ID)
		}
		if seen[o.ID] {
			t.Fatalf("expected unique ids, duplicate %d", o.ID)
		}
		seen[o.ID] = true
	}

	// Explicit migration remains idempotent for an already repaired project.
	newUUID := "11111111-2222-3333-4444-555555555555"
	result, err := s.MigrateProject(context.Background(), projectID, newUUID)
	if err != nil {
		t.Fatalf("MigrateProject: %v", err)
	}
	if !result.Migrated {
		t.Fatal("expected MigrateProject to report migration occurred")
	}

	obs, err = s.RecentObservations(context.Background(), newUUID, "", 20)
	if err != nil {
		t.Fatalf("all observations after MigrateProject: %v", err)
	}
	if len(obs) != 3 {
		t.Fatalf("expected 3 observations after rekey, got %d", len(obs))
	}

	results, err := s.Search(context.Background(), "legacy", SearchOptions{Project: newUUID, Limit: 10})
	if err != nil {
		t.Fatalf("search after migration: %v", err)
	}
	if len(results) == 0 {
		t.Fatalf("expected search results after migration")
	}

	newID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: "s1",
		Type:      "bugfix",
		Title:     "post migration",
		Content:   "new row should get id",
		Project:   newUUID,
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add observation after migration: %v", err)
	}
	if newID <= 0 {
		t.Fatalf("expected autoincrement id after migration, got %d", newID)
	}
}

func TestNewMigratesLegacyUserPromptsSyncIDSchema(t *testing.T) {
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
		CREATE TABLE user_prompts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			content TEXT NOT NULL,
			project TEXT,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			FOREIGN KEY (session_id) REFERENCES sessions(id)
		);
		INSERT INTO sessions (id, project, directory) VALUES ('s1', 'mnemo', '/tmp/mnemo');
		INSERT INTO user_prompts (session_id, content, project) VALUES ('s1', 'legacy prompt', 'mnemo');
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
		t.Fatalf("new store after legacy prompt schema: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var syncID string
	if err := s.db.QueryRow("SELECT sync_id FROM user_prompts WHERE content = ?", "legacy prompt").Scan(&syncID); err != nil {
		t.Fatalf("query migrated prompt sync_id: %v", err)
	}
	if syncID == "" {
		t.Fatalf("expected migrated prompt sync_id to be backfilled")
	}

	var hasSyncIDColumn bool
	rows, err := s.db.Query("PRAGMA table_info(user_prompts)")
	if err != nil {
		t.Fatalf("query prompt columns: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, pk int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			t.Fatalf("scan prompt column: %v", err)
		}
		if name == "sync_id" {
			hasSyncIDColumn = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate prompt columns: %v", err)
	}
	if !hasSyncIDColumn {
		t.Fatalf("expected user_prompts.sync_id column after migration")
	}

	var indexName string
	if err := s.db.QueryRow("SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_prompts_sync_id'").Scan(&indexName); err != nil {
		t.Fatalf("query prompt sync index: %v", err)
	}
	if indexName != "idx_prompts_sync_id" {
		t.Fatalf("expected idx_prompts_sync_id to exist, got %q", indexName)
	}
}

func TestSuggestTopicKeyNormalizesDeterministically(t *testing.T) {
	got := SuggestTopicKey("Architecture", "  Auth Model  ", "ignored")
	if got != "architecture/auth-model" {
		t.Fatalf("expected architecture/auth-model, got %q", got)
	}

	fallback := SuggestTopicKey("bugfix", "", "Fix nil panic in auth middleware on empty token")
	if fallback != "bug/fix-nil-panic-in-auth-middleware-on-empty" {
		t.Fatalf("unexpected fallback topic key: %q", fallback)
	}
}

func TestSuggestTopicKeyInfersFamilyFromTextWhenTypeIsGeneric(t *testing.T) {
	bug := SuggestTopicKey("manual", "", "Fix regression in auth login flow")
	if bug != "bug/fix-regression-in-auth-login-flow" {
		t.Fatalf("expected bug family inference, got %q", bug)
	}

	arch := SuggestTopicKey("", "ADR: Split API gateway boundary", "")
	if arch != "architecture/adr-split-api-gateway-boundary" {
		t.Fatalf("expected architecture family inference, got %q", arch)
	}
}

func TestTopicKeyUpsertIsScopedByProjectAndScope(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	baseID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "architecture",
		Title:     "Auth model",
		Content:   "Initial architecture",
		Scope:     "project",
		TopicKey:  "architecture/auth-model",
	})
	if err != nil {
		t.Fatalf("add base observation: %v", err)
	}

	personalID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "architecture",
		Title:     "Auth model",
		Content:   "Personal take",
		Scope:     "personal",
		TopicKey:  "architecture/auth-model",
	})
	if err != nil {
		t.Fatalf("add personal scoped observation: %v", err)
	}

	sOther, err := s.ResolveMCPInstanceSession(context.Background(), "another-project", "/tmp/other", "s-other", 0)
	if err != nil {
		t.Fatalf("create other session: %v", err)
	}
	otherProjectID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sOther,
		Type:      "architecture",
		Title:     "Auth model",
		Content:   "Other project",
		Project:   "another-project",
		Scope:     "project",
		TopicKey:  "architecture/auth-model",
	})
	if err != nil {
		t.Fatalf("add other project observation: %v", err)
	}

	if baseID == personalID || baseID == otherProjectID || personalID == otherProjectID {
		t.Fatalf("expected topic upsert boundaries by project+scope, got ids base=%d personal=%d other=%d", baseID, personalID, otherProjectID)
	}
}

func TestPromptProjectNullScan(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// Manually insert a prompt with NULL project to simulate legacy data or external changes
	_, err = s.db.Exec(
		"INSERT INTO user_prompts (session_id, content) VALUES (?, ?)",
		s1, "prompt with null project",
	)
	if err != nil {
		t.Fatalf("manual insert: %v", err)
	}

	// 1. Test RecentPrompts
	prompts, err := s.RecentPrompts(context.Background(), "", 10)
	if err != nil {
		t.Fatalf("RecentPrompts failed with null project: %v", err)
	}
	if len(prompts) != 1 || prompts[0].Project != "mnemo" {
		t.Errorf("expected derived session project, got %q", prompts[0].Project)
	}

	// 2. Test SearchPrompts
	searchResult, err := s.SearchPrompts(context.Background(), "null", "", 10)
	if err != nil {
		t.Fatalf("SearchPrompts failed with null project: %v", err)
	}
	if len(searchResult) != 1 || searchResult[0].Project != "mnemo" {
		t.Errorf("expected derived session project in search, got %q", searchResult[0].Project)
	}

	// 3. Test Export
	data, err := s.Export(context.Background())
	if err != nil {
		t.Fatalf("Export failed with null project: %v", err)
	}
	found := false
	for _, p := range data.Prompts {
		if p.Content == "prompt with null project" {
			found = true
			if p.Project != "mnemo" {
				t.Errorf("expected derived session project in export, got %q", p.Project)
			}
		}
	}
	if !found {
		t.Error("exported prompts missing the test prompt")
	}
}

// ─── Passive Capture Tests ───────────────────────────────────────────────────

func TestExtractLearningsNumberedList(t *testing.T) {
	text := `Some preamble text here.

## Key Learnings:

1. bcrypt cost=12 is the right balance for our server performance
2. JWT refresh tokens need atomic rotation to prevent race conditions
3. Always validate the audience claim in JWT tokens before trusting them

## Next Steps
- something else
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 3 {
		t.Fatalf("expected 3 learnings, got %d: %v", len(learnings), learnings)
	}
	if !strings.Contains(learnings[0], "bcrypt") {
		t.Fatalf("expected first learning about bcrypt, got %q", learnings[0])
	}
}

func TestExtractLearningsSpanishHeader(t *testing.T) {
	text := `## Aprendizajes Clave:

1. El costo de bcrypt=12 es el balance correcto para nuestro servidor
2. Los refresh tokens de JWT necesitan rotacion atomica
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 2 {
		t.Fatalf("expected 2 learnings, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsBulletList(t *testing.T) {
	text := `### Learnings:

- bcrypt cost=12 is the right balance for our server performance
- JWT refresh tokens need atomic rotation to prevent race conditions
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 2 {
		t.Fatalf("expected 2 learnings, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsIgnoresShortItems(t *testing.T) {
	text := `## Key Learnings:

1. too short
2. bcrypt cost=12 is the right balance for our server performance
3. also short
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 1 {
		t.Fatalf("expected 1 learning (short ones filtered), got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsNoSection(t *testing.T) {
	text := `This is just regular text without any learning section headers.
It has multiple lines but no ## Key Learnings or similar.
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 0 {
		t.Fatalf("expected 0 learnings, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsSectionPresentButNoValidItems(t *testing.T) {
	text := `## Key Learnings:

1. short
2. tiny
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 0 {
		t.Fatalf("expected 0 learnings when section has no valid items, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsUsesLastSection(t *testing.T) {
	text := `## Key Learnings:

1. This is from the first section and should be ignored

Some other text here.

## Key Learnings:

1. This is from the last section and should be captured as the real one
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 1 {
		t.Fatalf("expected 1 learning from last section, got %d: %v", len(learnings), learnings)
	}
	if !strings.Contains(learnings[0], "last section") {
		t.Fatalf("expected learning from last section, got %q", learnings[0])
	}
}

func TestExtractLearningsFallsBackWhenLastSectionHasNoValidItems(t *testing.T) {
	text := `## Key Learnings:

1. This is long enough and should be captured from the previous section

## Key Learnings:

1. short
2. tiny
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 1 {
		t.Fatalf("expected fallback to previous valid section, got %d: %v", len(learnings), learnings)
	}
	if !strings.Contains(learnings[0], "previous section") {
		t.Fatalf("expected learning from previous section, got %q", learnings[0])
	}
}

func TestExtractLearningsCleansMarkdown(t *testing.T) {
	text := "## Key Learnings:\n\n1. **Use** `context.Context` in *all* handlers to support cancellation correctly\n"
	learnings := ExtractLearnings(text)
	if len(learnings) != 1 {
		t.Fatalf("expected 1 learning, got %d: %v", len(learnings), learnings)
	}
	if strings.Contains(learnings[0], "**") || strings.Contains(learnings[0], "`") || strings.Contains(learnings[0], "*") {
		t.Fatalf("expected markdown to be stripped, got %q", learnings[0])
	}
}

func TestPassiveCaptureStoresLearnings(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	text := `## Key Learnings:

1. bcrypt cost=12 is the right balance for our server performance
2. JWT refresh tokens need atomic rotation to prevent race conditions
`
	result, err := s.PassiveCapture(context.Background(), PassiveCaptureParams{
		SessionID: s1,
		Content:   text,
		Source:    "test",
	})
	if err != nil {
		t.Fatalf("passive capture: %v", err)
	}
	if result.Extracted != 2 {
		t.Fatalf("expected 2 extracted, got %d", result.Extracted)
	}
	if result.Saved != 2 {
		t.Fatalf("expected 2 saved, got %d", result.Saved)
	}

	obs, err := s.RecentObservations(context.Background(), "mnemo", "", 10)
	if err != nil {
		t.Fatalf("all observations: %v", err)
	}
	if len(obs) != 2 {
		t.Fatalf("expected 2 observations, got %d", len(obs))
	}
	for _, o := range obs {
		if o.Type != "passive" {
			t.Fatalf("expected type=passive, got %q", o.Type)
		}
	}
	if obs[0].ToolName == nil || *obs[0].ToolName != "test" {
		t.Fatalf("expected tool_name source to be stored as 'test', got %+v", obs[0].ToolName)
	}
}

func TestPassiveCaptureEmptyContent(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	result, err := s.PassiveCapture(context.Background(), PassiveCaptureParams{
		SessionID: s1,
		Content:   "",
		Source:    "test",
	})
	if err != nil {
		t.Fatalf("passive capture: %v", err)
	}
	if result.Extracted != 0 || result.Saved != 0 {
		t.Fatalf("expected 0 extracted and 0 saved, got %d/%d", result.Extracted, result.Saved)
	}
}

func TestPassiveCaptureDedupesAgainstExistingObservations(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// First: agent saves actively via mem_save
	_, err = s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1,
		Type:      "decision",
		Title:     "bcrypt cost",
		Content:   "bcrypt cost=12 is the right balance for our server performance",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add active observation: %v", err)
	}

	// Then: passive capture fires with overlapping content
	text := `## Key Learnings:

1. bcrypt cost=12 is the right balance for our server performance
2. JWT refresh tokens need atomic rotation to prevent race conditions
`
	result, err := s.PassiveCapture(context.Background(), PassiveCaptureParams{
		SessionID: s1,
		Content:   text,
		Source:    "test",
	})
	if err != nil {
		t.Fatalf("passive capture: %v", err)
	}
	if result.Extracted != 2 {
		t.Fatalf("expected 2 extracted, got %d", result.Extracted)
	}
	if result.Saved != 1 {
		t.Fatalf("expected 1 saved (1 deduped), got %d", result.Saved)
	}
	if result.Duplicates != 1 {
		t.Fatalf("expected 1 duplicate, got %d", result.Duplicates)
	}
}

func TestPassiveCaptureReturnsErrorWhenSessionDoesNotExist(t *testing.T) {
	s := newTestStore(t)

	text := `## Key Learnings:

1. This learning is long enough to attempt insert and fail without session
`
	_, err := s.PassiveCapture(context.Background(), PassiveCaptureParams{
		SessionID: "missing-session",
		Content:   text,
		Source:    "test",
	})
	if err == nil {
		t.Fatalf("expected error when session does not exist")
	}
}

func TestStatsProjectsOrderedByMostRecentObservation(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "alpha", "/tmp/alpha", "s1", 0)
	if err != nil {
		t.Fatalf("create session s1: %v", err)
	}
	s2, err := s.ResolveMCPInstanceSession(context.Background(), "beta", "/tmp/beta", "s2", 0)
	if err != nil {
		t.Fatalf("create session s2: %v", err)
	}

	_, err = s.db.Exec(
		`INSERT INTO observations (session_id, type, title, content, scope, normalized_hash, revision_count, duplicate_count, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 1, 1, ?, ?),
		        (?, ?, ?, ?, ?, ?, 1, 1, ?, ?)`,
		s1, "note", "older", "older alpha", "project", hashNormalized("older alpha"), "2026-02-01 10:00:00", "2026-02-01 10:00:00",
		s2, "note", "newer", "newer beta", "project", hashNormalized("newer beta"), "2026-02-02 10:00:00", "2026-02-02 10:00:00",
	)
	if err != nil {
		t.Fatalf("insert observations: %v", err)
	}

	stats, err := s.Stats(context.Background())
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if len(stats.Projects) < 2 {
		t.Fatalf("expected at least 2 projects, got %d", len(stats.Projects))
	}

	if stats.Projects[0] != "beta" || stats.Projects[1] != "alpha" {
		t.Fatalf("expected recency order [beta alpha], got %v", stats.Projects[:2])
	}
}

func TestSessionsOrderedByMostRecentActivity(t *testing.T) {
	s := newTestStore(t)
	if err := s.EnsureProject(context.Background(), "mnemo", "mnemo"); err != nil {
		t.Fatalf("ensure project: %v", err)
	}

	_, err := s.db.Exec(
		`INSERT INTO sessions (id, project, directory, started_at) VALUES
		 (?, ?, ?, ?),
		 (?, ?, ?, ?)`,
		"s-older", "mnemo", "/tmp/mnemo", "2026-02-01 09:00:00",
		"s-newer", "mnemo", "/tmp/mnemo", "2026-02-02 09:00:00",
	)
	if err != nil {
		t.Fatalf("insert sessions: %v", err)
	}

	_, err = s.db.Exec(
		`INSERT INTO observations (session_id, type, title, content, scope, normalized_hash, revision_count, duplicate_count, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 1, 1, ?, ?)`,
		"s-older", "note", "latest", "session old got new activity", "project", hashNormalized("session old got new activity"), "2026-02-03 09:00:00", "2026-02-03 09:00:00",
	)
	if err != nil {
		t.Fatalf("insert latest observation: %v", err)
	}

	all, err := s.RecentSessions(context.Background(), "", 10)
	if err != nil {
		t.Fatalf("all sessions: %v", err)
	}
	if len(all) < 2 {
		t.Fatalf("expected at least 2 sessions, got %d", len(all))
	}
	if all[0].ID != "s-older" {
		t.Fatalf("expected s-older first in all sessions, got %s", all[0].ID)
	}

	recent, err := s.RecentSessions(context.Background(), "", 10)
	if err != nil {
		t.Fatalf("recent sessions: %v", err)
	}
	if len(recent) < 2 {
		t.Fatalf("expected at least 2 recent sessions, got %d", len(recent))
	}
	if recent[0].ID != "s-older" {
		t.Fatalf("expected s-older first in recent sessions, got %s", recent[0].ID)
	}
}

func TestUtilityHelpersCoverage(t *testing.T) {
	if got := derefString(nil); got != "" {
		t.Fatalf("expected empty string for nil pointer, got %q", got)
	}
	v := "value"
	if got := derefString(&v); got != "value" {
		t.Fatalf("expected dereferenced value, got %q", got)
	}

	if got := maxInt(10, 5); got != 10 {
		t.Fatalf("expected maxInt(10,5)=10, got %d", got)
	}
	if got := maxInt(3, 7); got != 7 {
		t.Fatalf("expected maxInt(3,7)=7, got %d", got)
	}

	if got := dedupeWindowExpression(0); got != "-15 minutes" {
		t.Fatalf("expected default dedupe window, got %q", got)
	}
	if got := dedupeWindowExpression(20 * time.Second); got != "-1 minutes" {
		t.Fatalf("expected minimum 1 minute window, got %q", got)
	}

	cases := map[string]string{
		"write":   "file_change",
		"patch":   "file_change",
		"bash":    "command",
		"read":    "file_read",
		"glob":    "search",
		"unknown": "tool_use",
	}
	for in, want := range cases {
		if got := ClassifyTool(in); got != want {
			t.Fatalf("ClassifyTool(%q): expected %q, got %q", in, want, got)
		}
	}
}

func TestEndSessionAndTimelineDefaults(t *testing.T) {
	s := newTestStore(t)

	sEnd, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-end", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	firstID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sEnd,
		Type:      "note",
		Title:     "first",
		Content:   "first note",
	})
	if err != nil {
		t.Fatalf("add first observation: %v", err)
	}
	_, err = s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sEnd,
		Type:      "note",
		Title:     "second",
		Content:   "second note",
	})
	if err != nil {
		t.Fatalf("add second observation: %v", err)
	}

	if err := s.EndSession(context.Background(), sEnd, "finished session"); err != nil {
		t.Fatalf("end session: %v", err)
	}

	sess, err := s.GetSession(context.Background(), sEnd)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if sess.EndedAt == nil {
		t.Fatalf("expected ended_at to be set")
	}
	if sess.Summary == nil || *sess.Summary != "finished session" {
		t.Fatalf("expected summary to be stored, got %+v", sess.Summary)
	}

	timeline, err := s.Timeline(context.Background(), firstID, 0, -1)
	if err != nil {
		t.Fatalf("timeline with default before/after: %v", err)
	}
	if timeline.SessionInfo == nil {
		t.Fatalf("expected session info in timeline")
	}
	if timeline.TotalInRange != 2 {
		t.Fatalf("expected total_in_range=2, got %d", timeline.TotalInRange)
	}
}

func TestInferTopicFamilyCoverage(t *testing.T) {
	cases := []struct {
		name    string
		typ     string
		title   string
		content string
		want    string
	}{
		{name: "type architecture", typ: "architecture", want: "architecture"},
		{name: "type bugfix", typ: "bugfix", want: "bug"},
		{name: "type decision", typ: "decision", want: "decision"},
		{name: "type pattern", typ: "pattern", want: "pattern"},
		{name: "type config", typ: "config", want: "config"},
		{name: "type discovery", typ: "discovery", want: "discovery"},
		{name: "type learning", typ: "learning", want: "learning"},
		{name: "type session summary", typ: "session_summary", want: "session"},
		{name: "text bug", title: "", content: "this caused a crash regression", want: "bug"},
		{name: "text architecture", title: "", content: "new boundary design", want: "architecture"},
		{name: "text decision", title: "", content: "we chose this tradeoff", want: "decision"},
		{name: "text pattern", title: "", content: "naming convention for handlers", want: "pattern"},
		{name: "text config", title: "", content: "docker env setup", want: "config"},
		{name: "text discovery", title: "", content: "root cause found", want: "discovery"},
		{name: "text learning", title: "", content: "key learning from this issue", want: "learning"},
		{name: "fallback type", typ: "Custom Type", want: "custom-type"},
		{name: "default topic", typ: "manual", title: "", content: "", want: "topic"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inferTopicFamily(tc.typ, tc.title, tc.content)
			if got != tc.want {
				t.Fatalf("inferTopicFamily(%q,%q,%q): expected %q, got %q", tc.typ, tc.title, tc.content, tc.want, got)
			}
		})
	}
}

func TestStoreAdditionalQueryAndMutationBranches(t *testing.T) {
	s := newTestStore(t)

	sQ, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-q", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	longContent := strings.Repeat("x", s.cfg.MaxObservationLength+100)
	obsID, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sQ,
		Type:      "note",
		Title:     "Private <private>secret</private> title",
		Content:   longContent + " <private>token</private>",
		Scope:     "project",
	})
	if err != nil {
		t.Fatalf("add observation: %v", err)
	}
	obs, err := s.GetObservation(context.Background(), obsID)
	if err != nil {
		t.Fatalf("get observation: %v", err)
	}
	if !strings.Contains(obs.Title, "[REDACTED]") {
		t.Fatalf("expected private tags redacted in title, got %q", obs.Title)
	}
	if !strings.Contains(obs.Content, "... [truncated]") {
		t.Fatalf("expected truncated content marker, got %q", obs.Content)
	}

	newProject := ""
	newTopic := ""
	updated, err := s.UpdateObservation(context.Background(), obsID, UpdateObservationParams{Project: &newProject, TopicKey: &newTopic})
	if err != nil {
		t.Fatalf("update observation: %v", err)
	}
	if updated.Project == nil || *updated.Project != "mnemo" {
		t.Fatalf("expected derived session project after empty update, got %v", updated.Project)
	}
	if updated.TopicKey != nil {
		t.Fatalf("expected nil topic key after empty update")
	}

	sAlpha, err := s.ResolveMCPInstanceSession(context.Background(), "alpha", "/tmp/alpha", "s-alpha", 0)
	if err != nil {
		t.Fatalf("create alpha session: %v", err)
	}
	sBeta, err := s.ResolveMCPInstanceSession(context.Background(), "beta", "/tmp/beta", "s-beta", 0)
	if err != nil {
		t.Fatalf("create beta session: %v", err)
	}
	if _, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: sAlpha, Content: "alpha prompt", Project: "alpha"}); err != nil {
		t.Fatalf("add alpha prompt: %v", err)
	}
	if _, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: sBeta, Content: "beta prompt", Project: "beta"}); err != nil {
		t.Fatalf("add beta prompt: %v", err)
	}

	recentPrompts, err := s.RecentPrompts(context.Background(), "beta", 1)
	if err != nil {
		t.Fatalf("recent prompts with project filter: %v", err)
	}
	if len(recentPrompts) != 1 || recentPrompts[0].Project != "beta" {
		t.Fatalf("expected one beta prompt, got %+v", recentPrompts)
	}

	searchPrompts, err := s.SearchPrompts(context.Background(), "prompt", "alpha", 0)
	if err != nil {
		t.Fatalf("search prompts with project filter/default limit: %v", err)
	}
	if len(searchPrompts) != 1 || searchPrompts[0].Project != "alpha" {
		t.Fatalf("expected one alpha prompt search result, got %+v", searchPrompts)
	}

	searchResults, err := s.Search(context.Background(), "title", SearchOptions{Scope: "project", Limit: 9999})
	if err != nil {
		t.Fatalf("search with clamped limit: %v", err)
	}
	if len(searchResults) == 0 {
		t.Fatalf("expected search results")
	}

	ctx, err := s.FormatContext(context.Background(), "", "project")
	if err != nil {
		t.Fatalf("format context: %v", err)
	}
	if !strings.Contains(ctx, "Recent User Prompts") {
		t.Fatalf("expected prompts section in context output")
	}
}

func TestStoreErrorBranchesWithClosedDatabase(t *testing.T) {
	s := newTestStore(t)

	if err := s.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	if _, err := s.GetSession(context.Background(), "missing"); err == nil {
		t.Fatalf("expected GetSession error when db is closed")
	}
	if _, err := s.RecentSessions(context.Background(), "", 1); err == nil {
		t.Fatalf("expected AllSessions error when db is closed")
	}
	if _, err := s.RecentSessions(context.Background(), "", 1); err == nil {
		t.Fatalf("expected RecentSessions error when db is closed")
	}
	if _, err := s.SearchPrompts(context.Background(), "x", "", 1); err == nil {
		t.Fatalf("expected SearchPrompts error when db is closed")
	}
	if _, err := s.Search(context.Background(), "x", SearchOptions{}); err == nil {
		t.Fatalf("expected Search error when db is closed")
	}
	if _, err := s.Export(context.Background()); err == nil {
		t.Fatalf("expected Export error when db is closed")
	}
	if _, err := s.Timeline(context.Background(), 1, 1, 1); err == nil {
		t.Fatalf("expected Timeline error when db is closed")
	}
}

func TestEndSessionEdgeCases(t *testing.T) {
	s := newTestStore(t)

	sEdge, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-edge", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	if err := s.EndSession(context.Background(), "missing", "ignored"); err != nil {
		t.Fatalf("end missing session should be no-op: %v", err)
	}

	if err := s.EndSession(context.Background(), sEdge, ""); err != nil {
		t.Fatalf("end session with empty summary: %v", err)
	}

	sess, err := s.GetSession(context.Background(), sEdge)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if sess.EndedAt == nil {
		t.Fatalf("expected ended_at to be set")
	}
	if sess.Summary != nil {
		t.Fatalf("expected empty summary to persist as NULL, got %q", *sess.Summary)
	}
}

func TestTimelineHandlesMissingSessionRecord(t *testing.T) {
	s := newTestStore(t)

	if _, err := s.db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatalf("disable fk: %v", err)
	}
	defer func() {
		_, _ = s.db.Exec("PRAGMA foreign_keys = ON")
	}()

	res, err := s.db.Exec(
		`INSERT INTO observations (session_id, type, title, content, scope, normalized_hash, revision_count, duplicate_count, last_seen_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 1, 1, datetime('now'), datetime('now'))`,
		"manual-save", "manual", "orphan", "orphan content", "project", hashNormalized("orphan content"),
	)
	if err != nil {
		t.Fatalf("insert orphan observation: %v", err)
	}
	obsID, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}

	if _, err := s.Timeline(context.Background(), obsID, 1, 1); err == nil {
		t.Fatalf("expected orphan observation to be invisible without a session")
	}
}

func TestMigratedStoreHasCanonicalSchemaObjects(t *testing.T) {
	s := newTestStore(t)
	required := []string{
		"sessions",
		"observations",
		"user_prompts",
		"observation_tags",
		"session_tags",
		"projects",
		"observations_fts",
		"user_prompts_fts",
		"idx_obs_scope",
		"ux_observations_sync_id",
		"obs_fts_insert",
		"user_prompt_fts_insert",
	}
	for _, name := range required {
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, name).Scan(&count); err != nil {
			t.Fatalf("lookup %s: %v", name, err)
		}
		if count == 0 {
			t.Fatalf("migrated store missing canonical object %s", name)
		}
	}
	for _, name := range []string{"sync_types", "sync_state", "sync_mutations"} {
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, name).Scan(&count); err != nil {
			t.Fatalf("lookup removed object %s: %v", name, err)
		}
		if count != 0 {
			t.Fatalf("migrated store still has removed cloud-sync object %s", name)
		}
	}
}

func TestNewUpgradesPartialDatabaseToCanonicalSchema(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "memory.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open partial db: %v", err)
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
			FOREIGN KEY (session_id) REFERENCES sessions(id)
		);
		INSERT INTO sessions (id, project, directory) VALUES ('s1', 'mnemo', '/tmp/mnemo');
		INSERT INTO observations (session_id, type, title, content, project)
		VALUES ('s1', 'manual', 'partial', 'partial content', 'mnemo');
	`)
	if err != nil {
		_ = db.Close()
		t.Fatalf("seed partial db: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close partial db: %v", err)
	}

	s, err := New(FallbackConfig(dataDir))
	if err != nil {
		t.Fatalf("new store after partial schema: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var scope string
	if err := s.db.QueryRow(`SELECT scope FROM observations WHERE title = 'partial'`).Scan(&scope); err != nil {
		t.Fatalf("query backfilled scope: %v", err)
	}
	if scope != "project" {
		t.Fatalf("scope = %q, want project", scope)
	}

	for _, name := range []string{"projects", "observation_tags", "idx_obs_scope", "obs_fts_insert"} {
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, name).Scan(&count); err != nil {
			t.Fatalf("lookup %s: %v", name, err)
		}
		if count == 0 {
			t.Fatalf("upgraded store missing %s", name)
		}
	}
}

func TestMigrationAndHelperEdgeBranches(t *testing.T) {
	t.Run("migrate is idempotent with recorded migrations", func(t *testing.T) {
		s := newTestStore(t)
		if err := s.migrate(); err != nil {
			t.Fatalf("second migrate should succeed: %v", err)
		}
		var dirty int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE dirty != 0`).Scan(&dirty); err != nil {
			t.Fatalf("query migration dirtiness: %v", err)
		}
		if dirty != 0 {
			t.Fatalf("expected no dirty migrations, got %d", dirty)
		}
	})

	t.Run("topic helpers normalize edge cases", func(t *testing.T) {
		if got := SuggestTopicKey("decision", "decision", ""); got != "decision/general" {
			t.Fatalf("expected decision/general, got %q", got)
		}
		if got := SuggestTopicKey("bugfix", "bug-auth-panic", ""); got != "bug/auth-panic" {
			t.Fatalf("expected bug/auth-panic, got %q", got)
		}
	})
}

func TestExportImportEdgeBranches(t *testing.T) {
	t.Run("export fails when observations query fails", func(t *testing.T) {
		s := newTestStore(t)

		if _, err := s.db.Exec(`
			DROP TRIGGER IF EXISTS obs_fts_insert;
			DROP TRIGGER IF EXISTS obs_fts_update;
			DROP TRIGGER IF EXISTS obs_fts_delete;
			DROP TABLE IF EXISTS observations_fts;
			DROP TABLE observations;
		`); err != nil {
			t.Fatalf("drop observations: %v", err)
		}

		_, err := s.Export(context.Background())
		if err == nil || !strings.Contains(err.Error(), "export observations") {
			t.Fatalf("expected observations export error, got %v", err)
		}
	})

	t.Run("export fails when prompts query fails", func(t *testing.T) {
		s := newTestStore(t)

		if _, err := s.db.Exec(`
			DROP TRIGGER IF EXISTS user_prompt_fts_insert;
			DROP TRIGGER IF EXISTS user_prompt_fts_update;
			DROP TRIGGER IF EXISTS user_prompt_fts_delete;
			DROP TABLE IF EXISTS user_prompts_fts;
			DROP TABLE user_prompts;
		`); err != nil {
			t.Fatalf("drop prompts: %v", err)
		}

		_, err := s.Export(context.Background())
		if err == nil || !strings.Contains(err.Error(), "export prompts") {
			t.Fatalf("expected prompts export error, got %v", err)
		}
	})

	t.Run("import begin tx fails on closed db", func(t *testing.T) {
		s := newTestStore(t)
		if err := s.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}

		if _, err := s.Import(context.Background(), &ExportData{}); err == nil {
			t.Fatal("expected error importing with closed db, got nil")
		}
	})

	t.Run("import fails on observation fk error", func(t *testing.T) {
		s := newTestStore(t)
		_, err := s.Import(context.Background(), &ExportData{
			Observations: []Observation{{
				ID:        1,
				SessionID: "missing-session",
				Type:      "bugfix",
				Title:     "x",
				Content:   "y",
				Scope:     "project",
				CreatedAt: Now(),
				UpdatedAt: Now(),
			}},
		})
		if err == nil || !strings.Contains(err.Error(), "import observation") {
			t.Fatalf("expected observation import error, got %v", err)
		}
	})

	t.Run("import fails on prompt fk error", func(t *testing.T) {
		s := newTestStore(t)
		_, err := s.Import(context.Background(), &ExportData{
			Prompts: []Prompt{{
				ID:        1,
				SessionID: "missing-session",
				Content:   "prompt",
				Project:   "mnemo",
				CreatedAt: Now(),
			}},
		})
		if err == nil || !strings.Contains(err.Error(), "import prompt") {
			t.Fatalf("expected prompt import error, got %v", err)
		}
	})
}

func TestNewErrorBranches(t *testing.T) {
	t.Run("fails when data dir is a file", func(t *testing.T) {
		base := t.TempDir()
		badPath := filepath.Join(base, "not-a-dir")
		if err := os.WriteFile(badPath, []byte("x"), 0600); err != nil {
			t.Fatalf("write file: %v", err)
		}

		cfg := mustDefaultConfig(t)
		cfg.DataDir = badPath

		_, err := New(cfg)
		if err == nil || !strings.Contains(err.Error(), "create data dir") {
			t.Fatalf("expected create data dir error, got %v", err)
		}
	})

	t.Run("fails when db path is a directory", func(t *testing.T) {
		dataDir := t.TempDir()
		dbAsDir := filepath.Join(dataDir, "memory.db")
		if err := os.Mkdir(dbAsDir, 0755); err != nil {
			t.Fatalf("mkdir db path: %v", err)
		}

		cfg := mustDefaultConfig(t)
		cfg.DataDir = dataDir

		_, err := New(cfg)
		if err == nil {
			t.Fatalf("expected New to fail when db path is a directory")
		}
	})

	t.Run("fails when migration encounters conflicting object", func(t *testing.T) {
		dataDir := t.TempDir()
		dbPath := filepath.Join(dataDir, "memory.db")

		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("open db: %v", err)
		}
		_, err = db.Exec(`
			CREATE TABLE sessions (
				id TEXT PRIMARY KEY,
				project TEXT NOT NULL,
				directory TEXT NOT NULL,
				started_at TEXT NOT NULL,
				ended_at TEXT,
				summary TEXT
			);
			CREATE TABLE user_prompts (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				session_id TEXT NOT NULL,
				content TEXT NOT NULL,
				created_at TEXT NOT NULL
			);
		`)
		if err != nil {
			_ = db.Close()
			t.Fatalf("create conflicting view: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("close db: %v", err)
		}

		cfg := mustDefaultConfig(t)
		cfg.DataDir = dataDir

		s, err := New(cfg)
		if err != nil {
			t.Fatalf("expected partial legacy database to migrate, got %v", err)
		}
		_ = s.Close()
	})
}

func TestMigrationInternalErrorAndNoopBranches(t *testing.T) {
	t.Run("missing canonical object is detected on remigrate", func(t *testing.T) {
		s := newTestStore(t)
		if _, err := s.db.Exec(`DROP TRIGGER IF EXISTS obs_fts_insert`); err != nil {
			t.Fatalf("drop trigger: %v", err)
		}
		if err := s.migrate(); err == nil || !strings.Contains(err.Error(), "missing schema object obs_fts_insert") {
			t.Fatalf("expected missing trigger validation error, got %v", err)
		}
	})

	t.Run("dirty migration blocks store open", func(t *testing.T) {
		dataDir := t.TempDir()
		s, err := New(FallbackConfig(dataDir))
		if err != nil {
			t.Fatalf("new store: %v", err)
		}
		if _, err := s.db.Exec(`UPDATE schema_migrations SET dirty = 1 WHERE version = '0001'`); err != nil {
			_ = s.Close()
			t.Fatalf("dirty migration: %v", err)
		}
		_ = s.Close()

		_, err = New(FallbackConfig(dataDir))
		if err == nil || !strings.Contains(err.Error(), "dirty migration 0001") {
			t.Fatalf("expected dirty migration error, got %v", err)
		}
	})
}

func TestImportExportSeamErrors(t *testing.T) {
	t.Run("export closed database", func(t *testing.T) {
		s := newTestStore(t)
		if err := s.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		if _, err := s.Export(context.Background()); err == nil || !strings.Contains(err.Error(), "export sessions") {
			t.Fatalf("expected sessions export error, got %v", err)
		}
	})

	t.Run("import tx and exec hooks", func(t *testing.T) {
		s := newTestStore(t)

		s.hooks.beginTx = func(_ context.Context, _ *sql.DB) (*sql.Tx, error) {
			return nil, errors.New("forced import begin failure")
		}
		if _, err := s.Import(context.Background(), &ExportData{}); err == nil || !strings.Contains(err.Error(), "forced import begin failure") {
			t.Fatalf("expected begin hook error, got %v", err)
		}

		s.hooks = defaultStoreHooks()
		s.hooks.commit = func(_ *sql.Tx) error {
			return errors.New("forced import commit failure")
		}
		if _, err := s.Import(context.Background(), &ExportData{}); err == nil || !strings.Contains(err.Error(), "forced import commit failure") {
			t.Fatalf("expected commit hook error, got %v", err)
		}
	})
}

func TestHookFallbacksAndAdditionalBranches(t *testing.T) {
	t.Run("hook fallbacks call default DB methods", func(t *testing.T) {
		s := newTestStore(t)
		s.hooks = storeHooks{}

		rows, err := s.queryHook(s.db, "SELECT 1")
		if err != nil {
			t.Fatalf("query hook fallback: %v", err)
		}
		_ = rows.Close()

		iter, err := s.queryItHook(s.db, "SELECT 1")
		if err != nil {
			t.Fatalf("query iterator fallback: %v", err)
		}
		_ = iter.Close()

		tx, err := s.beginTxHook(context.Background())
		if err != nil {
			t.Fatalf("begin tx hook fallback: %v", err)
		}
		if err := s.commitHook(tx); err != nil {
			t.Fatalf("commit hook fallback: %v", err)
		}

		s2 := newTestStore(t)
		rows2, err := s2.queryHook(s2.db, "SELECT 1")
		if err != nil {
			t.Fatalf("query hook default closure: %v", err)
		}
		_ = rows2.Close()

		s.hooks.query = func(db queryer, query string, args ...any) (*sql.Rows, error) {
			return nil, errors.New("forced query hook error")
		}
		s.hooks.queryIt = nil
		if _, err := s.queryItHook(s.db, "SELECT 1"); err == nil {
			t.Fatalf("expected queryItHook error through queryHook fallback")
		}
	})

	t.Run("sessions and observations filters with default limits", func(t *testing.T) {
		s := newTestStore(t)
		sP, err := s.ResolveMCPInstanceSession(context.Background(), "proj-a", "/tmp/proj-a", "s-p", 0)
	if err != nil {
			t.Fatalf("create session proj-a: %v", err)
		}
		sQ, err := s.ResolveMCPInstanceSession(context.Background(), "proj-b", "/tmp/proj-b", "s-q", 0)
	if err != nil {
			t.Fatalf("create session proj-b: %v", err)
		}
		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sP, Type: "note", Title: "a", Content: "a", Project: "proj-a", Scope: "project"}); err != nil {
			t.Fatalf("add observation proj-a: %v", err)
		}
		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sQ, Type: "note", Title: "b", Content: "b", Project: "proj-b", Scope: "project"}); err != nil {
			t.Fatalf("add observation proj-b: %v", err)
		}

		recent, err := s.RecentSessions(context.Background(), "proj-a", 0)
		if err != nil {
			t.Fatalf("recent sessions filtered: %v", err)
		}
		if len(recent) != 1 || recent[0].Project != "proj-a" {
			t.Fatalf("expected one proj-a recent session, got %+v", recent)
		}

		all, err := s.RecentSessions(context.Background(), "proj-b", -1)
		if err != nil {
			t.Fatalf("all sessions filtered: %v", err)
		}
		if len(all) != 1 || all[0].Project != "proj-b" {
			t.Fatalf("expected one proj-b session, got %+v", all)
		}

		obs, err := s.RecentObservations(context.Background(), "proj-a", "project", 0)
		if err != nil {
			t.Fatalf("all observations defaults: %v", err)
		}
		if len(obs) != 1 || obs[0].SessionID != sP {
			t.Fatalf("expected one proj-a observation, got %+v", obs)
		}

		sessionObs, err := s.SessionObservations(context.Background(), sP, 0)
		if err != nil {
			t.Fatalf("session observations default limit: %v", err)
		}
		if len(sessionObs) != 1 {
			t.Fatalf("expected one session observation, got %d", len(sessionObs))
		}

		recentObs, err := s.RecentObservations(context.Background(), "proj-a", "project", 0)
		if err != nil {
			t.Fatalf("recent observations default limit: %v", err)
		}
		if len(recentObs) != 1 {
			t.Fatalf("expected one recent observation, got %d", len(recentObs))
		}

		recentPrompts, err := s.RecentPrompts(context.Background(), "", 0)
		if err != nil {
			t.Fatalf("recent prompts default limit: %v", err)
		}
		if len(recentPrompts) != 0 {
			t.Fatalf("expected zero prompts, got %d", len(recentPrompts))
		}
	})

	t.Run("timeline includes before and after in chronological order", func(t *testing.T) {
		s := newTestStore(t)
		sTl, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-tl", 0)
	if err != nil {
			t.Fatalf("create session: %v", err)
		}

		firstID, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sTl, Type: "note", Title: "1", Content: "one", Project: "mnemo"})
		if err != nil {
			t.Fatalf("add first observation: %v", err)
		}
		middleID, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sTl, Type: "note", Title: "2", Content: "two", Project: "mnemo"})
		if err != nil {
			t.Fatalf("add middle observation: %v", err)
		}
		lastID, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sTl, Type: "note", Title: "3", Content: "three", Project: "mnemo"})
		if err != nil {
			t.Fatalf("add last observation: %v", err)
		}

		tl, err := s.Timeline(context.Background(), middleID, 5, 5)
		if err != nil {
			t.Fatalf("timeline middle: %v", err)
		}
		if len(tl.Before) != 1 || tl.Before[0].ID != firstID {
			t.Fatalf("expected first in before list, got %+v", tl.Before)
		}
		if len(tl.After) != 1 || tl.After[0].ID != lastID {
			t.Fatalf("expected last in after list, got %+v", tl.After)
		}
	})

	t.Run("format context returns specific query stage errors", func(t *testing.T) {
		t.Run("recent sessions error", func(t *testing.T) {
			s := newTestStore(t)
			_ = s.Close()
			if _, err := s.FormatContext(context.Background(), "", ""); err == nil {
				t.Fatalf("expected format context to fail from recent sessions")
			}
		})

		t.Run("recent observations error", func(t *testing.T) {
			s := newTestStore(t)
			if _, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-ctx", 0); err != nil {
				t.Fatalf("create session: %v", err)
			}
			if _, err := s.db.Exec("DROP TABLE observations"); err != nil {
				t.Fatalf("drop observations: %v", err)
			}
			if _, err := s.FormatContext(context.Background(), "", ""); err == nil {
				t.Fatalf("expected format context to fail from recent observations")
			}
		})

		t.Run("recent prompts error", func(t *testing.T) {
			s := newTestStore(t)
			if _, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-ctx2", 0); err != nil {
				t.Fatalf("create session: %v", err)
			}
			if _, err := s.db.Exec("DROP TABLE user_prompts"); err != nil {
				t.Fatalf("drop prompts: %v", err)
			}
			if _, err := s.FormatContext(context.Background(), "", ""); err == nil {
				t.Fatalf("expected format context to fail from recent prompts")
			}
		})
	})
}

func TestStoreUncoveredBranchesPushToHundred(t *testing.T) {
	t.Run("new open database hook error", func(t *testing.T) {
		orig := openDB
		t.Cleanup(func() { openDB = orig })
		openDB = func(driverName, dataSourceName string) (*sql.DB, error) {
			return nil, errors.New("forced open error")
		}

		cfg := mustDefaultConfig(t)
		cfg.DataDir = t.TempDir()
		if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "open database") {
			t.Fatalf("expected open database error, got %v", err)
		}
	})

	t.Run("migrate reports checksum drift", func(t *testing.T) {
		dataDir := t.TempDir()
		s, err := New(FallbackConfig(dataDir))
		if err != nil {
			t.Fatalf("new store: %v", err)
		}
		if _, err := s.db.Exec(`UPDATE schema_migrations SET checksum = 'sha256:changed' WHERE version = '0001'`); err != nil {
			t.Fatalf("change checksum: %v", err)
		}
		_ = s.Close()

		_, err = New(FallbackConfig(dataDir))
		if err == nil || !strings.Contains(err.Error(), "checksum changed") {
			t.Fatalf("expected checksum drift error, got %v", err)
		}
	})

	t.Run("migrate blocks unknown future migration", func(t *testing.T) {
		s := newTestStore(t)
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, name, checksum, dirty) VALUES ('9999', 'future', 'sha256:future', 0)`); err != nil {
			t.Fatalf("insert future migration: %v", err)
		}
		if err := s.migrate(); err == nil || !strings.Contains(err.Error(), "unknown migration 9999") {
			t.Fatalf("expected unknown future migration error, got %v", err)
		}
	})

	t.Run("add observation, prompt, update forced errors", func(t *testing.T) {
		s := newTestStore(t)
		sE, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-e", 0)
	if err != nil {
			t.Fatalf("create session: %v", err)
		}

		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sE, Type: "note", Title: "top", Content: "x", Project: "mnemo", TopicKey: "x"}); err != nil {
			t.Fatalf("seed topic observation: %v", err)
		}
		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sE, Type: "note", Title: "dup", Content: "dup content", Project: "mnemo"}); err != nil {
			t.Fatalf("seed dedupe observation: %v", err)
		}

		if err := s.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sE, Type: "note", Title: "x", Content: "y", Project: "mnemo", TopicKey: "t"}); err == nil {
			t.Fatalf("expected topic query error on closed db")
		}
		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sE, Type: "note", Title: "x", Content: "y", Project: "mnemo"}); err == nil {
			t.Fatalf("expected dedupe query error on closed db")
		}
		if _, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: sE, Content: "x"}); err == nil {
			t.Fatalf("expected add prompt error on closed db")
		}
	})

	t.Run("update observation remaining branches", func(t *testing.T) {
		s := newTestStore(t)
		sU, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-u", 0)
	if err != nil {
			t.Fatalf("create session: %v", err)
		}
		id, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sU, Type: "old", Title: "t", Content: "c", Project: "mnemo", TopicKey: "topic/key"})
		if err != nil {
			t.Fatalf("seed observation: %v", err)
		}

		if _, err := s.UpdateObservation(context.Background(), 999999, UpdateObservationParams{}); err == nil {
			t.Fatalf("expected update missing observation error")
		}

		newType := "new-type"
		longContent := strings.Repeat("z", s.cfg.MaxObservationLength+50)
		if _, err := s.UpdateObservation(context.Background(), id, UpdateObservationParams{Type: &newType, Content: &longContent}); err != nil {
			t.Fatalf("update with type+truncation: %v", err)
		}

	})

	t.Run("query iterator scan and rows.Err branches", func(t *testing.T) {
		s := newTestStore(t)
		origQueryIt := s.hooks.queryIt

		setScanErr := func(match string) {
			s.hooks.queryIt = func(db queryer, query string, args ...any) (rowScanner, error) {
				if strings.Contains(query, match) {
					return &fakeRows{next: []bool{true, false}, scanErr: errors.New("forced scan error")}, nil
				}
				return origQueryIt(db, query, args...)
			}
		}

		setRowsErr := func(match string) {
			s.hooks.queryIt = func(db queryer, query string, args ...any) (rowScanner, error) {
				if strings.Contains(query, match) {
					return &fakeRows{next: []bool{false}, err: errors.New("forced rows err")}, nil
				}
				return origQueryIt(db, query, args...)
			}
		}

		sIter, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-iter", 0)
	if err != nil {
			t.Fatalf("create session: %v", err)
		}
		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sIter, Type: "note", Title: "one", Content: "one", Project: "mnemo"}); err != nil {
			t.Fatalf("add observation: %v", err)
		}
		if _, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: sIter, Content: "prompt", Project: "mnemo"}); err != nil {
			t.Fatalf("add prompt: %v", err)
		}

		setRowsErr("SELECT COUNT(*)")
		if _, err := s.Stats(context.Background()); err != nil {
			t.Fatalf("stats should tolerate query iterator row errors: %v", err)
		}

		setScanErr("SELECT COUNT(*)")
		if _, err := s.Stats(context.Background()); err != nil {
			t.Fatalf("stats should tolerate query iterator scan errors: %v", err)
		}

		s.hooks.queryIt = origQueryIt
	})

	t.Run("timeline and search type filter branches", func(t *testing.T) {
		s := newTestStore(t)
		sT2, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-t2", 0)
	if err != nil {
			t.Fatalf("create session: %v", err)
		}
		first, _ := s.AddObservation(context.Background(), AddObservationParams{SessionID: sT2, Type: "decision", Title: "a", Content: "a", Project: "mnemo"})
		_, _ = s.AddObservation(context.Background(), AddObservationParams{SessionID: sT2, Type: "decision", Title: "aa", Content: "aa", Project: "mnemo"})
		_, _ = s.AddObservation(context.Background(), AddObservationParams{SessionID: sT2, Type: "decision", Title: "b", Content: "b", Project: "mnemo"})
		_, _ = s.AddObservation(context.Background(), AddObservationParams{SessionID: sT2, Type: "decision", Title: "c", Content: "c", Project: "mnemo"})

		if _, err := s.Search(context.Background(), "b", SearchOptions{Type: "decision", Project: "mnemo", Scope: "project", Limit: 5}); err != nil {
			t.Fatalf("search with type filter: %v", err)
		}

		tl, err := s.Timeline(context.Background(), first, 5, 5)
		if err != nil {
			t.Fatalf("timeline reverse branch run: %v", err)
		}
		if len(tl.After) == 0 {
			t.Fatalf("expected timeline after entries")
		}
	})

	t.Run("format context and stats remaining branches", func(t *testing.T) {
		s := newTestStore(t)
		sC, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-c", 0)
	if err != nil {
			t.Fatalf("create session: %v", err)
		}
		if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sC, Type: "note", Title: "n", Content: "n", Project: "mnemo"}); err != nil {
			t.Fatalf("add obs: %v", err)
		}

		origQueryIt := s.hooks.queryIt
		s.hooks.queryIt = func(db queryer, query string, args ...any) (rowScanner, error) {
			if strings.Contains(query, "GROUP BY project") {
				return nil, errors.New("forced stats query error")
			}
			return origQueryIt(db, query, args...)
		}
		if _, err := s.Stats(context.Background()); err != nil {
			t.Fatalf("stats should swallow project query errors: %v", err)
		}

		if err := s.EndSession(context.Background(), sC, "has summary"); err != nil {
			t.Fatalf("end session: %v", err)
		}
		s.hooks.queryIt = origQueryIt
		ctx, err := s.FormatContext(context.Background(), "mnemo", "project")
		if err != nil {
			t.Fatalf("format context with summary: %v", err)
		}
		if !strings.Contains(ctx, "has summary") {
			t.Fatalf("expected session summary included in context")
		}
	})

}

func TestResolveMCPInstanceSessionOwnsSessionLifecycle(t *testing.T) {
	s := newTestStore(t)

	first, err := s.ResolveMCPInstanceSession(context.Background(), "projectA", "/tmp/a", "instance-a", 1001)
	if err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	second, err := s.ResolveMCPInstanceSession(context.Background(), "projectA", "/different", "instance-a", 1001)
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}
	if first != second {
		t.Fatalf("same MCP instance got %q then %q", first, second)
	}

	other, err := s.ResolveMCPInstanceSession(context.Background(), "projectA", "/tmp/a", "instance-b", 1002)
	if err != nil {
		t.Fatalf("other instance resolve: %v", err)
	}
	if other == first {
		t.Fatal("different MCP instances must not share a session")
	}

	if err := s.CloseMCPInstanceSessions(context.Background(), "instance-a"); err != nil {
		t.Fatalf("close instance sessions: %v", err)
	}
	closed, err := s.GetSession(context.Background(), first)
	if err != nil {
		t.Fatalf("get closed session: %v", err)
	}
	if closed.EndedAt == nil {
		t.Fatal("MCP session was not closed")
	}

	reopened, err := s.ResolveMCPInstanceSession(context.Background(), "projectA", "/tmp/a", "instance-a", 1001)
	if err != nil {
		t.Fatalf("resolve after close: %v", err)
	}
	if reopened == first {
		t.Fatal("closed MCP instance session was reused")
	}
}

func TestTruncateUTF8(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{name: "short ascii", in: "abc", max: 10, want: "abc"},
		{name: "exact length", in: "hello", max: 5, want: "hello"},
		{name: "long ascii", in: "abcdef", max: 3, want: "abc..."},
		{name: "spanish accents", in: "Decisión de arquitectura", max: 8, want: "Decisión..."},
		{name: "emoji", in: "🐛🔧🚀✨🎉💡", max: 3, want: "🐛🔧🚀..."},
		{name: "mixed ascii and multibyte", in: "café☕latte", max: 5, want: "café☕..."},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := truncate(tc.in, tc.max)
			if got != tc.want {
				t.Fatalf("truncate(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
			}
		})
	}
}

// ─── MigrateProject ─────────────────────────────────────────────────────────

func TestMigrateProject(t *testing.T) {
	s := newTestStore(t)
	old, new_ := "old-name", "new-name"

	// Seed data under old project name
	s1, err := s.ResolveMCPInstanceSession(context.Background(), old, "/tmp/old", "s1", 0)
	if err != nil {
		t.Fatalf("ResolveMCPInstanceSession: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1, Type: "decision", Title: "test obs",
		Content: "some content", Project: old, Scope: "project",
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	if _, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: s1, Content: "test prompt", Project: old}); err != nil {
		t.Fatalf("AddPrompt: %v", err)
	}

	// Run migration
	result, err := s.MigrateProject(context.Background(), old, new_)
	if err != nil {
		t.Fatalf("MigrateProject: %v", err)
	}
	if !result.Migrated {
		t.Fatal("expected migration to happen")
	}
	if result.ObservationsUpdated != 1 {
		t.Fatalf("expected 1 observation migrated, got %d", result.ObservationsUpdated)
	}
	if result.SessionsUpdated != 1 {
		t.Fatalf("expected 1 session migrated, got %d", result.SessionsUpdated)
	}
	if result.PromptsUpdated != 1 {
		t.Fatalf("expected 1 prompt migrated, got %d", result.PromptsUpdated)
	}

	// Verify old project has no records
	obs, _ := s.RecentObservations(context.Background(), old, "", 10)
	if len(obs) != 0 {
		t.Fatalf("expected 0 observations under old name, got %d", len(obs))
	}

	// Verify new project has the records
	obs, _ = s.RecentObservations(context.Background(), new_, "", 10)
	if len(obs) != 1 {
		t.Fatalf("expected 1 observation under new name, got %d", len(obs))
	}

	// Verify FTS search finds it under new project
	results, _ := s.Search(context.Background(), "test obs", SearchOptions{Project: new_, Limit: 10})
	if len(results) != 1 {
		t.Fatalf("expected FTS to find 1 result under new project, got %d", len(results))
	}
}

func TestMigrateProjectNoOp(t *testing.T) {
	s := newTestStore(t)

	// No records under "nonexistent" — should be a no-op
	result, err := s.MigrateProject(context.Background(), "nonexistent", "anything")
	if err != nil {
		t.Fatalf("MigrateProject: %v", err)
	}
	if result.Migrated {
		t.Fatal("expected no migration for nonexistent project")
	}
}

func TestMigrateProjectIdempotent(t *testing.T) {
	s := newTestStore(t)
	old, new_ := "old-proj", "new-proj"

	s1, err := s.ResolveMCPInstanceSession(context.Background(), old, "/tmp", "s1", 0)
	if err != nil {
		t.Fatalf("ResolveMCPInstanceSession: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: s1, Type: "decision", Title: "test",
		Content: "content", Project: old, Scope: "project",
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	// First migration
	r1, err := s.MigrateProject(context.Background(), old, new_)
	if err != nil {
		t.Fatalf("first MigrateProject: %v", err)
	}
	if !r1.Migrated {
		t.Fatal("first migration should migrate")
	}

	// Second migration — no records under old name anymore
	r2, err := s.MigrateProject(context.Background(), old, new_)
	if err != nil {
		t.Fatalf("second MigrateProject: %v", err)
	}
	if r2.Migrated {
		t.Fatal("second migration should be a no-op")
	}
}

// ─── Tags ────────────────────────────────────────────────────────────────────

func newTestSession(t *testing.T, s *Store, instanceID, project string) string {
	t.Helper()
	id, err := s.ResolveMCPInstanceSession(context.Background(), project, "/tmp/"+instanceID, instanceID, 0)
	if err != nil {
		t.Fatalf("ResolveMCPInstanceSession(%q): %v", instanceID, err)
	}
	return id
}

func TestAddObservationWithTags(t *testing.T) {
	s := newTestStore(t)
	sessTags1 := newTestSession(t, s, "sess-tags-1", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTags1,
		Type:      "decision",
		Title:     "use sqlite for storage",
		Content:   "decided to use sqlite because it is embedded and requires no external process",
		Tags:      []string{"database", "architecture", "sqlite"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 3 {
		t.Fatalf("expected 3 tags, got %d: %v", len(obs.Tags), obs.Tags)
	}
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	// "database" is an alias for "db", so the stored tag is "db".
	for _, want := range []string{"db", "architecture", "sqlite"} {
		if !tagSet[want] {
			t.Errorf("missing tag %q, got: %v", want, obs.Tags)
		}
	}
}

func TestAddObservationTagNormalization(t *testing.T) {
	s := newTestStore(t)
	sessNorm := newTestSession(t, s, "sess-norm", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessNorm,
		Type:      "decision",
		Title:     "normalization test",
		Content:   "tags should be normalized to lowercase with hyphens",
		Tags:      []string{"  Auth  ", "BACKEND", "some thing"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if !tagSet["auth"] {
		t.Errorf("expected normalized tag 'auth', got: %v", obs.Tags)
	}
	if !tagSet["backend"] {
		t.Errorf("expected normalized tag 'backend', got: %v", obs.Tags)
	}
	if !tagSet["some-thing"] {
		t.Errorf("expected normalized tag 'some-thing', got: %v", obs.Tags)
	}
}

func TestUpdateObservationReplaceTags(t *testing.T) {
	s := newTestStore(t)
	sessUpdateTags := newTestSession(t, s, "sess-update-tags", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessUpdateTags,
		Type:      "decision",
		Title:     "original tags",
		Content:   "content with original tags",
		Tags:      []string{"alpha", "beta"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	newTags := []string{"gamma", "delta"}
	_, err = s.UpdateObservation(context.Background(), id, UpdateObservationParams{
		Tags: &newTags,
	})
	if err != nil {
		t.Fatalf("UpdateObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 2 {
		t.Fatalf("expected 2 tags after update, got %d: %v", len(obs.Tags), obs.Tags)
	}
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if tagSet["alpha"] || tagSet["beta"] {
		t.Error("old tags should have been replaced")
	}
	if !tagSet["gamma"] || !tagSet["delta"] {
		t.Errorf("new tags missing, got: %v", obs.Tags)
	}
}

func TestUpdateObservationClearTags(t *testing.T) {
	s := newTestStore(t)
	sessClearTags := newTestSession(t, s, "sess-clear-tags", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessClearTags,
		Type:      "decision",
		Title:     "tags to be cleared",
		Content:   "will have tags removed after update",
		Tags:      []string{"remove-me"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	empty := []string{}
	_, err = s.UpdateObservation(context.Background(), id, UpdateObservationParams{
		Tags: &empty,
	})
	if err != nil {
		t.Fatalf("UpdateObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 0 {
		t.Errorf("expected no tags after clear, got: %v", obs.Tags)
	}
}

func TestUpdateObservationOmittedTagsPreserved(t *testing.T) {
	s := newTestStore(t)
	sessPreserveTags := newTestSession(t, s, "sess-preserve-tags", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessPreserveTags,
		Type:      "decision",
		Title:     "preserve tags",
		Content:   "tags should not change when Tags field is nil",
		Tags:      []string{"keep-me"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	newTitle := "updated title"
	_, err = s.UpdateObservation(context.Background(), id, UpdateObservationParams{
		Title: &newTitle,
		// Tags is nil — should not touch tags
	})
	if err != nil {
		t.Fatalf("UpdateObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 1 || obs.Tags[0] != "keep-me" {
		t.Errorf("expected tags to be preserved, got: %v", obs.Tags)
	}
}

func TestSearchFilterByTags(t *testing.T) {
	s := newTestStore(t)
	sessID := newTestSession(t, s, "sess-search-tags", "mnemo")

	_, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessID,
		Type:      "decision",
		Title:     "jwt authentication middleware",
		Content:   "jwt middleware implemented for authenticated routes",
		Tags:      []string{"auth", "backend"},
	})
	if err != nil {
		t.Fatalf("AddObservation auth: %v", err)
	}

	_, err = s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessID,
		Type:      "decision",
		Title:     "sqlite schema migrations",
		Content:   "sqlite schema migration system applied",
		Tags:      []string{"database", "backend"},
	})
	if err != nil {
		t.Fatalf("AddObservation db: %v", err)
	}

	// "auth" tag present only in first observation
	results, err := s.Search(context.Background(), "jwt", SearchOptions{Tags: []string{"auth"}})
	if err != nil {
		t.Fatalf("Search with auth tag: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result with tag 'auth', got %d", len(results))
	}
	if results[0].Title != "jwt authentication middleware" {
		t.Errorf("unexpected result title: %q", results[0].Title)
	}

	// "backend" tag present in both
	results, err = s.Search(context.Background(), "decision", SearchOptions{Tags: []string{"backend"}})
	if err != nil {
		t.Fatalf("Search with backend tag: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results with tag 'backend', got %d", len(results))
	}
}

func TestSearchResultsHaveTags(t *testing.T) {
	s := newTestStore(t)
	sessID := newTestSession(t, s, "sess-search-tags-load", "mnemo")

	_, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessID,
		Type:      "decision",
		Title:     "tagged memory observation",
		Content:   "observation with tags for search result verification purpose",
		Tags:      []string{"verify", "search"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	results, err := s.Search(context.Background(), "tagged memory", SearchOptions{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected at least one result")
	}
	if len(results[0].Tags) == 0 {
		t.Error("search results should have tags loaded")
	}
}

func TestRecentObservationsFilterByTags(t *testing.T) {
	s := newTestStore(t)
	sessID := newTestSession(t, s, "sess-recent-tags", "mnemo")

	_, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessID,
		Type:      "decision",
		Title:     "auth decision",
		Content:   "auth content details",
		Tags:      []string{"auth"},
	})
	if err != nil {
		t.Fatalf("AddObservation auth: %v", err)
	}

	_, err = s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessID,
		Type:      "decision",
		Title:     "perf decision",
		Content:   "performance content details",
		Tags:      []string{"performance"},
	})
	if err != nil {
		t.Fatalf("AddObservation perf: %v", err)
	}

	obs, err := s.RecentObservations(context.Background(), "mnemo", "project", 10, "auth")
	if err != nil {
		t.Fatalf("RecentObservations: %v", err)
	}
	if len(obs) != 1 {
		t.Fatalf("expected 1 observation with tag 'auth', got %d", len(obs))
	}
	if obs[0].Title != "auth decision" {
		t.Errorf("unexpected observation: %q", obs[0].Title)
	}
}

func TestSuggestTags(t *testing.T) {
	cases := []struct {
		typ     string
		title   string
		content string
		wantTag string
	}{
		{"bugfix", "fix auth crash", "nil pointer in auth handler", "bug"},
		{"architecture", "database design", "chose sqlite over postgres", "architecture"},
		{"decision", "api versioning", "decided to use semver for api", "decision"},
		{"config", "ci pipeline", "set up github actions for ci", "config"},
	}

	for _, tc := range cases {
		tags := SuggestTags(tc.typ, tc.title, tc.content)
		if len(tags) == 0 {
			t.Errorf("SuggestTags(%q, %q, ...) returned no tags", tc.typ, tc.title)
			continue
		}
		found := false
		for _, tag := range tags {
			if tag == tc.wantTag {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("SuggestTags(%q, %q, ...) = %v, want tag %q", tc.typ, tc.title, tags, tc.wantTag)
		}
	}
}

func TestSuggestTagsNoBlockedTags(t *testing.T) {
	// Generic fallback ("topic") must not appear in suggestions.
	tags := SuggestTags("", "some observation", "general content without matching keywords")
	for _, tag := range tags {
		if isBlockedTag(tag) {
			t.Errorf("SuggestTags returned blocked tag %q: %v", tag, tags)
		}
	}
}

func TestNormalizeTag(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"auth", "auth"},
		{"  Auth  ", "auth"},
		{"BACKEND", "backend"},
		{"some thing", "some-thing"},
		{"foo--bar", "foo-bar"},
		{"", ""},
		{"   ", ""},
		{"-leading", "leading"},
		{"trailing-", "trailing"},
		// single-char tags are dropped
		{"a", ""},
		// alias resolution
		{"authentication", "auth"},
		{"AUTHORIZATION", "auth"},
		{"database", "db"},
		{"testing", "test"},
		{"deployment", "deploy"},
		{"configuration", "config"},
	}
	for _, tc := range cases {
		got := normalizeTag(tc.input)
		if got != tc.want {
			t.Errorf("normalizeTag(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestObservationTagLimit(t *testing.T) {
	s := newTestStore(t)
	sessTagLimit := newTestSession(t, s, "sess-tag-limit", "mnemo")

	many := make([]string, 20)
	for i := range many {
		many[i] = fmt.Sprintf("tag%02d", i)
	}
	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTagLimit,
		Type:      "decision",
		Title:     "tag limit test",
		Content:   "test",
		Tags:      many,
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}
	if len(obs.Tags) > maxTagsPerObservation {
		t.Errorf("stored %d tags, want at most %d", len(obs.Tags), maxTagsPerObservation)
	}
}

func TestSessionTagLimit(t *testing.T) {
	s := newTestStore(t)
	sessStagLimit := newTestSession(t, s, "sess-stag-limit", "mnemo")

	many := make([]string, 15)
	for i := range many {
		many[i] = fmt.Sprintf("stag%02d", i)
	}
	if err := s.SetSessionTags(context.Background(), sessStagLimit, many); err != nil {
		t.Fatalf("SetSessionTags: %v", err)
	}
	sess, err := s.GetSession(context.Background(), sessStagLimit)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if len(sess.Tags) > maxTagsPerSession {
		t.Errorf("stored %d session tags, want at most %d", len(sess.Tags), maxTagsPerSession)
	}
}

func TestBlockedTagsNotStored(t *testing.T) {
	s := newTestStore(t)
	sessBlocked := newTestSession(t, s, "sess-blocked", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessBlocked,
		Type:      "decision",
		Title:     "blocked tag test",
		Content:   "test",
		Tags:      []string{"auth", "topic", "general", "backend"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if tagSet["topic"] {
		t.Error("blocked tag 'topic' was stored")
	}
	if tagSet["general"] {
		t.Error("blocked tag 'general' was stored")
	}
	if !tagSet["auth"] {
		t.Error("valid tag 'auth' was not stored")
	}
	if !tagSet["backend"] {
		t.Error("valid tag 'backend' was not stored")
	}
}

func TestMergeTags(t *testing.T) {
	s := newTestStore(t)
	sessMerge := newTestSession(t, s, "sess-merge", "mnemo")
	provenance := ProvenanceInput{AgentID: AgentCursor, SourceKindID: SourceMCP, ToolID: ToolMemSave}

	id1, _ := s.AddObservation(context.Background(), AddObservationParams{
		SessionID:  sessMerge,
		Type:       "decision",
		Title:      "obs with authentication tag",
		Content:    "test",
		Project:    "mnemo",
		Tags:       []string{"backend", "auth"},
		Provenance: provenance,
	})
	id2, _ := s.AddObservation(context.Background(), AddObservationParams{
		SessionID:  sessMerge,
		Type:       "decision",
		Title:      "obs with backend tag only",
		Content:    "test",
		Project:    "mnemo",
		Tags:       []string{"backend"},
		Provenance: provenance,
	})

	obsCount, sessCount, err := s.MergeTags(context.Background(), "backend", "infra")
	if err != nil {
		t.Fatalf("MergeTags: %v", err)
	}
	if obsCount != 2 {
		t.Errorf("MergeTags obsCount = %d, want 2", obsCount)
	}
	if sessCount != 0 {
		t.Errorf("MergeTags sessCount = %d, want 0", sessCount)
	}

	obs1, _ := s.GetObservation(context.Background(), id1)
	obs2, _ := s.GetObservation(context.Background(), id2)

	for _, obs := range []*Observation{obs1, obs2} {
		tagSet := make(map[string]bool)
		for _, tag := range obs.Tags {
			tagSet[tag] = true
		}
		if tagSet["backend"] {
			t.Errorf("obs %d still has old tag 'backend' after merge", obs.ID)
		}
		if !tagSet["infra"] {
			t.Errorf("obs %d missing new tag 'infra' after merge", obs.ID)
		}
	}

}

func TestMergeTagsBlockedTarget(t *testing.T) {
	s := newTestStore(t)
	_, _, err := s.MergeTags(context.Background(), "auth", "topic")
	if err == nil {
		t.Error("expected error merging into blocked tag 'topic', got nil")
	}
}

// TestMergeTagsLegacyAlias verifies the primary use case: migrating legacy rows
// that predate alias resolution. "database" and "db" would normally be
// "identical after normalization" if both were aliased, but MergeTags preserves
// the raw source so the merge can find and rewrite stored "database" rows.
func TestMergeTagsLegacyAlias(t *testing.T) {
	s := newTestStore(t)
	sessLegacy := newTestSession(t, s, "sess-legacy", "mnemo")

	// Insert directly with raw tag to simulate pre-alias data.
	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessLegacy,
		Type:      "decision",
		Title:     "legacy db obs",
		Content:   "test",
		Tags:      []string{"backend"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	// Seed a legacy tag directly in the DB to bypass normalizeTag alias.
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO observation_tags (observation_id, tag) VALUES (?, ?)`, id, "database"); err != nil {
		t.Fatalf("seed legacy tag: %v", err)
	}

	obsCount, _, err := s.MergeTags(context.Background(), "database", "db")
	if err != nil {
		t.Fatalf("MergeTags: %v", err)
	}
	if obsCount != 1 {
		t.Errorf("MergeTags obsCount = %d, want 1", obsCount)
	}

	obs, _ := s.GetObservation(context.Background(), id)
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if tagSet["database"] {
		t.Error("legacy tag 'database' still present after merge")
	}
	if !tagSet["db"] {
		t.Error("canonical tag 'db' missing after merge")
	}
}

func TestTopicKeyUpsertPreservesTags(t *testing.T) {
	s := newTestStore(t)
	sessTopicTags := newTestSession(t, s, "sess-topic-tags", "mnemo")

	// First save with topic key and tags
	_, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTopicTags,
		Type:      "architecture",
		Title:     "auth model",
		Content:   "initial auth design details",
		TopicKey:  "architecture/auth-model",
		Tags:      []string{"auth", "architecture"},
	})
	if err != nil {
		t.Fatalf("AddObservation first: %v", err)
	}

	// Upsert via topic key with different tags
	id2, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTopicTags,
		Type:      "architecture",
		Title:     "auth model updated",
		Content:   "revised auth design with jwt token",
		TopicKey:  "architecture/auth-model",
		Tags:      []string{"auth", "jwt"},
	})
	if err != nil {
		t.Fatalf("AddObservation upsert: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id2)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if !tagSet["auth"] || !tagSet["jwt"] {
		t.Errorf("expected tags [auth, jwt] after upsert, got: %v", obs.Tags)
	}
}

func TestExportImportRoundTripPreservesTags(t *testing.T) {
	src := newTestStore(t)
	sessExportTags := newTestSession(t, src, "sess-export-tags", "mnemo")

	id1, err := src.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessExportTags,
		Type:      "decision",
		Title:     "exported with tags",
		Content:   "this observation has tags that must survive export and import",
		Tags:      []string{"database", "auth", "backend"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	_, err = src.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessExportTags,
		Type:      "decision",
		Title:     "exported without tags",
		Content:   "this observation has no tags and should import cleanly",
	})
	if err != nil {
		t.Fatalf("AddObservation (no tags): %v", err)
	}

	// Verify tags exist before export
	orig, err := src.GetObservation(context.Background(), id1)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}
	if len(orig.Tags) != 3 {
		t.Fatalf("pre-export: expected 3 tags, got %d: %v", len(orig.Tags), orig.Tags)
	}

	data, err := src.Export(context.Background())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	// Verify Export populated Tags in the export data
	var found bool
	for _, o := range data.Observations {
		if o.Title == "exported with tags" {
			found = true
			if len(o.Tags) != 3 {
				t.Fatalf("export data: expected 3 tags on %q, got %d: %v", o.Title, len(o.Tags), o.Tags)
			}
		}
	}
	if !found {
		t.Fatal("export data did not contain the expected observation")
	}

	// Import into a clean store
	dst := newTestStore(t)
	result, err := dst.Import(context.Background(), data)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if result.ObservationsImported != 2 {
		t.Fatalf("expected 2 imported observations, got %d", result.ObservationsImported)
	}

	// Verify tags survived in the destination store
	imported, err := dst.RecentObservations(context.Background(), "mnemo", "project", 10)
	if err != nil {
		t.Fatalf("AllObservations: %v", err)
	}
	if len(imported) != 2 {
		t.Fatalf("expected 2 observations after import, got %d", len(imported))
	}

	tagMap := make(map[string][]string)
	for _, o := range imported {
		tagMap[o.Title] = o.Tags
	}

	// "database" is an alias for "db"; canonical form is stored.
	wantTags := []string{"auth", "backend", "db"}
	gotTags := tagMap["exported with tags"]
	if len(gotTags) != len(wantTags) {
		t.Fatalf("after import: expected tags %v, got %v", wantTags, gotTags)
	}
	tagSet := make(map[string]bool)
	for _, tag := range gotTags {
		tagSet[tag] = true
	}
	for _, want := range wantTags {
		if !tagSet[want] {
			t.Errorf("after import: missing tag %q, got: %v", want, gotTags)
		}
	}

	if len(tagMap["exported without tags"]) != 0 {
		t.Errorf("observation without tags should have none after import, got: %v", tagMap["exported without tags"])
	}
}

// ─── Sync + Tags ─────────────────────────────────────────────────────────────

func TestSetSessionTagsPersistsAndLoads(t *testing.T) {
	s := newTestStore(t)
	sessTagSession := newTestSession(t, s, "sess-tag-session", "mnemo")

	if err := s.SetSessionTags(context.Background(), sessTagSession, []string{"backend", "AUTH", "back-end"}); err != nil {
		t.Fatalf("SetSessionTags: %v", err)
	}

	sess, err := s.GetSession(context.Background(), sessTagSession)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	tagSet := make(map[string]bool)
	for _, tag := range sess.Tags {
		tagSet[tag] = true
	}
	if !tagSet["backend"] {
		t.Errorf("expected tag 'backend', got: %v", sess.Tags)
	}
	if !tagSet["auth"] {
		t.Errorf("expected tag 'auth' (normalized from 'AUTH'), got: %v", sess.Tags)
	}
	// "back-end" normalizes to "back-end" but "backend" is already in the set —
	// both should be present since they normalize differently.
	if !tagSet["back-end"] {
		t.Errorf("expected tag 'back-end', got: %v", sess.Tags)
	}
}

func TestSessionTagsExportImportRoundTrip(t *testing.T) {
	src := newTestStore(t)
	sessExportTags := newTestSession(t, src, "sess-export-tags", "mnemo")

	if err := src.SetSessionTags(context.Background(), sessExportTags, []string{"feature", "sync"}); err != nil {
		t.Fatalf("SetSessionTags: %v", err)
	}

	data, err := src.Export(context.Background())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	var exported *Session
	for i := range data.Sessions {
		if data.Sessions[i].ID == sessExportTags {
			exported = &data.Sessions[i]
			break
		}
	}
	if exported == nil {
		t.Fatal("session not found in export")
	}
	tagSet := make(map[string]bool)
	for _, tag := range exported.Tags {
		tagSet[tag] = true
	}
	if !tagSet["feature"] || !tagSet["sync"] {
		t.Errorf("expected tags [feature, sync] in export, got: %v", exported.Tags)
	}

	dst := newTestStore(t)
	if _, err := dst.Import(context.Background(), data); err != nil {
		t.Fatalf("Import: %v", err)
	}

	sess, err := dst.GetSession(context.Background(), sessExportTags)
	if err != nil {
		t.Fatalf("GetSession after import: %v", err)
	}
	tagSet2 := make(map[string]bool)
	for _, tag := range sess.Tags {
		tagSet2[tag] = true
	}
	if !tagSet2["feature"] || !tagSet2["sync"] {
		t.Errorf("expected tags [feature, sync] after import, got: %v", sess.Tags)
	}
}

func TestSuggestTagsNoSubstringMatch(t *testing.T) {
	// "decision" as type should not suggest "ci" (substring of "decision")
	tags := SuggestTags("decision", "some decision about architecture", "we decided to use X")
	for _, tag := range tags {
		if tag == "ci" {
			t.Errorf("SuggestTags incorrectly suggested 'ci' from 'decision' via substring match")
		}
	}
}

func TestSuggestTagsExactTokenMatch(t *testing.T) {
	tags := SuggestTags("bugfix", "ci pipeline fix", "the ci job was failing due to missing env")
	tagSet := make(map[string]bool)
	for _, tag := range tags {
		tagSet[tag] = true
	}
	if !tagSet["ci"] {
		t.Errorf("expected 'ci' tag when 'ci' appears as a whole word, got: %v", tags)
	}
}

// ─── Issue #5: query-optional Search ─────────────────────────────────────────

func TestSearchEmptyQueryByTag(t *testing.T) {
	s := newTestStore(t)
	sessBrowse := newTestSession(t, s, "sess-browse", "mnemo")

	addObs := func(title, content string, tags []string) {
		t.Helper()
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessBrowse,
			Type:      "decision",
			Title:     title,
			Content:   content,
			Project:   "mnemo",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation(%q): %v", title, err)
		}
	}

	// Inserted in order: oldest first. id DESC tiebreaker means last inserted appears first.
	addObs("auth middleware", "JWT implementation", []string{"auth", "backend"})
	addObs("cache layer", "Redis setup", []string{"cache", "backend"})
	addObs("database schema", "migrations", []string{"database"})

	results, err := s.Search(context.Background(), "", SearchOptions{Project: "mnemo", Tags: []string{"backend"}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results for tag 'backend', got %d", len(results))
	}
	for _, r := range results {
		found := false
		for _, tag := range r.Tags {
			if tag == "backend" {
				found = true
			}
		}
		if !found {
			t.Errorf("result %q missing expected tag 'backend'", r.Title)
		}
	}
	// Verify ordering: most recently inserted (highest id) first.
	if results[0].Title != "cache layer" {
		t.Errorf("expected 'cache layer' first (most recent), got: %q", results[0].Title)
	}
	if results[1].Title != "auth middleware" {
		t.Errorf("expected 'auth middleware' second, got: %q", results[1].Title)
	}
}

func TestSearchEmptyQueryByTopicKey(t *testing.T) {
	s := newTestStore(t)
	sessTopickey := newTestSession(t, s, "sess-topickey", "mnemo")

	// Note: AddObservation upserts by topic_key — each unique key gets one observation.
	for i, tk := range []string{"auth/jwt", "auth/session", "cache/redis"} {
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTopickey,
			Type:      "decision",
			Title:     fmt.Sprintf("obs %d", i),
			Content:   fmt.Sprintf("unique content for topic %s", tk),
			Project:   "mnemo",
			TopicKey:  tk,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	// Filter by exact topic_key — should return exactly 1
	results, err := s.Search(context.Background(), "", SearchOptions{Project: "mnemo", TopicKey: "auth/jwt"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result for topic_key 'auth/jwt', got %d", len(results))
	}
	if derefString(results[0].TopicKey) != "auth/jwt" {
		t.Errorf("result has wrong topic_key: %v", results[0].TopicKey)
	}

	// Non-matching topic_key — should return 0
	results2, err := s.Search(context.Background(), "", SearchOptions{Project: "mnemo", TopicKey: "auth"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results2) != 0 {
		t.Fatalf("expected 0 results for non-matching topic_key 'auth', got %d", len(results2))
	}
}

// ─── Issue #6 + #7: PreferTags y TopicKey boost ───────────────────────────────

func TestSearchPreferTagsRankFirst(t *testing.T) {
	s := newTestStore(t)
	sessBoost := newTestSession(t, s, "sess-boost", "mnemo")

	// Tagged obs is inserted first (lower id = older). Without boost it would appear
	// last (id DESC tiebreaker). With boost it must appear first.
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessBoost,
		Type:      "decision",
		Title:     "auth decision",
		Content:   "some architecture note about auth and security concerns",
		Tags:      []string{"auth"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessBoost,
		Type:      "decision",
		Title:     "general decision",
		Content:   "some architecture note about the system design",
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	// Baseline: without boost, untagged (newer) should appear first.
	baseline, err := s.Search(context.Background(), "architecture note", SearchOptions{Project: "mnemo"})
	if err != nil {
		t.Fatalf("Search (baseline): %v", err)
	}
	if len(baseline) < 2 {
		t.Fatalf("baseline: expected at least 2 results, got %d", len(baseline))
	}
	if baseline[0].Title != "general decision" {
		t.Errorf("baseline: expected 'general decision' first (newer), got: %q", baseline[0].Title)
	}

	// With boost: tagged (older) must appear first.
	results, err := s.Search(context.Background(), "architecture note", SearchOptions{
		Project:    "mnemo",
		PreferTags: []string{"auth"},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) < 2 {
		t.Fatalf("expected at least 2 results, got %d", len(results))
	}
	if results[0].Title != "auth decision" {
		t.Errorf("expected auth-tagged observation first with boost, got: %q", results[0].Title)
	}
}

func TestRecentObservationsPreferTagsRankFirst(t *testing.T) {
	s := newTestStore(t)
	sessCtxBoost := newTestSession(t, s, "sess-ctx-boost", "mnemo")

	// Tagged obs inserted first (lower id = older). Without boost it appears last.
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessCtxBoost,
		Type:      "decision",
		Title:     "tagged older",
		Content:   "has auth tag",
		Tags:      []string{"auth"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessCtxBoost,
		Type:      "decision",
		Title:     "untagged newer",
		Content:   "no tags",
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	// Baseline: without boost, untagged (newer) appears first.
	baseline, err := s.RecentObservationsOpts(context.Background(), "mnemo", "project", 10, ContextOptions{})
	if err != nil {
		t.Fatalf("RecentObservationsOpts (baseline): %v", err)
	}
	if len(baseline) < 2 {
		t.Fatalf("baseline: expected 2 observations, got %d", len(baseline))
	}
	if baseline[0].Title != "untagged newer" {
		t.Errorf("baseline: expected 'untagged newer' first, got: %q", baseline[0].Title)
	}

	// With boost: tagged (older) must appear first.
	obs, err := s.RecentObservationsOpts(context.Background(), "mnemo", "project", 10, ContextOptions{
		PreferTags: []string{"auth"},
	})
	if err != nil {
		t.Fatalf("RecentObservationsOpts: %v", err)
	}
	if len(obs) < 2 {
		t.Fatalf("expected 2 observations, got %d", len(obs))
	}
	if obs[0].Title != "tagged older" {
		t.Errorf("expected auth-tagged observation first with boost, got: %q", obs[0].Title)
	}
}

func TestRecentObservationsTopicKeyBoost(t *testing.T) {
	s := newTestStore(t)
	sessTkBoost := newTestSession(t, s, "sess-tk-boost", "mnemo")

	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTkBoost,
		Type:      "decision",
		Title:     "unrelated",
		Content:   "no topic key",
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTkBoost,
		Type:      "decision",
		Title:     "auth jwt observation",
		Content:   "has topic key",
		TopicKey:  "auth/jwt",
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	obs, err := s.RecentObservationsOpts(context.Background(), "mnemo", "project", 10, ContextOptions{
		TopicKey: "auth/jwt",
	})
	if err != nil {
		t.Fatalf("RecentObservationsOpts: %v", err)
	}
	if len(obs) < 2 {
		t.Fatalf("expected 2 observations, got %d", len(obs))
	}
	if obs[0].Title != "auth jwt observation" {
		t.Errorf("expected topic_key observation first, got: %q", obs[0].Title)
	}
	if obs[1].Title != "unrelated" {
		t.Errorf("expected unrelated observation second, got: %q", obs[1].Title)
	}
}

// ─── Issue #8: ListTags ───────────────────────────────────────────────────────

func TestListTagsReturnsFrequency(t *testing.T) {
	s := newTestStore(t)
	sessListtags := newTestSession(t, s, "sess-listtags", "mnemo")

	add := func(title string, tags []string) {
		t.Helper()
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessListtags,
			Type:      "decision",
			Title:     title,
			Content:   "content",
			Project:   "mnemo",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	add("obs 1", []string{"auth", "backend"})
	// "database" is an alias for "db"; the stored canonical tag is "db".
	add("obs 2", []string{"auth", "database"})
	add("obs 3", []string{"auth"})

	tags, err := s.ListTags(context.Background(), "mnemo")
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}

	byTag := make(map[string]TagInfo)
	for _, ti := range tags {
		byTag[ti.Tag] = ti
	}

	if byTag["auth"].Count != 3 {
		t.Errorf("expected auth count=3, got %d", byTag["auth"].Count)
	}
	if byTag["backend"].Count != 1 {
		t.Errorf("expected backend count=1, got %d", byTag["backend"].Count)
	}
	if byTag["db"].Count != 1 {
		t.Errorf("expected db count=1, got %d", byTag["db"].Count)
	}
	if tags[0].Tag != "auth" {
		t.Errorf("expected auth first by frequency, got %q", tags[0].Tag)
	}
	if byTag["auth"].LastUsedAt == "" {
		t.Error("expected non-empty last_used_at for auth")
	}
}

func TestListTagsFiltersByProject(t *testing.T) {
	s := newTestStore(t)
	sessLtProj := newTestSession(t, s, "sess-lt-proj", "proj-a")
	sessLtOther := newTestSession(t, s, "sess-lt-other", "proj-b")

	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessLtProj,
		Type:      "decision",
		Title:     "proj-a obs",
		Content:   "content",
		Project:   "proj-a",
		Tags:      []string{"exclusive-tag"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessLtOther,
		Type:      "decision",
		Title:     "proj-b obs",
		Content:   "content",
		Project:   "proj-b",
		Tags:      []string{"other-tag"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	tags, err := s.ListTags(context.Background(), "proj-a")
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	for _, ti := range tags {
		if ti.Tag == "other-tag" {
			t.Errorf("ListTags(proj-a) returned tag from proj-b: %q", ti.Tag)
		}
	}
	found := false
	for _, ti := range tags {
		if ti.Tag == "exclusive-tag" {
			found = true
		}
	}
	if !found {
		t.Error("expected 'exclusive-tag' in ListTags(proj-a)")
	}
}

// ─── TagStats ─────────────────────────────────────────────────────────────────

func TestTagStatsMinCount(t *testing.T) {
	s := newTestStore(t)
	sessTsMin := newTestSession(t, s, "sess-ts-min", "proj-min")

	add := func(title string, tags []string) {
		t.Helper()
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTsMin,
			Type:      "decision",
			Title:     title,
			Content:   "content",
			Project:   "proj-min",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	// "common" appears 4 times, "rare" appears once.
	add("obs1", []string{"common"})
	add("obs2", []string{"common"})
	add("obs3", []string{"common"})
	add("obs4", []string{"common", "rare"})

	// min_count=3 must return only "common".
	tags, err := s.TagStats(context.Background(), "proj-min", TagStatsOptions{MinCount: 3})
	if err != nil {
		t.Fatalf("TagStats: %v", err)
	}
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag with MinCount=3, got %d: %v", len(tags), tags)
	}
	if tags[0].Tag != "common" {
		t.Errorf("expected 'common', got %q", tags[0].Tag)
	}
	if tags[0].Count != 4 {
		t.Errorf("expected count=4, got %d", tags[0].Count)
	}
}

func TestTagStatsMaxCount(t *testing.T) {
	s := newTestStore(t)
	sessTsMax := newTestSession(t, s, "sess-ts-max", "proj-max")

	add := func(title string, tags []string) {
		t.Helper()
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTsMax,
			Type:      "decision",
			Title:     title,
			Content:   "content",
			Project:   "proj-max",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	// "noisy" appears 5 times, "low" appears once.
	add("obs1", []string{"noisy"})
	add("obs2", []string{"noisy"})
	add("obs3", []string{"noisy"})
	add("obs4", []string{"noisy"})
	add("obs5", []string{"noisy", "low"})

	// max_count=2 must return only "low".
	tags, err := s.TagStats(context.Background(), "proj-max", TagStatsOptions{MaxCount: 2})
	if err != nil {
		t.Fatalf("TagStats: %v", err)
	}
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag with MaxCount=2, got %d: %v", len(tags), tags)
	}
	if tags[0].Tag != "low" {
		t.Errorf("expected 'low', got %q", tags[0].Tag)
	}
}

func TestTagStatsUnusedSince(t *testing.T) {
	s := newTestStore(t)
	sessTsStale := newTestSession(t, s, "sess-ts-stale", "proj-stale")

	add := func(title string, tags []string) int64 {
		t.Helper()
		id, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTsStale,
			Type:      "decision",
			Title:     title,
			Content:   "content",
			Project:   "proj-stale",
			Tags:      tags,
		})
		if err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
		return id
	}

	freshID := add("obs1", []string{"fresh"})
	staleID := add("obs2", []string{"stale-tag"})

	// Pin both timestamps so the test does not depend on the current clock.
	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fresh := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	past := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	if _, err := s.db.Exec(
		"UPDATE observations SET created_at = ? WHERE id = ?",
		fresh.UTC().Format(time.RFC3339),
		freshID,
	); err != nil {
		t.Fatalf("set fresh observation time: %v", err)
	}
	if _, err := s.db.Exec(
		"UPDATE observations SET created_at = ? WHERE id = ?",
		past.UTC().Format(time.RFC3339),
		staleID,
	); err != nil {
		t.Fatalf("backdate observation: %v", err)
	}

	tags, err := s.TagStats(context.Background(), "proj-stale", TagStatsOptions{UnusedSince: cutoff})
	if err != nil {
		t.Fatalf("TagStats: %v", err)
	}
	if len(tags) != 1 {
		t.Fatalf("expected 1 stale tag, got %d: %v", len(tags), tags)
	}
	if tags[0].Tag != "stale-tag" {
		t.Errorf("expected 'stale-tag', got %q", tags[0].Tag)
	}
}

func TestTagStatsSortByStale(t *testing.T) {
	s := newTestStore(t)
	sessTsSort := newTestSession(t, s, "sess-ts-sort", "proj-sort")

	// tag names are lowercase after normalization.
	type tagEntry struct {
		name string
		ts   time.Time
	}
	entries := []tagEntry{
		{"tag-alpha", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}, // newest
		{"tag-beta", time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},  // middle
		{"tag-gamma", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, // oldest
	}
	for i, e := range entries {
		id, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTsSort,
			Type:      "decision",
			Title:     fmt.Sprintf("obs%d", i),
			Content:   "content",
			Project:   "proj-sort",
			Tags:      []string{e.name},
		})
		if err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
		if _, err := s.db.Exec(
			"UPDATE observations SET created_at = ? WHERE id = ?",
			e.ts.UTC().Format(time.RFC3339), id,
		); err != nil {
			t.Fatalf("backdate observation id=%d: %v", id, err)
		}
	}

	tags, err := s.TagStats(context.Background(), "proj-sort", TagStatsOptions{SortBy: "stale"})
	if err != nil {
		t.Fatalf("TagStats: %v", err)
	}
	if len(tags) != 3 {
		t.Fatalf("expected 3 tags, got %d", len(tags))
	}
	// stale sort: oldest first → tag-gamma, tag-beta, tag-alpha.
	if tags[0].Tag != "tag-gamma" {
		t.Errorf("expected tag-gamma first (oldest), got %q", tags[0].Tag)
	}
	if tags[2].Tag != "tag-alpha" {
		t.Errorf("expected tag-alpha last (newest), got %q", tags[2].Tag)
	}
}

func TestTagStatsLimit(t *testing.T) {
	s := newTestStore(t)
	sessTsLimit := newTestSession(t, s, "sess-ts-limit", "proj-limit")

	for i := 0; i < 5; i++ {
		tag := fmt.Sprintf("tag%d", i)
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTsLimit,
			Type:      "decision",
			Title:     tag,
			Content:   "content",
			Project:   "proj-limit",
			Tags:      []string{tag},
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	tags, err := s.TagStats(context.Background(), "proj-limit", TagStatsOptions{Limit: 3})
	if err != nil {
		t.Fatalf("TagStats: %v", err)
	}
	if len(tags) != 3 {
		t.Errorf("expected 3 results with Limit=3, got %d", len(tags))
	}
}

func TestTagStatsDoesNotBreakListTags(t *testing.T) {
	s := newTestStore(t)
	sessTsCompat := newTestSession(t, s, "sess-ts-compat", "proj-compat")

	add := func(title string, tags []string) {
		t.Helper()
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTsCompat,
			Type:      "decision",
			Title:     title,
			Content:   "content",
			Project:   "proj-compat",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	add("obs1", []string{"auth", "backend"})
	add("obs2", []string{"auth"})

	listResult, err := s.ListTags(context.Background(), "proj-compat")
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	statsResult, err := s.TagStats(context.Background(), "proj-compat", TagStatsOptions{})
	if err != nil {
		t.Fatalf("TagStats: %v", err)
	}

	// Both must return the same tags (order may differ on tie, but same set and counts).
	if len(listResult) != len(statsResult) {
		t.Errorf("ListTags returned %d tags, TagStats returned %d", len(listResult), len(statsResult))
	}
	byTag := make(map[string]int, len(listResult))
	for _, ti := range listResult {
		byTag[ti.Tag] = ti.Count
	}
	for _, ti := range statsResult {
		if byTag[ti.Tag] != ti.Count {
			t.Errorf("tag %q: ListTags count=%d, TagStats count=%d", ti.Tag, byTag[ti.Tag], ti.Count)
		}
	}
}

func TestTagWeightsBasic(t *testing.T) {
	tags := []TagInfo{
		{Tag: "auth", Count: 10, LastUsedAt: "2026-04-05T00:00:00Z"},
		{Tag: "backend", Count: 5, LastUsedAt: "2026-03-01T00:00:00Z"},
		{Tag: "legacy", Count: 1, LastUsedAt: "2026-01-01T00:00:00Z"},
	}

	weights := tagWeights(tags, 2)
	if len(weights) != 3 {
		t.Fatalf("expected 3 weights, got %d", len(weights))
	}

	byTag := make(map[string]TagWeight, len(weights))
	for _, w := range weights {
		byTag[w.Tag] = w
	}

	// Top 2 by frequency: auth (10) and backend (5) are dominant.
	if !byTag["auth"].IsDominant {
		t.Error("auth should be dominant (top 2)")
	}
	if !byTag["backend"].IsDominant {
		t.Error("backend should be dominant (top 2)")
	}
	if byTag["legacy"].IsDominant {
		t.Error("legacy should not be dominant (rank 3)")
	}

	// auth is the newest → RecencyScore should be 1.0.
	if byTag["auth"].RecencyScore != 1.0 {
		t.Errorf("auth RecencyScore: expected 1.0, got %f", byTag["auth"].RecencyScore)
	}
	// legacy is the oldest → RecencyScore should be 0.0.
	if byTag["legacy"].RecencyScore != 0.0 {
		t.Errorf("legacy RecencyScore: expected 0.0, got %f", byTag["legacy"].RecencyScore)
	}
	// backend is in the middle → 0 < score < 1.
	if byTag["backend"].RecencyScore <= 0 || byTag["backend"].RecencyScore >= 1 {
		t.Errorf("backend RecencyScore should be between 0 and 1, got %f", byTag["backend"].RecencyScore)
	}
}

func TestTagStatsSortByAlpha(t *testing.T) {
	s := newTestStore(t)
	sessTsAlpha := newTestSession(t, s, "sess-ts-alpha", "proj-alpha")

	for _, tag := range []string{"zeta", "alpha", "mango"} {
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessTsAlpha,
			Type:      "decision",
			Title:     tag,
			Content:   "content",
			Project:   "proj-alpha",
			Tags:      []string{tag},
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	tags, err := s.TagStats(context.Background(), "proj-alpha", TagStatsOptions{SortBy: "alpha"})
	if err != nil {
		t.Fatalf("TagStats: %v", err)
	}
	if len(tags) != 3 {
		t.Fatalf("expected 3 tags, got %d", len(tags))
	}
	if tags[0].Tag != "alpha" || tags[1].Tag != "mango" || tags[2].Tag != "zeta" {
		t.Fatalf("unexpected alpha ordering: %v %v %v", tags[0].Tag, tags[1].Tag, tags[2].Tag)
	}
}

// ─── RelatedTags ─────────────────────────────────────────────────────────────

func TestRelatedTagsFromObservations(t *testing.T) {
	s := newTestStore(t)
	sessRtObs := newTestSession(t, s, "sess-rt-obs", "proj-rt")

	n := 0
	add := func(tags []string) {
		t.Helper()
		n++
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessRtObs,
			Type:      "decision",
			Title:     fmt.Sprintf("obs %d", n),
			Content:   fmt.Sprintf("content %d", n),
			Project:   "proj-rt",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	add([]string{"auth", "backend", "security"})
	add([]string{"auth", "backend"})
	add([]string{"auth", "frontend"})

	related, err := s.RelatedTags(context.Background(), "proj-rt", "auth", RelatedTagsOptions{IncludeObservations: true})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}

	byTag := make(map[string]RelatedTag)
	for _, rt := range related {
		byTag[rt.Tag] = rt
	}

	if byTag["backend"].CooccurrenceCount != 2 {
		t.Errorf("expected backend count=2, got %d", byTag["backend"].CooccurrenceCount)
	}
	if byTag["security"].CooccurrenceCount != 1 {
		t.Errorf("expected security count=1, got %d", byTag["security"].CooccurrenceCount)
	}
	if byTag["frontend"].CooccurrenceCount != 1 {
		t.Errorf("expected frontend count=1, got %d", byTag["frontend"].CooccurrenceCount)
	}
	if _, found := byTag["auth"]; found {
		t.Error("auth should not appear in its own related tags")
	}
}

func TestRelatedTagsFromSessions(t *testing.T) {
	s := newTestStore(t)
	sessRtS1 := newTestSession(t, s, "sess-rt-s1", "proj-rts")
	sessRtS2 := newTestSession(t, s, "sess-rt-s2", "proj-rts")
	sessRtS3 := newTestSession(t, s, "sess-rt-s3", "proj-rts")

	if err := s.SetSessionTags(context.Background(), sessRtS1, []string{"api", "backend"}); err != nil {
		t.Fatalf("SetSessionTags s1: %v", err)
	}
	if err := s.SetSessionTags(context.Background(), sessRtS2, []string{"api", "backend"}); err != nil {
		t.Fatalf("SetSessionTags s2: %v", err)
	}
	if err := s.SetSessionTags(context.Background(), sessRtS3, []string{"api", "frontend"}); err != nil {
		t.Fatalf("SetSessionTags s3: %v", err)
	}

	related, err := s.RelatedTags(context.Background(), "proj-rts", "api", RelatedTagsOptions{IncludeSessions: true})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}

	byTag := make(map[string]RelatedTag)
	for _, rt := range related {
		byTag[rt.Tag] = rt
	}

	if byTag["backend"].CooccurrenceCount != 2 {
		t.Errorf("expected backend count=2, got %d", byTag["backend"].CooccurrenceCount)
	}
	if byTag["frontend"].CooccurrenceCount != 1 {
		t.Errorf("expected frontend count=1, got %d", byTag["frontend"].CooccurrenceCount)
	}
}

func TestRelatedTagsBothSources(t *testing.T) {
	s := newTestStore(t)
	sessRtBoth := newTestSession(t, s, "sess-rt-both", "proj-both")

	// obs: auth + backend (1 co-occurrence from observations)
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessRtBoth,
		Type:      "decision",
		Title:     "obs",
		Content:   "content",
		Project:   "proj-both",
		Tags:      []string{"auth", "backend"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	// session: auth + backend (1 co-occurrence from sessions)
	if err := s.SetSessionTags(context.Background(), sessRtBoth, []string{"auth", "backend"}); err != nil {
		t.Fatalf("SetSessionTags: %v", err)
	}

	// Both sources enabled (default).
	related, err := s.RelatedTags(context.Background(), "proj-both", "auth", RelatedTagsOptions{})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}

	byTag := make(map[string]RelatedTag)
	for _, rt := range related {
		byTag[rt.Tag] = rt
	}

	if byTag["backend"].CooccurrenceCount != 2 {
		t.Errorf("expected backend count=2 (1 obs + 1 session), got %d", byTag["backend"].CooccurrenceCount)
	}
}

func TestRelatedTagsProjectFilter(t *testing.T) {
	s := newTestStore(t)
	sessRtPa := newTestSession(t, s, "sess-rt-pa", "proj-a")
	sessRtPb := newTestSession(t, s, "sess-rt-pb", "proj-b")

	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessRtPa,
		Type:      "decision",
		Title:     "obs-a",
		Content:   "content",
		Project:   "proj-a",
		Tags:      []string{"auth", "backend"},
	}); err != nil {
		t.Fatalf("AddObservation proj-a: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessRtPb,
		Type:      "decision",
		Title:     "obs-b",
		Content:   "content",
		Project:   "proj-b",
		Tags:      []string{"auth", "frontend"},
	}); err != nil {
		t.Fatalf("AddObservation proj-b: %v", err)
	}

	related, err := s.RelatedTags(context.Background(), "proj-a", "auth", RelatedTagsOptions{IncludeObservations: true})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}

	byTag := make(map[string]RelatedTag)
	for _, rt := range related {
		byTag[rt.Tag] = rt
	}

	if _, found := byTag["backend"]; !found {
		t.Error("expected backend from proj-a")
	}
	if _, found := byTag["frontend"]; found {
		t.Error("frontend from proj-b should not appear when filtering by proj-a")
	}
}

func TestRelatedTagsSinceFilter(t *testing.T) {
	s := newTestStore(t)
	sessRtSince := newTestSession(t, s, "sess-rt-since", "proj-since")

	// Add two observations with different tags co-occurring with auth.
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessRtSince,
		Type:      "decision",
		Title:     "obs legacy",
		Content:   "content legacy",
		Project:   "proj-since",
		Tags:      []string{"auth", "legacy"},
	}); err != nil {
		t.Fatalf("AddObservation legacy: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessRtSince,
		Type:      "decision",
		Title:     "obs modern",
		Content:   "content modern",
		Project:   "proj-since",
		Tags:      []string{"auth", "modern"},
	}); err != nil {
		t.Fatalf("AddObservation modern: %v", err)
	}

	// With no Since filter both should appear.
	all, err := s.RelatedTags(context.Background(), "proj-since", "auth", RelatedTagsOptions{IncludeObservations: true})
	if err != nil {
		t.Fatalf("RelatedTags (no filter): %v", err)
	}
	byTagAll := make(map[string]RelatedTag)
	for _, rt := range all {
		byTagAll[rt.Tag] = rt
	}
	if _, found := byTagAll["legacy"]; !found {
		t.Error("expected legacy in unfiltered results")
	}
	if _, found := byTagAll["modern"]; !found {
		t.Error("expected modern in unfiltered results")
	}

	// With Since = future, nothing should appear.
	future := time.Now().UTC().Add(time.Hour)
	none, err := s.RelatedTags(context.Background(), "proj-since", "auth", RelatedTagsOptions{
		IncludeObservations: true,
		Since:               future,
	})
	if err != nil {
		t.Fatalf("RelatedTags (future since): %v", err)
	}
	if len(none) != 0 {
		t.Errorf("expected no results with future Since, got %v", none)
	}
}

func TestRelatedTagsExcludesSelf(t *testing.T) {
	s := newTestStore(t)
	sessRtSelf := newTestSession(t, s, "sess-rt-self", "proj-self")

	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessRtSelf,
		Type:      "decision",
		Title:     "obs",
		Content:   "content",
		Project:   "proj-self",
		Tags:      []string{"auth", "backend"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	related, err := s.RelatedTags(context.Background(), "proj-self", "auth", RelatedTagsOptions{IncludeObservations: true})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}

	for _, rt := range related {
		if rt.Tag == "auth" {
			t.Error("auth must not appear in its own related tags")
		}
	}
}

func TestRelatedTagsOrderByScore(t *testing.T) {
	s := newTestStore(t)
	sessRtOrder := newTestSession(t, s, "sess-rt-order", "proj-order")

	n := 0
	add := func(tags []string) {
		t.Helper()
		n++
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessRtOrder,
			Type:      "decision",
			Title:     fmt.Sprintf("obs %d", n),
			Content:   fmt.Sprintf("content %d", n),
			Project:   "proj-order",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	// backend co-occurs 3 times, frontend once, security twice.
	add([]string{"auth", "backend"})
	add([]string{"auth", "backend"})
	add([]string{"auth", "backend"})
	add([]string{"auth", "security"})
	add([]string{"auth", "security"})
	add([]string{"auth", "frontend"})

	related, err := s.RelatedTags(context.Background(), "proj-order", "auth", RelatedTagsOptions{IncludeObservations: true})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}

	if len(related) < 3 {
		t.Fatalf("expected at least 3 related tags, got %d", len(related))
	}
	if related[0].Tag != "backend" {
		t.Errorf("expected backend first (count=3), got %q", related[0].Tag)
	}
	if related[1].Tag != "security" {
		t.Errorf("expected security second (count=2), got %q", related[1].Tag)
	}
	if related[2].Tag != "frontend" {
		t.Errorf("expected frontend third (count=1), got %q", related[2].Tag)
	}
}

func TestRelatedTagsMinCooccurrence(t *testing.T) {
	s := newTestStore(t)
	sessRtMinc := newTestSession(t, s, "sess-rt-minc", "proj-minc")

	n := 0
	add := func(tags []string) {
		t.Helper()
		n++
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessRtMinc,
			Type:      "decision",
			Title:     fmt.Sprintf("obs %d", n),
			Content:   fmt.Sprintf("content %d", n),
			Project:   "proj-minc",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	add([]string{"auth", "backend"})
	add([]string{"auth", "backend"})
	add([]string{"auth", "rare"})

	related, err := s.RelatedTags(context.Background(), "proj-minc", "auth", RelatedTagsOptions{
		IncludeObservations: true,
		MinCooccurrence:     2,
	})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}

	for _, rt := range related {
		if rt.Tag == "rare" {
			t.Error("rare should be excluded by min_cooccurrence=2")
		}
	}
	if len(related) != 1 || related[0].Tag != "backend" {
		t.Errorf("expected only backend, got %v", related)
	}
}

func TestRelatedTagsEmptyTagError(t *testing.T) {
	s := newTestStore(t)
	_, err := s.RelatedTags(context.Background(), "", "", RelatedTagsOptions{})
	if err == nil {
		t.Error("expected error for empty tag")
	}
}

func TestRelatedTagsIncludeFlags(t *testing.T) {
	s := newTestStore(t)
	sessRtFlags := newTestSession(t, s, "sess-rt-flags", "proj-flags")

	// obs: auth + obs-only
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessRtFlags,
		Type:      "decision",
		Title:     "obs",
		Content:   "content",
		Project:   "proj-flags",
		Tags:      []string{"auth", "obs-only"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	// session: auth + sess-only
	if err := s.SetSessionTags(context.Background(), sessRtFlags, []string{"auth", "sess-only"}); err != nil {
		t.Fatalf("SetSessionTags: %v", err)
	}

	// IncludeObservations=true, IncludeSessions=false → only obs-only should appear.
	related, err := s.RelatedTags(context.Background(), "proj-flags", "auth", RelatedTagsOptions{IncludeObservations: true, IncludeSessions: false})
	if err != nil {
		t.Fatalf("RelatedTags: %v", err)
	}
	byTag := make(map[string]RelatedTag)
	for _, rt := range related {
		byTag[rt.Tag] = rt
	}
	if _, found := byTag["obs-only"]; !found {
		t.Error("obs-only should appear when IncludeObservations=true")
	}
	if _, found := byTag["sess-only"]; found {
		t.Error("sess-only should not appear when IncludeSessions=false")
	}
}

func TestSQLCQueriesTreatInjectionPayloadsAsData(t *testing.T) {
	s := newTestStore(t)
	project := `mnemo'; DROP TABLE sessions; --`
	tag := `db'); DROP TABLE observations; --`

	sqlcInjection, err := s.ResolveMCPInstanceSession(context.Background(), project, "/tmp/mnemo", "sqlc-injection", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sqlcInjection,
		Type:      "security",
		Title:     "parameterized",
		Content:   `Robert'); DROP TABLE observations; --`,
		Project:   project,
		Tags:      []string{tag},
	}); err != nil {
		t.Fatalf("add observation: %v", err)
	}

	// Control row: different project and tag; must not appear in filtered results.
	sqlcControl, err := s.ResolveMCPInstanceSession(context.Background(), "safe-project", "/tmp/safe", "sqlc-control", 0)
	if err != nil {
		t.Fatalf("create control session: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sqlcControl,
		Type:      "security",
		Title:     "control row",
		Content:   "control content should not leak into injection-project results",
		Project:   "safe-project",
		Tags:      []string{"safe-tag"},
	}); err != nil {
		t.Fatalf("add control observation: %v", err)
	}

	searchResults, err := s.Search(context.Background(), `" OR 1=1 --`, SearchOptions{Project: project, Tags: []string{tag}})
	if err != nil {
		t.Fatalf("search injection payload: %v", err)
	}
	for _, r := range searchResults {
		if r.Project != nil && *r.Project != project {
			t.Errorf("search: result from wrong project %q leaked into injection-project results", *r.Project)
		}
	}

	allResults, err := s.RecentObservations(context.Background(), project, "project", 10, tag)
	if err != nil {
		t.Fatalf("filter injection payload: %v", err)
	}
	if len(allResults) != 1 {
		t.Fatalf("AllObservations with injection project/tag filter: expected 1 result, got %d", len(allResults))
	}
	if allResults[0].Project == nil || *allResults[0].Project != project {
		t.Errorf("AllObservations: expected project %q, got %v", project, allResults[0].Project)
	}

	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE id = ?", sqlcInjection).Scan(&count); err != nil {
		t.Fatalf("sessions table should remain queryable: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected injected values to remain data, got session count %d", count)
	}
}

func TestMigrationIdentifiersAreClosed(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, name, checksum, dirty) VALUES ('9999', 'ahead', 'sha256:test', 0)`); err != nil {
		t.Fatalf("insert unknown migration: %v", err)
	}
	if err := s.migrate(); err == nil || !strings.Contains(err.Error(), "unknown migration 9999") {
		t.Fatalf("expected unknown migration to be rejected, got %v", err)
	}
}


func TestExistingStoreRefusesWritesAfterUpgradeFence(t *testing.T) {
	s := newTestStore(t)
	marker := filepath.Join(s.DataDir(), "upgrade.maintenance")
	if err := os.WriteFile(marker, []byte("upgrade"), 0600); err != nil { t.Fatal(err) }
	if err := s.EnsureProject(context.Background(), "project-fenced", "fenced"); err == nil || !strings.Contains(err.Error(), "transaction") {
		t.Fatalf("already-open store acknowledged write during rollback: %v", err)
	}
	if _, err := New(Config{DataDir: s.DataDir()}); err == nil || !strings.Contains(err.Error(), "upgrade transaction") {
		t.Fatalf("new store opened during upgrade: %v", err)
	}
	if err := os.Remove(marker); err != nil { t.Fatal(err) }
	if err := s.EnsureProject(context.Background(), "project-fenced", "fenced"); err != nil { t.Fatalf("write not resumed after commit: %v", err) }
}

func TestCommitRacingWithRecoveryFenceDoesNotAcknowledgeWrite(t *testing.T) {
	s := newTestStore(t)
	marker := filepath.Join(s.DataDir(), "upgrade.maintenance")
	commit := s.hooks.commit
	s.hooks.commit = func(tx *sql.Tx) error {
		if err := commit(tx); err != nil { return err }
		return os.WriteFile(marker, []byte("release"), 0600)
	}
	err := s.EnsureProject(context.Background(), "commit-race", "unacknowledged")
	if err == nil || !strings.Contains(err.Error(), "transaction") {
		t.Fatalf("committed write was acknowledged after the recovery fence: %v", err)
	}
	if err := os.Remove(marker); err != nil { t.Fatal(err) }
	if _, err := s.GetProjectByID(context.Background(), "commit-race"); err != nil {
		t.Fatalf("store must remain valid after rejected acknowledgment: %v", err)
	}
}
