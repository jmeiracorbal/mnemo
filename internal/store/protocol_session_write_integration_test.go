package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-pi"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/native"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// Exercise the native adapter through the real public client, durable
// controller and SQLite. No agent selects or resolves a stored session ID.
func TestNativeSessionWriteCommitsAllMemoryTools(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const project = "native-project"
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, ".mnemo"), []byte(`{"id":"native-project"}`), 0600); err != nil {
		t.Fatal(err)
	}
	invoke := func(tool string, args map[string]any) (string, error) {
		return native.Invoke(ctx, api, project, directory, "pi", "native-session", tool, args)
	}
	_, err := invoke("mem_save_prompt", map[string]any{"content": "<private>unclosed"})
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Code != protocol.CodePrivacyRestricted {
		t.Fatalf("invalid initial native write = %v", err)
	}
	stats, err := api.Stats(ctx)
	if err != nil || stats.TotalSessions != 0 || stats.TotalPrompts != 0 {
		t.Fatalf("failed native write left state: %+v (%v)", stats, err)
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"mem_save", map[string]any{"title": "Decision", "type": "decision", "content": "Preserve atomic command boundaries"}},
		{"mem_save_prompt", map[string]any{"content": "Use a single durable mutation"}},
		{"mem_session_summary", map[string]any{"content": "Completed native session memory integration"}},
		{"mem_capture_passive", map[string]any{"content": "## Key Learnings:\n\n1. JWT refresh tokens need atomic rotation to prevent race conditions\n"}},
	} {
		if _, err := invoke(tc.tool, tc.args); err != nil {
			t.Fatalf("%s: %v", tc.tool, err)
		}
	}
	stats, err = api.Stats(ctx)
	if err != nil || stats.TotalSessions != 1 || stats.TotalObservations != 3 || stats.TotalPrompts != 1 {
		t.Fatalf("native write totals = %+v (%v)", stats, err)
	}
	prompts, err := memory.RecentPrompts(ctx, project, 10)
	if err != nil || len(prompts) != 1 {
		t.Fatalf("native prompt = %+v (%v)", prompts, err)
	}
	observations, err := api.ListObservations(ctx, protocol.ObservationListInput{ProjectID: project, Limit: 10})
	if err != nil || len(observations.Observations) != 3 {
		t.Fatalf("native observations = %+v (%v)", observations, err)
	}
	for _, obs := range observations.Observations {
		if obs.SessionID != prompts[0].SessionID {
			t.Fatalf("native tool changed session attribution: %+v", obs)
		}
	}
}
