package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreErrorBranchesWithClosedDatabase(t *testing.T) {
	s := newTestStore(t)

	if err := s.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	if _, err := s.GetSession(context.Background(), "missing"); err == nil {
		t.Fatalf("expected GetSession error when db is closed")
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
	if _, err := s.Timeline(context.Background(), 1, 1, 1); err == nil {
		t.Fatalf("expected Timeline error when db is closed")
	}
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

	t.Run("upgrades a database containing only sessions and prompts", func(t *testing.T) {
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
			t.Fatalf("create partial schema: %v", err)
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

func TestNewPropagatesDatabaseOpenError(t *testing.T) {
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
}

func TestClosedDatabaseRejectsObservationAndPromptWrites(t *testing.T) {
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
		t.Fatalf("expected topic observation write error on closed db")
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sE, Type: "note", Title: "x", Content: "y", Project: "mnemo"}); err == nil {
		t.Fatalf("expected ordinary observation write error on closed db")
	}
	if _, err := s.AddPrompt(context.Background(), AddPromptParams{SessionID: sE, Content: "x"}); err == nil {
		t.Fatalf("expected add prompt error on closed db")
	}
}
