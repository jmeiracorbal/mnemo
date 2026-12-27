package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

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
				SyncID:    "obs-missing-session",
				Project:   nullableString("mnemo"),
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
				SyncID:    "prompt-missing-session",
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

func TestImportRequiresStableIdentityAndRollsBack(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	project := "archive-project"
	for _, data := range []*ExportData{
		{Observations: []Observation{{SessionID: "archive-session", Project: &project, Content: "missing identity"}}},
		{Prompts: []Prompt{{SessionID: "archive-session", Project: project, Content: "missing identity"}}},
	} {
		data.Sessions = []Session{{ID: "archive-session", Project: project, Directory: t.TempDir(), StartedAt: Now()}}
		result, err := s.Import(ctx, data)
		var coded *protocol.Error
		if result != nil || !errors.As(err, &coded) || coded.Code != protocol.CodeInvalidReference {
			t.Fatalf("invalid archive identity was accepted: %+v (%v)", result, err)
		}
		if _, err := s.GetSession(ctx, "archive-session"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("rejected archive left a session: %v", err)
		}
	}
}

func TestImportUsesIdentityInsteadOfContent(t *testing.T) {
	src := newTestStore(t)
	ctx := context.Background()
	for _, project := range []string{"project-a", "project-b"} {
		id := newTestSession(t, src, project, project)
		if _, err := src.AddObservation(ctx, AddObservationParams{
			SessionID: id, Project: project, Type: "note", Title: "same", Content: "same content",
		}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := src.Export(ctx)
	if err != nil || len(data.Observations) != 2 {
		t.Fatalf("export observations: %+v (%v)", data, err)
	}
	dst := newTestStore(t)
	first, err := dst.Import(ctx, data)
	if err != nil || first.ObservationsImported != 2 {
		t.Fatalf("distinct archive identities were consolidated: %+v (%v)", first, err)
	}
	replay, err := dst.Import(ctx, data)
	if err != nil || replay.ObservationsImported != 0 {
		t.Fatalf("archive identity replay changed state: %+v (%v)", replay, err)
	}
}

func TestArchivePromptReplayPreservesIdentityAndMissingProvenance(t *testing.T) {
	ctx := context.Background()
	src := newTestStore(t)
	sessionID := newTestSession(t, src, "archive-prompt", "project-a")
	if _, err := src.AddPrompt(ctx, AddPromptParams{
		SessionID: sessionID, Project: "project-a", Content: "original prompt",
	}); err != nil {
		t.Fatal(err)
	}
	data, err := src.Export(ctx)
	if err != nil || len(data.Prompts) != 1 {
		t.Fatalf("export: %+v (%v)", data, err)
	}
	dst := newTestStore(t)
	first, err := dst.Import(ctx, data)
	if err != nil || first.PromptsImported != 1 {
		t.Fatalf("first import: %+v (%v)", first, err)
	}
	replay, err := dst.Import(ctx, data)
	if err != nil || replay.PromptsImported != 0 {
		t.Fatalf("replayed import: %+v (%v)", replay, err)
	}
	prompts, err := dst.RecentPrompts(ctx, "project-a", 10)
	if err != nil || len(prompts) != 1 || prompts[0].SyncID != data.Prompts[0].SyncID ||
		prompts[0].Provenance != nil {
		t.Fatalf("prompt identity or provenance changed: %+v (%v)", prompts, err)
	}
	anotherSession := newTestSession(t, dst, "archive-other-session", "project-a")
	data.Sessions = nil
	data.Prompts[0].SessionID = anotherSession
	conflict, err := dst.Import(ctx, data)
	var sessionError *protocol.Error
	if conflict != nil || !errors.As(err, &sessionError) || sessionError.Code != protocol.CodeConflict ||
		sessionError.Reason != protocol.ConflictIdentityExists {
		t.Fatalf("same-project session mismatch accepted: %+v (%v)", conflict, err)
	}
	foreign := newTestSession(t, dst, "archive-foreign", "project-b")
	data.Prompts[0].SessionID = foreign
	data.Prompts[0].Project = "project-b"
	result, err := dst.Import(ctx, data)
	var coded *protocol.Error
	if result != nil || !errors.As(err, &coded) || coded.Code != protocol.CodeProjectMismatch {
		t.Fatalf("foreign identity accepted: %+v (%v)", result, err)
	}
}
