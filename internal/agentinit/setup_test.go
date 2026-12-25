package agentinit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigSnippetsForCodex(t *testing.T) {
	snippets, err := ConfigSnippets("/home/test", "/bin/mnemo", "codex")
	if err != nil {
		t.Fatalf("config snippets: %v", err)
	}
	if len(snippets) != 2 {
		t.Fatalf("snippets = %d, want 2", len(snippets))
	}
	if snippets[0].Path != "/home/test/.codex/config.toml" || !strings.Contains(snippets[0].Content, "[mcp_servers.mnemo]") || !strings.Contains(snippets[0].Content, `command = "/bin/mnemo"`) {
		t.Fatalf("unexpected mcp snippet: %+v", snippets[0])
	}
	if snippets[1].Path != "/home/test/.codex/hooks.json" || !strings.Contains(snippets[1].Content, "/home/test/.codex/hooks/session-start.sh") {
		t.Fatalf("unexpected hooks snippet: %+v", snippets[1])
	}
}

func TestConfigSnippetsForAll(t *testing.T) {
	var snippets []ConfigSnippet
	for _, agent := range SupportedAgents {
		agentSnippets, err := ConfigSnippets("/home/test", "mnemo", agent)
		if err != nil {
			t.Fatalf("config snippets for %s: %v", agent, err)
		}
		snippets = append(snippets, agentSnippets...)
	}
	if len(snippets) != 6 {
		t.Fatalf("snippets = %d, want 6", len(snippets))
	}
}

func TestConfigSnippetsIncludeAgentProvenanceEnvironment(t *testing.T) {
	for _, agent := range SupportedAgents {
		if agent == AgentPi {
			continue // Pi uses its native extension, not static MCP configuration.
		}
		snippets, err := ConfigSnippets("/home/test", "/bin/mnemo", agent)
		if err != nil {
			t.Fatalf("config snippets for %s: %v", agent, err)
		}
		var mcpSnippet *ConfigSnippet
		for i := range snippets {
			if strings.Contains(snippets[i].Content, "mcp") && strings.Contains(snippets[i].Content, "mnemo") {
				mcpSnippet = &snippets[i]
				break
			}
		}
		if mcpSnippet == nil {
			t.Fatalf("%s: missing MCP snippet", agent)
		}
		if !strings.Contains(mcpSnippet.Content, "MNEMO_AGENT") || !strings.Contains(mcpSnippet.Content, agent) {
			t.Fatalf("%s: MCP snippet missing agent provenance env:\n%s", agent, mcpSnippet.Content)
		}
	}
}

func TestOpenCodeConfigUsesFlatMCPShapeAndMigratesLegacyEntry(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, ".config", "opencode", "opencode.json")
	writeTestFile(t, configPath, `{
  "mcp": {
    "servers": {
      "mnemo": {"type": "local", "command": ["/old/mnemo", "mcp"]}
    },
    "other": {"type": "local", "command": ["/bin/other"]}
  }
}`)

	if _, err := Refresh(home, "/bin/mnemo", "opencode"); err != nil {
		t.Fatalf("refresh opencode: %v", err)
	}

	var config map[string]any
	content := readTestFile(t, configPath)
	if err := json.Unmarshal([]byte(content), &config); err != nil {
		t.Fatalf("parse refreshed config: %v", err)
	}
	mcp := config["mcp"].(map[string]any)
	if _, found := mcp["servers"]; found {
		t.Fatalf("legacy mcp.servers entry was not removed:\n%s", content)
	}
	server, found := mcp["mnemo"].(map[string]any)
	if !found {
		t.Fatalf("OpenCode flat mcp.mnemo entry missing:\n%s", content)
	}
	if !jsonPathEquals(server, "opencode", "environment", "MNEMO_AGENT") {
		t.Fatalf("OpenCode MCP config missing provenance environment:\n%s", content)
	}
	if _, found := mcp["other"]; !found {
		t.Fatalf("unrelated OpenCode MCP config was not preserved:\n%s", content)
	}
	if check := CheckMCP(home, "opencode"); check.Status != "ok" {
		t.Fatalf("OpenCode MCP check = %+v, want ok", check)
	}
}

