package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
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

func TestPersistenceErrorPropagation(t *testing.T) {
	t.Run("Stats fails when a backing table is unavailable", func(t *testing.T) {
		s := newTestStore(t)
		ctx := context.Background()
		if _, err := s.db.ExecContext(ctx, `DROP TABLE user_prompts`); err != nil {
			t.Fatal(err)
		}
		stats, err := s.Stats(ctx)
		if err == nil {
			t.Fatalf("expected Stats error when user_prompts table is missing, got %+v", stats)
		}
		if stats != nil {
			t.Fatalf("expected nil stats on error, got %+v", stats)
		}
	})

	t.Run("Timeline propagates session lookup and count database errors", func(t *testing.T) {
		s := newTestStore(t)
		ctx := context.Background()
		sID, err := s.ResolveMCPInstanceSession(ctx, "mnemo", "/tmp/mnemo", "tl-err", 0)
		if err != nil {
			t.Fatal(err)
		}
		obsID, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: sID, Project: "mnemo", Type: "note", Title: "focus", Content: "timeline focus",
		})
		if err != nil {
			t.Fatal(err)
		}

		// Break session tag lookup (called by GetSession inside Timeline) without breaking GetObservation.
		if _, err := s.db.ExecContext(ctx, `DROP TABLE session_tags`); err != nil {
			t.Fatal(err)
		}
		res, err := s.Timeline(ctx, obsID, 2, 2)
		if err == nil {
			t.Fatalf("expected Timeline error when GetSession fails, got %+v", res)
		}
		if res != nil {
			t.Fatalf("expected nil timeline on error, got %+v", res)
		}
	})

	t.Run("PassiveCapture fails on closed database instead of returning partial success", func(t *testing.T) {
		s := newTestStore(t)
		ctx := context.Background()
		sID, err := s.ResolveMCPInstanceSession(ctx, "mnemo", "/tmp/mnemo", "pc-closed", 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		res, err := s.PassiveCapture(ctx, PassiveCaptureParams{
			SessionID: sID,
			Project:   "mnemo",
			Content:   "## Key Learnings\n1. Always propagate persistence errors from duplicate checks\n",
			Source:    "test",
		})
		if err == nil {
			t.Fatalf("expected PassiveCapture error on closed database, got %+v", res)
		}
		if res != nil {
			t.Fatalf("expected nil result on PassiveCapture error, got %+v", res)
		}
	})

	t.Run("PassiveCapture fails on duplicate lookup error and rolls back atomically on failed transaction", func(t *testing.T) {
		s := newTestStore(t)
		ctx := context.Background()
		sID, err := s.ResolveMCPInstanceSession(ctx, "mnemo", "/tmp/mnemo", "pc-atomic", 0)
		if err != nil {
			t.Fatal(err)
		}

		// Trigger fails on the second passive insert, proving the first insert rolls back atomically.
		if _, err := s.db.ExecContext(ctx, `
			CREATE TRIGGER fail_second_passive_insert
			BEFORE INSERT ON observations
			WHEN NEW.type = 'passive' AND (SELECT COUNT(*) FROM observations WHERE type = 'passive') >= 1
			BEGIN
				SELECT RAISE(ABORT, 'forced passive insert failure');
			END;
		`); err != nil {
			t.Fatal(err)
		}

		res, err := s.PassiveCapture(ctx, PassiveCaptureParams{
			SessionID: sID,
			Project:   "mnemo",
			Content: "## Key Learnings\n" +
				"1. First learning that must roll back when the second insert fails\n" +
				"2. Second learning that triggers a mid-transaction persistence failure\n",
			Source: "test",
		})
		if err == nil {
			t.Fatalf("expected PassiveCapture error on mid-transaction failure, got %+v", res)
		}
		if res != nil {
			t.Fatalf("expected nil result on failed transaction, got %+v", res)
		}
		obs, err := s.SessionObservations(ctx, sID, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(obs) != 0 {
			t.Fatalf("expected atomic rollback with 0 persisted observations, got %d", len(obs))
		}
	})

	t.Run("Protocol session checks propagate closed database errors instead of false negative or project mismatch", func(t *testing.T) {
		s := newTestStore(t)
		ctx := context.Background()
		sID, err := s.ResolveMCPInstanceSession(ctx, "mnemo", "/tmp/mnemo", "proto-closed", 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		reqs := []protocol.Request{}
		r1, err := protocol.NewRequest(protocol.OperationSessionExists, "", protocol.SessionIDInput{SessionID: sID})
		if err != nil {
			t.Fatal(err)
		}
		r2, err := protocol.NewRequest(protocol.OperationPromptCreate, "req-prompt", protocol.PromptCreateInput{
			SessionID: sID, ProjectID: "mnemo", Content: "prompt body",
		})
		if err != nil {
			t.Fatal(err)
		}
		r3, err := protocol.NewRequest(protocol.OperationCapturePassive, "req-passive", protocol.CapturePassiveInput{
			SessionID: sID, ProjectID: "mnemo", Content: "## Key Learnings\n1. Always propagate database errors cleanly\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		reqs = append(reqs, r1, r2, r3)

		for _, req := range reqs {
			raw, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			if resp, err := s.ExecuteProtocolRequest(ctx, raw); err == nil {
				t.Fatalf("operation %s succeeded on closed database: %s", req.Operation, string(resp))
			}
		}
	})
}
