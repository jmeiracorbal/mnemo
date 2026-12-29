package store

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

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

func TestPassiveCaptureDedupesPreparedContentWithinProject(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	s.cfg.MaxObservationLength = 72
	session := newTestSession(t, s, "passive-prepared", "project-a")
	other := newTestSession(t, s, "passive-other", "project-b")
	content := strings.Repeat("x", 59) + "é public learning with <private>database secret</private> remaining content"
	text := "## Key Learnings\n1. " + content
	capture := func(id, raw string) *PassiveCaptureResult {
		t.Helper()
		result, err := s.PassiveCapture(ctx, PassiveCaptureParams{SessionID: id, Content: raw, Source: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := capture(session, text)
	if first.Saved != 1 || first.Duplicates != 0 {
		t.Fatalf("first capture: %+v", first)
	}
	second := capture(session, strings.ReplaceAll(text, "database secret", "different private value"))
	if second.Saved != 0 || second.Duplicates != 1 {
		t.Fatalf("prepared duplicate not recognized: %+v", second)
	}
	if result := capture(other, text); result.Saved != 1 || result.Duplicates != 0 {
		t.Fatalf("another project was incorrectly deduplicated: %+v", result)
	}
	rows, err := observationsInSession(ctx, s, session)
	if err != nil || len(rows) != 1 || !utf8.ValidString(rows[0].Title) || !utf8.ValidString(rows[0].Content) ||
		strings.Contains(rows[0].Content, "secret") || rows[0].Title != strings.Repeat("x", 59)+"..." {
		t.Fatalf("invalid prepared capture: %+v (%v)", rows, err)
	}
	for _, tag := range first.SuggestedTags {
		if tag == "database" || tag == "db" {
			t.Fatal("private content reached suggested tags")
		}
	}
}