func TestPiRefreshRemovesLegacyMCPServerAndInstallsNativeExtension(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, ".pi", "agent", "mcp.json")
	writeTestFile(t, configPath, `{
  "mcpServers": {
    "other": {"command": "/bin/other"}
  }
}`)

	if _, err := Refresh(home, "/bin/mnemo", "pi"); err != nil {
		t.Fatalf("refresh pi: %v", err)
	}

	content := readTestFile(t, configPath)
	if strings.Contains(content, `"mnemo"`) || !strings.Contains(content, `"other"`) {
		t.Fatalf("unrelated Pi MCP config was not preserved:\n%s", content)
	}
	extension := readTestFile(t, filepath.Join(home, ".pi", "agent", "extensions", "mnemo.ts"))
	if !strings.Contains(extension, "pi.registerTool") || !strings.Contains(extension, "events\", \"invoke") {
		t.Fatalf("Pi native extension does not own mnemo tools:\n%s", extension)
	}
}

func TestConfigSnippetsRejectsUnsupportedAgent(t *testing.T) {
	_, err := ConfigSnippets("/home/test", "mnemo", "future-agent")
	if err == nil || !strings.Contains(err.Error(), `unsupported agent "future-agent"`) {
		t.Fatalf("error = %v, want unsupported agent", err)
	}
}

func TestRefreshWritesCodexFiles(t *testing.T) {
	home := t.TempDir()
	updated, err := Refresh(home, "/bin/mnemo", "codex")
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if len(updated) != 8 {
		t.Fatalf("updated paths = %d, want 8 (%v)", len(updated), updated)
	}

	config := readTestFile(t, filepath.Join(home, ".codex", "config.toml"))
	if !strings.Contains(config, `[mcp_servers.mnemo]`) || !strings.Contains(config, `command = "/bin/mnemo"`) {
		t.Fatalf("unexpected codex config:\n%s", config)
	}
	if !strings.Contains(config, "experimental_compact_prompt_file") {
		t.Fatalf("codex config missing compact prompt file:\n%s", config)
	}
	compactIdx := strings.Index(config, "experimental_compact_prompt_file")
	mcpIdx := strings.Index(config, "[mcp_servers.mnemo]")
	if compactIdx < 0 || mcpIdx < 0 || compactIdx > mcpIdx {
		t.Fatalf("codex compact prompt must be top-level before MCP tables:\n%s", config)
	}
	assertExecutable(t, filepath.Join(home, ".codex", "hooks", "session-start.sh"))
}

