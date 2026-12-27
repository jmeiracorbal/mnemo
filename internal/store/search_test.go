package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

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

	ctx, err := s.FormatContext(context.Background(), "mnemo", "personal", ContextOptions{})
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

func TestSearchTypeFilterAndTimelineAfter(t *testing.T) {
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
