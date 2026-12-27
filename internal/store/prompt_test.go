package store

import "context"
import "testing"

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
