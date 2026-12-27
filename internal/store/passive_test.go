package store

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExtractLearningsNumberedList(t *testing.T) {
	text := `Some preamble text here.

## Key Learnings:

1. bcrypt cost=12 is the right balance for our server performance
2. JWT refresh tokens need atomic rotation to prevent race conditions
3. Always validate the audience claim in JWT tokens before trusting them

## Next Steps
- something else
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 3 {
		t.Fatalf("expected 3 learnings, got %d: %v", len(learnings), learnings)
	}
	if !strings.Contains(learnings[0], "bcrypt") {
		t.Fatalf("expected first learning about bcrypt, got %q", learnings[0])
	}
}

func TestExtractLearningsSpanishHeader(t *testing.T) {
	text := `## Aprendizajes Clave:

1. El costo de bcrypt=12 es el balance correcto para nuestro servidor
2. Los refresh tokens de JWT necesitan rotacion atomica
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 2 {
		t.Fatalf("expected 2 learnings, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsBulletList(t *testing.T) {
	text := `### Learnings:

- bcrypt cost=12 is the right balance for our server performance
- JWT refresh tokens need atomic rotation to prevent race conditions
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 2 {
		t.Fatalf("expected 2 learnings, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsIgnoresShortItems(t *testing.T) {
	text := `## Key Learnings:

1. too short
2. bcrypt cost=12 is the right balance for our server performance
3. also short
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 1 {
		t.Fatalf("expected 1 learning (short ones filtered), got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsNoSection(t *testing.T) {
	text := `This is just regular text without any learning section headers.
It has multiple lines but no ## Key Learnings or similar.
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 0 {
		t.Fatalf("expected 0 learnings, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsSectionPresentButNoValidItems(t *testing.T) {
	text := `## Key Learnings:

1. short
2. tiny
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 0 {
		t.Fatalf("expected 0 learnings when section has no valid items, got %d: %v", len(learnings), learnings)
	}
}

func TestExtractLearningsUsesLastSection(t *testing.T) {
	text := `## Key Learnings:

1. This is from the first section and should be ignored

Some other text here.

## Key Learnings:

1. This is from the last section and should be captured as the real one
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 1 {
		t.Fatalf("expected 1 learning from last section, got %d: %v", len(learnings), learnings)
	}
	if !strings.Contains(learnings[0], "last section") {
		t.Fatalf("expected learning from last section, got %q", learnings[0])
	}
}

func TestExtractLearningsDoesNotReuseEarlierSections(t *testing.T) {
	text := `## Key Learnings:

1. This is long enough and should be captured from the previous section

## Key Learnings:

1. short
2. tiny
`
	learnings := ExtractLearnings(text)
	if len(learnings) != 0 {
		t.Fatalf("older learning section was reused: %v", learnings)
	}
}

func TestExtractLearningsCleansMarkdown(t *testing.T) {
	text := "## Key Learnings:\n\n1. **Use** `context.Context` in *all* handlers to support cancellation correctly\n"
	learnings := ExtractLearnings(text)
	if len(learnings) != 1 {
		t.Fatalf("expected 1 learning, got %d: %v", len(learnings), learnings)
	}
	if strings.Contains(learnings[0], "**") || strings.Contains(learnings[0], "`") || strings.Contains(learnings[0], "*") {
		t.Fatalf("expected markdown to be stripped, got %q", learnings[0])
	}
}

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
	rows, err := s.SessionObservations(ctx, session, 10)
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

func TestExtractLearningsMixedListSyntax(t *testing.T) {
	text := "## Key Learnings\n1. Numbered items must remain valid in mixed lists\n- Bulleted items must also remain valid in mixed lists\n"
	if got := ExtractLearnings(text); len(got) != 2 {
		t.Fatalf("mixed list extraction: %v", got)
	}
}
