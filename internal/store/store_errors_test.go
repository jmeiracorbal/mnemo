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
	"testing/iotest"
	"time"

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

func TestSyncIDFailureAbortsMemoryWrites(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := newTestSession(t, s, "sync-id-failure", "mnemo")
	event, err := protocol.NewEvent(protocol.EventExecutionStarted, "mnemo", "sync-id-execution", protocol.ExecutionStartedPayload{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyTestEvent(t, s, event); err != nil {
		t.Fatal(err)
	}
	fact, err := protocol.NewEvent(protocol.EventGitCommitCreated, "mnemo", "sync-id-execution", protocol.GitCommitCreatedPayload{Hash: "commit", Message: "durable fact"})
	if err != nil {
		t.Fatal(err)
	}
	identity := testEventIdentity(t, fact)

	// Fault injection is isolated to this Store instance.
	original := s.entropy
	entropyErr := errors.New("entropy unavailable")
	s.entropy = iotest.ErrReader(entropyErr)

	// A second independent store still allocates identifiers normally.
	other := newTestStore(t)
	otherSession := newTestSession(t, other, "independent-entropy", "mnemo")
	if _, err := other.AddPrompt(ctx, AddPromptParams{SessionID: otherSession, Project: "mnemo", Content: "independent prompt"}); err != nil {
		t.Fatalf("entropy failure escaped its store: %v", err)
	}

	if id, err := newSyncID(s.entropy, "obs"); id != "" || !errors.Is(err, entropyErr) {
		t.Fatalf("identifier generation returned %q (%v)", id, err)
	}
	if id, err := s.AddObservation(ctx, AddObservationParams{
		SessionID: sessionID, Project: "mnemo", Type: "note", Title: "new", Content: "new content",
		Provenance: ProvenanceInput{AgentID: AgentCLI, SourceKindID: SourceCLI},
	}); id != 0 || !errors.Is(err, entropyErr) {
		t.Fatalf("observation write returned %d (%v)", id, err)
	}
	if id, err := s.AddPrompt(ctx, AddPromptParams{SessionID: sessionID, Project: "mnemo", Content: "new prompt"}); id != 0 || !errors.Is(err, entropyErr) {
		t.Fatalf("prompt write returned %d (%v)", id, err)
	}
	err = s.ApplyDurableEvent(ctx, identity, fact)
	var fault *protocol.DeliveryFault
	if !errors.As(err, &fault) || fault.Class != protocol.DeliveryTransient || !errors.Is(err, entropyErr) {
		t.Fatalf("event generation failure was not retained: %v", err)
	}
	stats, err := s.Stats(ctx)
	if err != nil || stats.TotalObservations != 0 || stats.TotalPrompts != 0 {
		t.Fatalf("failed writes left partial memory: %+v (%v)", stats, err)
	}
	// The original delivery can complete once the source of entropy recovers.
	s.entropy = original
	if err := s.ApplyDurableEvent(ctx, identity, fact); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyDurableEvent(ctx, identity, fact); err != nil {
		t.Fatal(err)
	}
	stats, err = s.Stats(ctx)
	if err != nil || stats.TotalObservations != 1 || stats.TotalPrompts != 0 {
		t.Fatalf("redelivery did not commit exactly once: %+v (%v)", stats, err)
	}
}

func TestTransactionsRejectMissingHooks(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := newTestSession(t, s, "tx-hooks", "project")
	hooks := s.hooks
	for _, missing := range []storeHooks{
		{commit: hooks.commit},
		{beginTx: hooks.beginTx},
	} {
		s.hooks = missing
		if id, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: sessionID, Project: "project", Type: "note",
			Title: "unconfigured transaction", Content: "must not persist",
		}); id != 0 || err == nil || !strings.Contains(err.Error(), "transaction hooks are required") {
			t.Fatalf("missing hooks returned %d (%v)", id, err)
		}
	}
	s.hooks = hooks
	rows, err := s.SessionObservations(ctx, sessionID, 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("unconfigured transaction left memory: %d (%v)", len(rows), err)
	}
}

