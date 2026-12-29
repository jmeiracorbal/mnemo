package domain

import "testing"

func TestSuggestTopicKeyNormalizesDeterministically(t *testing.T) {
	got := mustSuggest(t, "Architecture", "  Auth Model  ", "ignored").TopicKey
	if got != "architecture/auth-model" {
		t.Fatalf("expected architecture/auth-model, got %q", got)
	}

	fallback := mustSuggest(t, "bugfix", "", "Fix nil panic in auth middleware on empty token").TopicKey
	if fallback != "bug/fix-nil-panic-in-auth-middleware-on-empty" {
		t.Fatalf("unexpected fallback topic key: %q", fallback)
	}
}

func TestSuggestTopicKeyInfersFamilyFromTextWhenTypeIsGeneric(t *testing.T) {
	bug := mustSuggest(t, "manual", "", "Fix regression in auth login flow").TopicKey
	if bug != "bug/fix-regression-in-auth-login-flow" {
		t.Fatalf("expected bug family inference, got %q", bug)
	}

	arch := mustSuggest(t, "", "ADR: Split API gateway boundary", "").TopicKey
	if arch != "architecture/adr-split-api-gateway-boundary" {
		t.Fatalf("expected architecture family inference, got %q", arch)
	}
}

func TestSuggestTopicKeyEdgeCases(t *testing.T) {
	if got := mustSuggest(t, "decision", "decision", "").TopicKey; got != "decision/general" {
		t.Fatalf("expected decision/general, got %q", got)
	}
	if got := mustSuggest(t, "bugfix", "bug-auth-panic", "").TopicKey; got != "bug/auth-panic" {
		t.Fatalf("expected bug/auth-panic, got %q", got)
	}
}

func TestInferTopicFamily(t *testing.T) {
	cases := []struct {
		name    string
		typ     string
		title   string
		content string
		want    string
	}{
		{name: "type architecture", typ: "architecture", want: "architecture"},
		{name: "type bugfix", typ: "bugfix", want: "bug"},
		{name: "type decision", typ: "decision", want: "decision"},
		{name: "type pattern", typ: "pattern", want: "pattern"},
		{name: "type config", typ: "config", want: "config"},
		{name: "type discovery", typ: "discovery", want: "discovery"},
		{name: "type learning", typ: "learning", want: "learning"},
		{name: "type session summary", typ: "session_summary", want: "session"},
		{name: "text bug", title: "", content: "this caused a crash regression", want: "bug"},
		{name: "text architecture", title: "", content: "new boundary design", want: "architecture"},
		{name: "text decision", title: "", content: "we chose this tradeoff", want: "decision"},
		{name: "text pattern", title: "", content: "naming convention for handlers", want: "pattern"},
		{name: "text config", title: "", content: "docker env setup", want: "config"},
		{name: "text discovery", title: "", content: "root cause found", want: "discovery"},
		{name: "text learning", title: "", content: "key learning from this issue", want: "learning"},
		{name: "fallback type", typ: "Custom Type", want: "custom-type"},
		{name: "default topic", typ: "manual", title: "", content: "", want: "topic"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inferTopicFamily(tc.typ, tc.title, tc.content)
			if got != tc.want {
				t.Fatalf("inferTopicFamily(%q,%q,%q): expected %q, got %q", tc.typ, tc.title, tc.content, tc.want, got)
			}
		})
	}
}

func mustSuggest(t *testing.T, typ, title, content string) Suggestions {
	t.Helper()
	got, err := Suggest(typ, title, content)
	if err != nil {
		t.Fatal(err)
	}
	return got
}
