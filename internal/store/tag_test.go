package store

import (
	"context"
	"fmt"
	"testing"
)

func TestAddObservationWithTags(t *testing.T) {
	s := newTestStore(t)
	sessTags1 := newTestSession(t, s, "sess-tags-1", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTags1,
		Type:      "decision",
		Title:     "use sqlite for storage",
		Content:   "decided to use sqlite because it is embedded and requires no external process",
		Tags:      []string{"database", "architecture", "sqlite"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 3 {
		t.Fatalf("expected 3 tags, got %d: %v", len(obs.Tags), obs.Tags)
	}
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	// "database" is an alias for "db", so the stored tag is "db".
	for _, want := range []string{"db", "architecture", "sqlite"} {
		if !tagSet[want] {
			t.Errorf("missing tag %q, got: %v", want, obs.Tags)
		}
	}
}

func TestAddObservationTagNormalization(t *testing.T) {
	s := newTestStore(t)
	sessNorm := newTestSession(t, s, "sess-norm", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessNorm,
		Type:      "decision",
		Title:     "normalization test",
		Content:   "tags should be normalized to lowercase with hyphens",
		Tags:      []string{"  Auth  ", "BACKEND", "some thing"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if !tagSet["auth"] {
		t.Errorf("expected normalized tag 'auth', got: %v", obs.Tags)
	}
	if !tagSet["backend"] {
		t.Errorf("expected normalized tag 'backend', got: %v", obs.Tags)
	}
	if !tagSet["some-thing"] {
		t.Errorf("expected normalized tag 'some-thing', got: %v", obs.Tags)
	}
}

func TestUpdateObservationReplaceTags(t *testing.T) {
	s := newTestStore(t)
	sessUpdateTags := newTestSession(t, s, "sess-update-tags", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessUpdateTags,
		Type:      "decision",
		Title:     "original tags",
		Content:   "content with original tags",
		Tags:      []string{"alpha", "beta"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	newTags := []string{"gamma", "delta"}
	_, err = s.UpdateObservation(context.Background(), id, UpdateObservationParams{
		Tags: &newTags,
	})
	if err != nil {
		t.Fatalf("UpdateObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 2 {
		t.Fatalf("expected 2 tags after update, got %d: %v", len(obs.Tags), obs.Tags)
	}
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if tagSet["alpha"] || tagSet["beta"] {
		t.Error("old tags should have been replaced")
	}
	if !tagSet["gamma"] || !tagSet["delta"] {
		t.Errorf("new tags missing, got: %v", obs.Tags)
	}
}

func TestUpdateObservationClearTags(t *testing.T) {
	s := newTestStore(t)
	sessClearTags := newTestSession(t, s, "sess-clear-tags", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessClearTags,
		Type:      "decision",
		Title:     "tags to be cleared",
		Content:   "will have tags removed after update",
		Tags:      []string{"remove-me"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	empty := []string{}
	_, err = s.UpdateObservation(context.Background(), id, UpdateObservationParams{
		Tags: &empty,
	})
	if err != nil {
		t.Fatalf("UpdateObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 0 {
		t.Errorf("expected no tags after clear, got: %v", obs.Tags)
	}
}

func TestUpdateObservationOmittedTagsPreserved(t *testing.T) {
	s := newTestStore(t)
	sessPreserveTags := newTestSession(t, s, "sess-preserve-tags", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessPreserveTags,
		Type:      "decision",
		Title:     "preserve tags",
		Content:   "tags should not change when Tags field is nil",
		Tags:      []string{"keep-me"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	newTitle := "updated title"
	_, err = s.UpdateObservation(context.Background(), id, UpdateObservationParams{
		Title: &newTitle,
		// Tags is nil — should not touch tags
	})
	if err != nil {
		t.Fatalf("UpdateObservation: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	if len(obs.Tags) != 1 || obs.Tags[0] != "keep-me" {
		t.Errorf("expected tags to be preserved, got: %v", obs.Tags)
	}
}

func TestSuggestTags(t *testing.T) {
	cases := []struct {
		typ     string
		title   string
		content string
		wantTag string
	}{
		{"bugfix", "fix auth crash", "nil pointer in auth handler", "bug"},
		{"architecture", "database design", "chose sqlite over postgres", "architecture"},
		{"decision", "api versioning", "decided to use semver for api", "decision"},
		{"config", "ci pipeline", "set up github actions for ci", "config"},
	}

	for _, tc := range cases {
		tags := SuggestTags(tc.typ, tc.title, tc.content)
		if len(tags) == 0 {
			t.Errorf("SuggestTags(%q, %q, ...) returned no tags", tc.typ, tc.title)
			continue
		}
		found := false
		for _, tag := range tags {
			if tag == tc.wantTag {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("SuggestTags(%q, %q, ...) = %v, want tag %q", tc.typ, tc.title, tags, tc.wantTag)
		}
	}
}

func TestSuggestTagsNoBlockedTags(t *testing.T) {
	// Generic fallback ("topic") must not appear in suggestions.
	tags := SuggestTags("", "some observation", "general content without matching keywords")
	for _, tag := range tags {
		if isBlockedTag(tag) {
			t.Errorf("SuggestTags returned blocked tag %q: %v", tag, tags)
		}
	}
}

func TestNormalizeTag(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"auth", "auth"},
		{"  Auth  ", "auth"},
		{"BACKEND", "backend"},
		{"some thing", "some-thing"},
		{"foo--bar", "foo-bar"},
		{"", ""},
		{"   ", ""},
		{"-leading", "leading"},
		{"trailing-", "trailing"},
		// single-char tags are dropped
		{"a", ""},
		// alias resolution
		{"authentication", "auth"},
		{"AUTHORIZATION", "auth"},
		{"database", "db"},
		{"testing", "test"},
		{"deployment", "deploy"},
		{"configuration", "config"},
	}
	for _, tc := range cases {
		got := normalizeTag(tc.input)
		if got != tc.want {
			t.Errorf("normalizeTag(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestObservationTagLimit(t *testing.T) {
	s := newTestStore(t)
	sessTagLimit := newTestSession(t, s, "sess-tag-limit", "mnemo")

	many := make([]string, 20)
	for i := range many {
		many[i] = fmt.Sprintf("tag%02d", i)
	}
	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTagLimit,
		Type:      "decision",
		Title:     "tag limit test",
		Content:   "test",
		Tags:      many,
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}
	if len(obs.Tags) > maxTagsPerObservation {
		t.Errorf("stored %d tags, want at most %d", len(obs.Tags), maxTagsPerObservation)
	}
}

func TestSessionTagLimit(t *testing.T) {
	s := newTestStore(t)
	sessStagLimit := newTestSession(t, s, "sess-stag-limit", "mnemo")

	many := make([]string, 15)
	for i := range many {
		many[i] = fmt.Sprintf("stag%02d", i)
	}
	if err := s.SetSessionTags(context.Background(), sessStagLimit, many); err != nil {
		t.Fatalf("SetSessionTags: %v", err)
	}
	sess, err := s.GetSession(context.Background(), sessStagLimit)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if len(sess.Tags) > maxTagsPerSession {
		t.Errorf("stored %d session tags, want at most %d", len(sess.Tags), maxTagsPerSession)
	}
}

func TestBlockedTagsNotStored(t *testing.T) {
	s := newTestStore(t)
	sessBlocked := newTestSession(t, s, "sess-blocked", "mnemo")

	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessBlocked,
		Type:      "decision",
		Title:     "blocked tag test",
		Content:   "test",
		Tags:      []string{"auth", "topic", "general", "backend"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	obs, err := s.GetObservation(context.Background(), id)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if tagSet["topic"] {
		t.Error("blocked tag 'topic' was stored")
	}
	if tagSet["general"] {
		t.Error("blocked tag 'general' was stored")
	}
	if !tagSet["auth"] {
		t.Error("valid tag 'auth' was not stored")
	}
	if !tagSet["backend"] {
		t.Error("valid tag 'backend' was not stored")
	}
}

func TestMergeTags(t *testing.T) {
	s := newTestStore(t)
	sessMerge := newTestSession(t, s, "sess-merge", "mnemo")
	provenance := ProvenanceInput{AgentID: AgentCursor, SourceKindID: SourceMCP, ToolID: ToolMemSave}

	id1, _ := s.AddObservation(context.Background(), AddObservationParams{
		SessionID:  sessMerge,
		Type:       "decision",
		Title:      "obs with authentication tag",
		Content:    "test",
		Project:    "mnemo",
		Tags:       []string{"backend", "auth"},
		Provenance: provenance,
	})
	id2, _ := s.AddObservation(context.Background(), AddObservationParams{
		SessionID:  sessMerge,
		Type:       "decision",
		Title:      "obs with backend tag only",
		Content:    "test",
		Project:    "mnemo",
		Tags:       []string{"backend"},
		Provenance: provenance,
	})

	obsCount, sessCount, err := s.MergeTags(context.Background(), "mnemo", "backend", "infra")
	if err != nil {
		t.Fatalf("MergeTags: %v", err)
	}
	if obsCount != 2 {
		t.Errorf("MergeTags obsCount = %d, want 2", obsCount)
	}
	if sessCount != 0 {
		t.Errorf("MergeTags sessCount = %d, want 0", sessCount)
	}

	obs1, _ := s.GetObservation(context.Background(), id1)
	obs2, _ := s.GetObservation(context.Background(), id2)

	for _, obs := range []*Observation{obs1, obs2} {
		tagSet := make(map[string]bool)
		for _, tag := range obs.Tags {
			tagSet[tag] = true
		}
		if tagSet["backend"] {
			t.Errorf("obs %d still has old tag 'backend' after merge", obs.ID)
		}
		if !tagSet["infra"] {
			t.Errorf("obs %d missing new tag 'infra' after merge", obs.ID)
		}
	}

}

func TestMergeTagsBlockedTarget(t *testing.T) {
	s := newTestStore(t)
	_, _, err := s.MergeTags(context.Background(), "mnemo", "auth", "topic")
	if err == nil {
		t.Error("expected error merging into blocked tag 'topic', got nil")
	}
}

// TestMergeTagsLegacyAlias verifies migration of stored tags that predate alias resolution.
func TestMergeTagsLegacyAlias(t *testing.T) {
	s := newTestStore(t)
	sessLegacy := newTestSession(t, s, "sess-legacy", "mnemo")

	// Insert directly with raw tag to simulate pre-alias data.
	id, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessLegacy,
		Type:      "decision",
		Title:     "legacy db obs",
		Content:   "test",
		Tags:      []string{"backend"},
	})
	if err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	// Seed a legacy tag directly in the DB to bypass normalizeTag alias.
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO observation_tags (observation_id, tag) VALUES (?, ?)`, id, "database"); err != nil {
		t.Fatalf("seed legacy tag: %v", err)
	}

	obsCount, _, err := s.MergeTags(context.Background(), "mnemo", "database", "db")
	if err != nil {
		t.Fatalf("MergeTags: %v", err)
	}
	if obsCount != 1 {
		t.Errorf("MergeTags obsCount = %d, want 1", obsCount)
	}

	obs, _ := s.GetObservation(context.Background(), id)
	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if tagSet["database"] {
		t.Error("legacy tag 'database' still present after merge")
	}
	if !tagSet["db"] {
		t.Error("canonical tag 'db' missing after merge")
	}
}

func TestTopicKeyUpsertPreservesTags(t *testing.T) {
	s := newTestStore(t)
	sessTopicTags := newTestSession(t, s, "sess-topic-tags", "mnemo")

	// First save with topic key and tags
	_, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTopicTags,
		Type:      "architecture",
		Title:     "auth model",
		Content:   "initial auth design details",
		TopicKey:  "architecture/auth-model",
		Tags:      []string{"auth", "architecture"},
	})
	if err != nil {
		t.Fatalf("AddObservation first: %v", err)
	}

	// Upsert via topic key with different tags
	id2, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessTopicTags,
		Type:      "architecture",
		Title:     "auth model updated",
		Content:   "revised auth design with jwt token",
		TopicKey:  "architecture/auth-model",
		Tags:      []string{"auth", "jwt"},
	})
	if err != nil {
		t.Fatalf("AddObservation upsert: %v", err)
	}

	obs, err := s.GetObservation(context.Background(), id2)
	if err != nil {
		t.Fatalf("GetObservation: %v", err)
	}

	tagSet := make(map[string]bool)
	for _, tag := range obs.Tags {
		tagSet[tag] = true
	}
	if !tagSet["auth"] || !tagSet["jwt"] {
		t.Errorf("expected tags [auth, jwt] after upsert, got: %v", obs.Tags)
	}
}

func TestSetSessionTagsPersistsAndLoads(t *testing.T) {
	s := newTestStore(t)
	sessTagSession := newTestSession(t, s, "sess-tag-session", "mnemo")

	if err := s.SetSessionTags(context.Background(), sessTagSession, []string{"backend", "AUTH", "back-end"}); err != nil {
		t.Fatalf("SetSessionTags: %v", err)
	}

	sess, err := s.GetSession(context.Background(), sessTagSession)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	tagSet := make(map[string]bool)
	for _, tag := range sess.Tags {
		tagSet[tag] = true
	}
	if !tagSet["backend"] {
		t.Errorf("expected tag 'backend', got: %v", sess.Tags)
	}
	if !tagSet["auth"] {
		t.Errorf("expected tag 'auth' (normalized from 'AUTH'), got: %v", sess.Tags)
	}
	// "back-end" normalizes to "back-end" but "backend" is already in the set —
	// both should be present since they normalize differently.
	if !tagSet["back-end"] {
		t.Errorf("expected tag 'back-end', got: %v", sess.Tags)
	}
}

func TestSuggestTagsNoSubstringMatch(t *testing.T) {
	// "decision" as type should not suggest "ci" (substring of "decision")
	tags := SuggestTags("decision", "some decision about architecture", "we decided to use X")
	for _, tag := range tags {
		if tag == "ci" {
			t.Errorf("SuggestTags incorrectly suggested 'ci' from 'decision' via substring match")
		}
	}
}

func TestSuggestTagsExactTokenMatch(t *testing.T) {
	tags := SuggestTags("bugfix", "ci pipeline fix", "the ci job was failing due to missing env")
	tagSet := make(map[string]bool)
	for _, tag := range tags {
		tagSet[tag] = true
	}
	if !tagSet["ci"] {
		t.Errorf("expected 'ci' tag when 'ci' appears as a whole word, got: %v", tags)
	}
}

func TestListTagsReturnsFrequency(t *testing.T) {
	s := newTestStore(t)
	sessListtags := newTestSession(t, s, "sess-listtags", "mnemo")

	add := func(title string, tags []string) {
		t.Helper()
		if _, err := s.AddObservation(context.Background(), AddObservationParams{
			SessionID: sessListtags,
			Type:      "decision",
			Title:     title,
			Content:   "content",
			Project:   "mnemo",
			Tags:      tags,
		}); err != nil {
			t.Fatalf("AddObservation: %v", err)
		}
	}

	add("obs 1", []string{"auth", "backend"})
	// "database" is an alias for "db"; the stored canonical tag is "db".
	add("obs 2", []string{"auth", "database"})
	add("obs 3", []string{"auth"})

	tags, err := s.ListTags(context.Background(), "mnemo")
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}

	byTag := make(map[string]TagInfo)
	for _, ti := range tags {
		byTag[ti.Tag] = ti
	}

	if byTag["auth"].Count != 3 {
		t.Errorf("expected auth count=3, got %d", byTag["auth"].Count)
	}
	if byTag["backend"].Count != 1 {
		t.Errorf("expected backend count=1, got %d", byTag["backend"].Count)
	}
	if byTag["db"].Count != 1 {
		t.Errorf("expected db count=1, got %d", byTag["db"].Count)
	}
	if tags[0].Tag != "auth" {
		t.Errorf("expected auth first by frequency, got %q", tags[0].Tag)
	}
	if byTag["auth"].LastUsedAt == "" {
		t.Error("expected non-empty last_used_at for auth")
	}
}

func TestListTagsFiltersByProject(t *testing.T) {
	s := newTestStore(t)
	sessLtProj := newTestSession(t, s, "sess-lt-proj", "proj-a")
	sessLtOther := newTestSession(t, s, "sess-lt-other", "proj-b")

	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessLtProj,
		Type:      "decision",
		Title:     "proj-a obs",
		Content:   "content",
		Project:   "proj-a",
		Tags:      []string{"exclusive-tag"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}
	if _, err := s.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessLtOther,
		Type:      "decision",
		Title:     "proj-b obs",
		Content:   "content",
		Project:   "proj-b",
		Tags:      []string{"other-tag"},
	}); err != nil {
		t.Fatalf("AddObservation: %v", err)
	}

	tags, err := s.ListTags(context.Background(), "proj-a")
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	for _, ti := range tags {
		if ti.Tag == "other-tag" {
			t.Errorf("ListTags(proj-a) returned tag from proj-b: %q", ti.Tag)
		}
	}
	found := false
	for _, ti := range tags {
		if ti.Tag == "exclusive-tag" {
			found = true
		}
	}
	if !found {
		t.Error("expected 'exclusive-tag' in ListTags(proj-a)")
	}
}