func TestMissingStoredProvenanceIsNotAnAbsentSession(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := "provenance-owner"
	if err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		return s.createSessionTx(ctx, tx, sessionID, "mnemo", t.TempDir(), ProvenanceInput{
			AgentID: AgentCLI, SourceKindID: SourceCLI, ToolID: "provenance-test",
		})
	}); err != nil {
		t.Fatal(err)
	}
	obsID, err := s.AddObservation(ctx, AddObservationParams{
		SessionID: sessionID, Project: "mnemo", Type: "note",
		Title: "focus", Content: "an observation without its own provenance",
	})
	if err != nil {
		t.Fatal(err)
	}
	// The catalog row exists but its identity can no longer resolve.
	// Use a real corrupt database fixture, not a production bypass.
	s.db.SetMaxOpenConns(1)
	if _, err := s.db.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM tools WHERE id = 'provenance-test'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	if session, err := s.GetSession(ctx, sessionID); session != nil || err == nil || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing provenance became absent session: %+v (%v)", session, err)
	}
	if timeline, err := s.Timeline(ctx, obsID, 1, 1); timeline != nil || err == nil || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("timeline accepted corrupt provenance: %+v (%v)", timeline, err)
	}
	for _, spec := range []struct {
		operation protocol.Operation
		id string
		input any
	}{
		{protocol.OperationSessionExists, "", protocol.SessionIDInput{SessionID: sessionID}},
		{protocol.OperationPromptCreate, "corrupt-prompt", protocol.PromptCreateInput{SessionID: sessionID, ProjectID: "mnemo", Content: "prompt"}},
		{protocol.OperationCapturePassive, "corrupt-passive", protocol.CapturePassiveInput{SessionID: sessionID, ProjectID: "mnemo", Content: "## Key Learnings\n1. A valid learning must not bypass corrupt ownership metadata"}},
	} {
		req, err := protocol.NewRequest(spec.operation, spec.id, spec.input)
		if err != nil { t.Fatal(err) }
		raw, err := json.Marshal(req)
		if err != nil { t.Fatal(err) }
		response, err := s.ExecuteProtocolRequest(ctx, raw)
		var coded *protocol.Error
		if err == nil || errors.As(err, &coded) || errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("%s masked storage corruption: %s (%v)", spec.operation, response, err)
		}
	}
	stats, err := s.Stats(ctx)
	if err != nil || stats.TotalObservations != 1 || stats.TotalPrompts != 0 {
		t.Fatalf("corrupt session accepted writes: %+v (%v)", stats, err)
	}
}

func TestStoredExtensionErrorsAreNotRequestValidationErrors(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	schema := protocol.ExtensionSchema{
		Namespace: "inventory", Version: 1,
		Fields: map[string]protocol.ExtensionField{"serial": {Kind: protocol.FieldString, Indexed: true}},
	}
	if err := s.InstallExtensionSchemas(ctx, []protocol.ExtensionSchema{schema}); err != nil {
		t.Fatal(err)
	}
	sessionID := newTestSession(t, s, "extension-corruption", "mnemo")
	id, err := s.AddObservation(ctx, AddObservationParams{
		SessionID: sessionID, Project: "mnemo", Type: "note", Title: "asset", Content: "public content",
		Extensions: protocol.Extensions{"inventory": {Version: 1, Fields: map[string]json.RawMessage{"serial": json.RawMessage(`"ABC"`)}}},
	})
	if err != nil { t.Fatal(err) }
	if _, err := s.db.ExecContext(ctx, "UPDATE observation_extension_fields SET field_value = '123' WHERE observation_id = ?", id); err != nil {
		t.Fatal(err)
	}
	var coded *protocol.Error
	if result, err := s.GetObservation(ctx, id); result != nil || err == nil || errors.As(err, &coded) {
		t.Fatalf("stored extension corruption was treated as invalid input: %+v (%v)", result, err)
	}
	if result, err := s.Search(ctx, "", SearchOptions{Project: "mnemo"}); result != nil || err == nil || errors.As(err, &coded) {
		t.Fatalf("search masked stored extension corruption: %+v (%v)", result, err)
	}
}

