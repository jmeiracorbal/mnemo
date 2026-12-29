package domain

import "testing"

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
		tags := mustSuggest(t, tc.typ, tc.title, tc.content).Tags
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
	tags := mustSuggest(t, "", "some observation", "general content without matching keywords").Tags
	for _, tag := range tags {
		if IsBlockedTag(tag) {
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
		got := NormalizeTag(tc.input)
		if got != tc.want {
			t.Errorf("NormalizeTag(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestSuggestTagsNoSubstringMatch(t *testing.T) {
	// "decision" as type should not suggest "ci" (substring of "decision")
	tags := mustSuggest(t, "decision", "some decision about architecture", "we decided to use X").Tags
	for _, tag := range tags {
		if tag == "ci" {
			t.Errorf("SuggestTags incorrectly suggested 'ci' from 'decision' via substring match")
		}
	}
}

func TestSuggestTagsExactTokenMatch(t *testing.T) {
	tags := mustSuggest(t, "bugfix", "ci pipeline fix", "the ci job was failing due to missing env").Tags
	tagSet := make(map[string]bool)
	for _, tag := range tags {
		tagSet[tag] = true
	}
	if !tagSet["ci"] {
		t.Errorf("expected 'ci' tag when 'ci' appears as a whole word, got: %v", tags)
	}
}
