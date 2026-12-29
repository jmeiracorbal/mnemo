package native

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-pi"
)

// Assert the exact validation error, not merely an error from a nil client.
func TestRejectsMalformedArgumentsBeforeDispatch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"mem_tag_stats", map[string]any{"limit": float64(1.5)}, "limit must be an integer"},
		{"mem_related_tags", map[string]any{"tag": "auth", "include_sessions": "false"}, "include_sessions must be a boolean"},
		{"mem_save_prompt", map[string]any{"content": false}, "content must be a string"},
		{"mem_session_summary", map[string]any{}, "content is required"},
		{"mem_capture_passive", map[string]any{"content": "valid", "source": nil}, "source must be a string"},
		{"unknown-tool", map[string]any{}, "unknown native Mnemo tool"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			_, err := Invoke(context.Background(), nil, "project-1", dir, "pi", "native-session", tc.tool, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q before dispatch, got %v", tc.want, err)
			}
		})
	}
}

func TestRejectsWorkspaceMismatchBeforeDispatch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"local"}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Invoke(context.Background(), nil, "foreign", dir, "pi", "native-session", "mem_search", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected workspace mismatch, got %v", err)
	}
}

func TestNativeSuggestionsDoNotExposePrivateText(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"project-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"type": "manual", "title": "Public note", "content": "ordinary prose"}
	invoke := func() (string, error) {
		return Invoke(context.Background(), nil, "project-1", dir, "pi", "native-session", "mem_suggest_topic_key", args)
	}
	want, err := invoke()
	if err != nil {
		t.Fatal(err)
	}
	args["content"] = "ordinary <private>panic postgres secret</private> prose"
	got, err := invoke()
	if err != nil || got != want {
		t.Fatalf("private input influenced suggestions: %q (%v)", got, err)
	}
	args["content"] = "<private>secret"
	got, err = invoke()
	if err == nil || !strings.Contains(err.Error(), "unresolved private markers") || got != "" {
		t.Fatal("ambiguous private text produced suggestions")
	}
}