func TestRefreshMigratesCodexLegacyHookFeatureFlag(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeTestFile(t, configPath, `[features]
codex_hooks = true
other = false

[mcp_servers.other]
command = "other"
`)

	if _, err := Refresh(home, "/bin/mnemo", "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}

	content := readTestFile(t, configPath)
	if strings.Contains(content, "codex_hooks") {
		t.Fatalf("legacy codex_hooks flag was not removed:\n%s", content)
	}
	if !strings.Contains(content, "[features]") || !strings.Contains(content, "hooks = true") || !strings.Contains(content, "other = false") {
		t.Fatalf("features table was not migrated correctly:\n%s", content)
	}
	if !strings.Contains(content, "[mcp_servers.other]") {
		t.Fatalf("unrelated Codex config was not preserved:\n%s", content)
	}
}

func TestRefreshPreservesExistingCodexHooksFeatureFlag(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeTestFile(t, configPath, `[features]
hooks = false
codex_hooks = true
`)

	if _, err := Refresh(home, "/bin/mnemo", "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}

	content := readTestFile(t, configPath)
	if strings.Contains(content, "codex_hooks") {
		t.Fatalf("legacy codex_hooks flag was not removed:\n%s", content)
	}
	if !strings.Contains(content, "hooks = false") {
		t.Fatalf("existing hooks flag was not preserved:\n%s", content)
	}
	if strings.Contains(content, "hooks = true") {
		t.Fatalf("legacy codex_hooks value overwrote existing hooks flag:\n%s", content)
	}
}

func TestCodexCheckRuntimeWarnsWhenMnemoHooksNeedReview(t *testing.T) {
	home := t.TempDir()
	if _, err := Refresh(home, "/bin/mnemo", "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}

	check := codexCheckRuntime(home)
	if check.Status != "review" || !strings.Contains(check.Message, "need review") {
		t.Fatalf("runtime check = %+v, want hook review warning", check)
	}
	if !strings.Contains(check.Details["missing_trust"], "SessionStart") || !strings.Contains(check.Details["missing_trust"], "Stop") {
		t.Fatalf("missing_trust details = %q, want SessionStart and Stop", check.Details["missing_trust"])
	}
}

func TestCodexCheckRuntimeAcceptsTrustedMnemoHooks(t *testing.T) {
	home := t.TempDir()
	if _, err := Refresh(home, "/bin/mnemo", "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}
	appendCodexMnemoHookTrust(t, home)

	check := codexCheckRuntime(home)
	if check.Status != "ok" {
		t.Fatalf("runtime check = %+v, want ok", check)
	}
}

func TestCodexCheckRuntimeIgnoresCommentedTrustSections(t *testing.T) {
	home := t.TempDir()
	if _, err := Refresh(home, "/bin/mnemo", "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}
	configPath := filepath.Join(home, ".codex", "config.toml")
	hooksPath := filepath.Join(home, ".codex", "hooks.json")
	content := readTestFile(t, configPath)
	content += fmt.Sprintf(`
# %s
trusted_hash = "sha256:test-session-start"

# %s
trusted_hash = "sha256:test-stop"
`, codexHookTrustSection(codexHookTrustIdentity(hooksPath, "SessionStart", 0, 0)), codexHookTrustSection(codexHookTrustIdentity(hooksPath, "Stop", 0, 0)))
	writeTestFile(t, configPath, content)

	check := codexCheckRuntime(home)
	if check.Status != "review" || !strings.Contains(check.Message, "need review") {
		t.Fatalf("runtime check = %+v, want hook review warning", check)
	}
}

func TestCheckMCPWarnsWhenJSONAgentToolInvocationMissing(t *testing.T) {
	for _, tc := range []struct {
		agent      string
		configPath string
		content    string
	}{
		{
			agent:      "claudecode",
			configPath: ".claude.json",
			content:    `{"mcpServers":{"mnemo":{"command":"mnemo","args":["not-mcp"],"env":{"MNEMO_AGENT":"claudecode"}}}}`,
		},
		{
			agent:      "cursor",
			configPath: filepath.Join(".cursor", "mcp.json"),
			content:    `{"mcpServers":{"mnemo":{"command":"mnemo","args":["not-mcp"],"env":{"MNEMO_AGENT":"cursor"}}}}`,
		},
		{
			agent:      "opencode",
			configPath: filepath.Join(".config", "opencode", "opencode.json"),
			content:    `{"mcp":{"mnemo":{"command":["mnemo","not-mcp"],"environment":{"MNEMO_AGENT":"opencode"}}}}`,
		},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			home := t.TempDir()
			writeTestFile(t, filepath.Join(home, tc.configPath), tc.content)

			check := CheckMCP(home, tc.agent)
			if check.Status != "warning" || !strings.Contains(check.Message, "agent tool invocation") {
				t.Fatalf("MCP check = %+v, want missing invocation warning", check)
			}
		})
	}
}

func TestCodexCheckMCPWarnsWhenAgentToolInvocationMissing(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeTestFile(t, configPath, `[mcp_servers.mnemo]
command = "/bin/mnemo"
args = ["not-mcp"]

[mcp_servers.mnemo.env]
MNEMO_AGENT = "codex"
`)

	check := CheckMCP(home, "codex")
	if check.Status != "warning" || !strings.Contains(check.Message, "agent tool invocation") {
		t.Fatalf("MCP check = %+v, want missing invocation warning", check)
	}
}

func TestCursorCheckRuntimeValidatesHookCommands(t *testing.T) {
	for _, tc := range []struct {
		agent     string
		hooksPath string
	}{
		{
			agent:     "cursor",
			hooksPath: filepath.Join(".cursor", "hooks.json"),
		},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			home := t.TempDir()
			if _, err := Refresh(home, "/bin/mnemo", tc.agent); err != nil {
				t.Fatalf("refresh %s: %v", tc.agent, err)
			}
			writeTestFile(t, filepath.Join(home, tc.hooksPath), `{"hooks":{}}`)

			check := CheckRuntime(home, tc.agent)
			if check.Status != "warning" || !strings.Contains(check.Message, "missing mnemo hook commands") {
				t.Fatalf("runtime check = %+v, want missing hook command warning", check)
			}
			if check.Details["missing_hooks"] == "" {
				t.Fatalf("runtime check missing hook details: %+v", check)
			}
		})
	}
}

func TestCursorRefreshRemovesObsoleteSessionProtocol(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".cursor", "hooks", "session-start-protocol.md")
	if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "obsolete session instructions")
	if check := CheckRuntime(home, "cursor"); check.Status != "warning" {
		t.Fatalf("obsolete protocol not detected: %+v", check)
	}
	if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("obsolete protocol remains: %v", err)
	}
	if check := CheckRuntime(home, "cursor"); check.Status != "ok" {
		t.Fatalf("runtime after refresh: %+v", check)
	}
	if check := CheckMCP(home, "cursor"); check.Status != "ok" {
		t.Fatalf("Cursor MCP check: %+v", check)
	}
}