func TestTagAggregatesRejectInvalidStoredDates(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := newTestSession(t, s, "tag-corruption", "mnemo")
	for _, title := range []string{"valid date", "invalid date"} {
		id, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: sessionID, Project: "mnemo", Type: "note", Title: title,
			Content: title, Tags: []string{"auth"}, Strict: true,
		})
		if err != nil { t.Fatal(err) }
		if title == "invalid date" {
			if _, err := s.db.ExecContext(ctx, "UPDATE observations SET created_at = 'not-a-date' WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if result, err := s.ListTags(ctx, "mnemo"); result != nil || err == nil {
		t.Fatalf("tag list hid invalid persisted timestamp: %+v (%v)", result, err)
	}
	if result, err := s.TagStats(ctx, "mnemo", TagStatsOptions{UnusedSince: time.Now().Add(time.Hour)}); result != nil || err == nil {
		t.Fatalf("tag stats hid invalid persisted timestamp: %+v (%v)", result, err)
	}
}

func TestSessionImportDoesNotIgnoreUnexpectedConstraintFailure(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	// A secondary unique constraint is deliberately not the session identity.
	if _, err := s.db.ExecContext(ctx, "CREATE UNIQUE INDEX test_unique_session_directory ON sessions(directory)"); err != nil {
		t.Fatal(err)
	}
	archive := &ExportData{Sessions: []Session{
		{ID: "first-session", Project: "mnemo", Directory: "/same-directory", StartedAt: Now()},
		{ID: "second-session", Project: "mnemo", Directory: "/same-directory", StartedAt: Now()},
	}}
	if result, err := s.Import(ctx, archive); result != nil || err == nil {
		t.Fatalf("import ignored a non-identity constraint: %+v (%v)", result, err)
	}
	count, err := s.q.CountSessions(ctx)
	if err != nil || count != 0 {
		t.Fatalf("failed archive left sessions: %d (%v)", count, err)
	}
	archive.Sessions = archive.Sessions[:1]
	if result, err := s.Import(ctx, archive); err != nil || result.SessionsImported != 1 {
		t.Fatalf("valid import failed: %+v (%v)", result, err)
	}
	if result, err := s.Import(ctx, archive); err != nil || result.SessionsImported != 0 {
		t.Fatalf("identical session was not recognized: %+v (%v)", result, err)
	}
	archive.Sessions[0].Project = "other-project"
	var coded *protocol.Error
	if result, err := s.Import(ctx, archive); result != nil || !errors.As(err, &coded) || coded.Code != protocol.CodeProjectMismatch {
		t.Fatalf("conflicting session ownership was ignored: %+v (%v)", result, err)
	}
}

func TestTopicConsolidationRollsBackOnLaterWriteFailure(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := newTestSession(t, s, "consolidation-failure", "mnemo")
	var ids []int64
	for _, title := range []string{"first", "second"} {
		id, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: sessionID, Project: "mnemo", Type: "note", Title: title,
			Content: title, TopicKey: "source/" + title,
		})
		if err != nil { t.Fatal(err) }
		ids = append(ids, id)
		source := "source"
		if _, err := s.UpdateObservation(ctx, id, UpdateObservationParams{TopicKey: &source}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `
		CREATE TRIGGER fail_second_topic_update
		BEFORE UPDATE OF topic_key ON observations
		WHEN NEW.topic_key = 'target' AND (SELECT COUNT(*) FROM observations WHERE topic_key = 'target') > 0
		BEGIN SELECT RAISE(ABORT, 'forced later topic update failure'); END
	`); err != nil {
		t.Fatal(err)
	}
	plan, err := s.ConsolidateMemoryTopic(ctx, "source", "target", "mnemo", "project")
	if plan != nil || err == nil {
		t.Fatalf("failed consolidation returned a plan: %+v (%v)", plan, err)
	}
	for _, id := range ids {
		obs, err := s.GetObservation(ctx, id)
		if err != nil || obs.TopicKey == nil || *obs.TopicKey != "source" {
			t.Fatalf("consolidation committed partially: %+v (%v)", obs, err)
		}
	}
}
