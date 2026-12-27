package store

import (
	"context"
	"strings"
	"testing"
)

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

func TestUpdateObservationMissingAndTruncatedContent(t *testing.T) {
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
	updated, err := s.UpdateObservation(context.Background(), id, UpdateObservationParams{Type: &newType, Content: &longContent})
	if err != nil {
		t.Fatalf("update with type+truncation: %v", err)
	}
	if updated.Type != newType || !strings.HasSuffix(updated.Content, "... [truncated]") {
		t.Fatalf("update did not persist type and truncated content: %+v", updated)
	}
}

func TestCapturePrivacyTruncationAndPromptQueries(t *testing.T) {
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

	ctx, err := s.FormatContext(context.Background(), "", "project", ContextOptions{})
	if err != nil {
		t.Fatalf("format context: %v", err)
	}
	if !strings.Contains(ctx, "Recent User Prompts") {
		t.Fatalf("expected prompts section in context output")
	}
}