func TestCursorHooksSignSessionToolCalls(t *testing.T) {
	home := t.TempDir()
	if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".cursor", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Hooks map[string][]map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	entries := config.Hooks["preToolUse"]
	if len(entries) != 1 {
		t.Fatalf("preToolUse hooks = %d, want 1", len(entries))
	}
	hook := filepath.Join(home, ".cursor", "hooks", "pre-tool-use.sh")
	if entries[0]["command"] != hook || entries[0]["matcher"] != cursorCredentialTools || entries[0]["failClosed"] != true {
		t.Fatalf("unexpected preToolUse hook: %+v", entries[0])
	}
	if info, err := os.Stat(hook); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("hook script not installed executable: %v %v", info, err)
	}
	// A second refresh must not duplicate the hook.
	if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(home, ".cursor", "hooks.json"))
	if got := strings.Count(string(data), "pre-tool-use.sh"); got != 1 {
		t.Fatalf("pre-tool-use.sh registered %d times", got)
	}
	// Removing the script must be reported.
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if check := CheckRuntime(home, "cursor"); check.Status == "ok" {
		t.Fatalf("missing preToolUse script not detected: %+v", check)
	}
}

func TestRemoveCodexMCPConfigRemovesNestedTables(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeTestFile(t, configPath, `[mcp_servers.mnemo]
command = "/bin/mnemo"

[mcp_servers.mnemo.env]
STALE = "yes"

[mcp_servers.other]
command = "other"
`)

	changed, err := removeCodexMCPConfig(configPath)
	if err != nil {
		t.Fatalf("remove codex MCP config: %v", err)
	}
	if !changed {
		t.Fatal("remove codex MCP config did not report a change")
	}

	content := readTestFile(t, configPath)
	if strings.Contains(content, `[mcp_servers.mnemo]`) || strings.Contains(content, `[mcp_servers.mnemo.env]`) || strings.Contains(content, "STALE") {
		t.Fatalf("mnemo table was not fully removed:\n%s", content)
	}
	if !strings.Contains(content, `[mcp_servers.other]`) {
		t.Fatalf("unrelated table was not preserved:\n%s", content)
	}
}

func TestRemoveRuntimePreservesRemovedPathsOnError(t *testing.T) {
	home := t.TempDir()
	firstPath := filepath.Join(home, ".codex", "hooks", "session-start.sh")
	secondPath := filepath.Join(home, ".codex", "hooks", "stop.sh")
	writeTestFile(t, firstPath, "#!/bin/sh\n")
	if err := os.MkdirAll(filepath.Join(secondPath, "child"), 0755); err != nil {
		t.Fatalf("mkdir fixture: %v", err)
	}

	removed, err := removeRuntime(home, "codex")
	if err == nil {
		t.Fatal("remove runtime unexpectedly succeeded")
	}
	if len(removed) != 1 || removed[0] != firstPath {
		t.Fatalf("removed = %v, want [%s]", removed, firstPath)
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Fatalf("%s exists or stat failed: %v", firstPath, err)
	}
	if _, statErr := os.Stat(secondPath); statErr != nil {
		t.Fatalf("second path should remain after failed removal: %v", statErr)
	}
}

