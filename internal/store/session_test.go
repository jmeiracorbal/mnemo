package store

import "context"
import "testing"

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

func TestRecentQueriesUseDefaultLimitsAndProjectFilters(t *testing.T) {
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

	recentPrompts, err := s.RecentPrompts(context.Background(), "", 0)
	if err != nil {
		t.Fatalf("recent prompts default limit: %v", err)
	}
	if len(recentPrompts) != 0 {
		t.Fatalf("expected zero prompts, got %d", len(recentPrompts))
	}
}

func TestStatsWithClosedDatabase(t *testing.T) {
	s := newTestStore(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats == nil || stats.TotalSessions != 0 || stats.TotalObservations != 0 ||
		stats.TotalPrompts != 0 || len(stats.Projects) != 0 {
		t.Fatalf("unexpected statistics after database close: %+v", stats)
	}
}
