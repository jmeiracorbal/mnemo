package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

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

	s, err := New(testStoreConfig(t, dataDir))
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

func TestRemigrateLeavesNoDirtyMigrations(t *testing.T) {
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
		s, err := New(testStoreConfig(t, dataDir))
		if err != nil {
			t.Fatalf("new store: %v", err)
		}
		if _, err := s.db.Exec(`UPDATE schema_migrations SET dirty = 1 WHERE version = '0001'`); err != nil {
			_ = s.Close()
			t.Fatalf("dirty migration: %v", err)
		}
		_ = s.Close()

		_, err = New(testStoreConfig(t, dataDir))
		if err == nil || !strings.Contains(err.Error(), "dirty migration 0001") {
			t.Fatalf("expected dirty migration error, got %v", err)
		}
	})
}

func TestStoreRejectsMigrationChecksumDrift(t *testing.T) {
	dataDir := t.TempDir()
	s, err := New(testStoreConfig(t, dataDir))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE schema_migrations SET checksum = 'sha256:changed' WHERE version = '0001'`); err != nil {
		t.Fatalf("change checksum: %v", err)
	}
	_ = s.Close()

	_, err = New(testStoreConfig(t, dataDir))
	if err == nil || !strings.Contains(err.Error(), "checksum changed") {
		t.Fatalf("expected checksum drift error, got %v", err)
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