func TestLabelAndDetected(t *testing.T) {
	home := t.TempDir()
	if Label("claudecode") != "Claude" || Label("opencode") != "OpenCode" || Label("cursor") != "Cursor" {
		t.Fatalf("unexpected labels: %q %q %q", Label("claudecode"), Label("opencode"), Label("cursor"))
	}
	if Detected(home, "cursor") {
		t.Fatal("cursor should not be detected in empty home")
	}
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0755); err != nil {
		t.Fatal(err)
	}
	if !Detected(home, "cursor") {
		t.Fatal("cursor should be detected after creating ~/.cursor")
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func assertExecutable(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if info.Mode()&0111 == 0 {
		t.Fatalf("%s is not executable: %v", path, info.Mode())
	}
}

func appendCodexMnemoHookTrust(t *testing.T, home string) {
	t.Helper()
	configPath := filepath.Join(home, ".codex", "config.toml")
	hooksPath := filepath.Join(home, ".codex", "hooks.json")
	trust := fmt.Sprintf(`
%s
trusted_hash = "sha256:test-session-start"

%s
trusted_hash = "sha256:test-stop"
`, codexHookTrustSection(codexHookTrustIdentity(hooksPath, "SessionStart", 0, 0)), codexHookTrustSection(codexHookTrustIdentity(hooksPath, "Stop", 0, 0)))
	f, err := os.OpenFile(configPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open config for append: %v", err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close config: %v", err)
		}
	}()
	if _, err := f.WriteString(trust); err != nil {
		t.Fatalf("append hook trust: %v", err)
	}
}

func TestPiLifecycleExtensionPublishesNativeSessionEvents(t *testing.T) {
	home := t.TempDir()
	if _, err := Refresh(home, "/bin/mnemo", "pi"); err != nil {
		t.Fatalf("refresh pi: %v", err)
	}
	content := readTestFile(t, filepath.Join(home, ".pi", "agent", "extensions", "mnemo.ts"))
	for _, want := range []string{"ctx.sessionManager.getSessionId()", "loadPiEventMap", "pi.on", "pi.registerTool", "events", "invoke", "native-id"} {
		if !strings.Contains(content, want) {
			t.Fatalf("Pi extension missing %q:\n%s", want, content)
		}
	}
}

func TestCursorRefreshProvisionsAndRepairsTheRequestKey(t *testing.T) {
	home := t.TempDir()
	keyPath := filepath.Join(home, ".mnemo", "request-auth.key")
	if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(keyPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key not provisioned privately: %v %v", info, err)
	}
	first, _ := os.ReadFile(keyPath)
	if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(keyPath); string(again) != string(first) {
		t.Fatal("refresh must not rotate the key")
	}
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if check := CheckRuntime(home, "cursor"); check.Status != "error" {
		t.Fatalf("missing key not reported: %+v", check)
	}
	if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
		t.Fatal(err)
	}
	if check := CheckRuntime(home, "cursor"); check.Status != "ok" {
		t.Fatalf("refresh did not repair the key: %+v", check)
	}
}

func TestCursorCheckRejectsWeakenedCredentialHook(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"matcher":  func(e map[string]any) { e["matcher"] = ".*" },
		"failOpen": func(e map[string]any) { e["failClosed"] = false },
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			if _, err := Refresh(home, "/bin/mnemo", "cursor"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, ".cursor", "hooks.json")
			data, _ := os.ReadFile(path)
			var root map[string]any
			if err := json.Unmarshal(data, &root); err != nil {
				t.Fatal(err)
			}
			entry := root["hooks"].(map[string]any)["preToolUse"].([]any)[0].(map[string]any)
			mutate(entry)
			out, _ := json.Marshal(root)
			if err := os.WriteFile(path, out, 0o600); err != nil {
				t.Fatal(err)
			}
			if check := CheckRuntime(home, "cursor"); check.Status != "error" {
				t.Fatalf("weakened hook not reported: %+v", check)
			}
		})
	}
}
