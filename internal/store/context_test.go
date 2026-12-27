package store

import (
	"context"
	"strings"
	"testing"
)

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

func TestFormatContextQueryErrors(t *testing.T) {
	t.Run("recent sessions error", func(t *testing.T) {
		s := newTestStore(t)
		_ = s.Close()
		if _, err := s.FormatContext(context.Background(), "", "", ContextOptions{}); err == nil {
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
		if _, err := s.FormatContext(context.Background(), "", "", ContextOptions{}); err == nil {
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
		if _, err := s.FormatContext(context.Background(), "", "", ContextOptions{}); err == nil {
			t.Fatalf("expected format context to fail from recent prompts")
		}
	})
}

func TestFormatContextIncludesSessionSummary(t *testing.T) {
	s := newTestStore(t)
	sC, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-c", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sC, Type: "note", Title: "n", Content: "n", Project: "mnemo"}); err != nil {
		t.Fatalf("add obs: %v", err)
	}

	if err := s.EndSession(context.Background(), sC, "has summary"); err != nil {
		t.Fatalf("end session: %v", err)
	}
	ctx, err := s.FormatContext(context.Background(), "mnemo", "project", ContextOptions{})
	if err != nil {
		t.Fatalf("format context with summary: %v", err)
	}
	if !strings.Contains(ctx, "has summary") {
		t.Fatalf("expected session summary included in context")
	}
}
