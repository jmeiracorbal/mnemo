package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestPromptProjectNullScan(t *testing.T) {
	s := newTestStore(t)

	s1, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s1", 0)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// Manually insert a prompt with NULL project to simulate legacy data or external changes
	_, err = s.db.Exec(
		"INSERT INTO user_prompts (session_id, content) VALUES (?, ?)",
		s1, "prompt with null project",
	)
	if err != nil {
		t.Fatalf("manual insert: %v", err)
	}

	// 1. Test RecentPrompts
	prompts, err := s.RecentPrompts(context.Background(), "", 10)
	if err != nil {
		t.Fatalf("RecentPrompts failed with null project: %v", err)
	}
	if len(prompts) != 1 || prompts[0].Project != "mnemo" {
		t.Errorf("expected derived session project, got %q", prompts[0].Project)
	}

	// 2. Test SearchPrompts
	searchResult, err := s.SearchPrompts(context.Background(), "null", "", 10)
	if err != nil {
		t.Fatalf("SearchPrompts failed with null project: %v", err)
	}
	if len(searchResult) != 1 || searchResult[0].Project != "mnemo" {
		t.Errorf("expected derived session project in search, got %q", searchResult[0].Project)
	}

	// 3. Test Export
	data, err := s.Export(context.Background())
	if err != nil {
		t.Fatalf("Export failed with null project: %v", err)
	}
	found := false
	for _, p := range data.Prompts {
		if p.Content == "prompt with null project" {
			found = true
			if p.Project != "mnemo" {
				t.Errorf("expected derived session project in export, got %q", p.Project)
			}
		}
	}
	if !found {
		t.Error("exported prompts missing the test prompt")
	}
}

func TestPromptUsesSharedCapturePolicy(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := newTestSession(t, s, "prompt-capture", "mnemo")
	s.cfg.MaxObservationLength = 12

	raw := "<PRIVATE>HIDDEN_PROMPT</private>x" + strings.Repeat("é", 10)
	want := "[REDACTED]x... [truncated]"
	id, err := s.AddObservation(ctx, AddObservationParams{
		SessionID: sessionID, Project: "mnemo", Type: "note",
		Title: "capture", Content: raw,
	})
	if err != nil {
		t.Fatal(err)
	}
	obs, err := s.GetObservation(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPrompt(ctx, AddPromptParams{SessionID: sessionID, Project: "mnemo", Content: raw}); err != nil {
		t.Fatal(err)
	}
	prompts, err := s.RecentPrompts(ctx, "mnemo", 10)
	if err != nil || len(prompts) != 1 {
		t.Fatalf("read captured prompt: %d (%v)", len(prompts), err)
	}
	if prompts[0].Content != obs.Content || prompts[0].Content != want || !utf8.ValidString(prompts[0].Content) {
		t.Fatalf("prompt and observation capture diverged: %q, %q", prompts[0].Content, obs.Content)
	}
	for _, content := range []string{
		"<private>HIDDEN_UNCLOSED",
		"<private>outer<private>inner</private>tail</private>",
	} {
		_, err := s.AddPrompt(ctx, AddPromptParams{SessionID: sessionID, Project: "mnemo", Content: content})
		var coded *protocol.Error
		if !errors.As(err, &coded) || coded.Code != protocol.CodePrivacyRestricted {
			t.Fatalf("expected private content rejection, got %v", err)
		}
	}
	prompts, err = s.RecentPrompts(ctx, "mnemo", 10)
	if err != nil || len(prompts) != 1 {
		t.Fatalf("rejected prompts changed persisted state: %d (%v)", len(prompts), err)
	}
}
