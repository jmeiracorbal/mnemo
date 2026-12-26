package agentinit_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	_ "github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents/mnemo-cursor"
	"github.com/jmeiracorbal/mnemo/v2/internal/agentinit"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/mcp"
	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
)

// The hook only signs the calls its matcher selects, and the MCP server only
// accepts a native identity from a credential. Both lists must be the same.
func TestCursorHookMatcherCoversExactlyTheCredentialTools(t *testing.T) {
	home := t.TempDir()
	if _, err := agentinit.Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".cursor", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &config); err != nil || len(config.Hooks["preToolUse"]) != 1 {
		t.Fatalf("preToolUse hook not registered: %v", err)
	}
	matcher := regexp.MustCompile(config.Hooks["preToolUse"][0].Matcher)

	dataDir := t.TempDir()
	if _, err := requestauth.EnsureKey(dataDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MNEMO_AGENT", "cursor")
	srv, _, err := mcp.NewServerWithRuntime(nil, "test", nil, mcp.WithRequestAuth(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	signed := 0
	for name, registered := range srv.ListTools() {
		raw, _ := json.Marshal(registered.Tool)
		var schema struct {
			InputSchema struct{ Properties map[string]any }
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		_, declares := schema.InputSchema.Properties["_mnemo_credential"]
		if got := matcher.MatchString("MCP:" + name); got != declares {
			t.Errorf("%s: hook signs=%v, tool declares credential=%v", name, got, declares)
		}
		if declares {
			signed++
		}
	}
	if signed != 4 {
		t.Fatalf("expected the four session-associated tools, found %d", signed)
	}
}
