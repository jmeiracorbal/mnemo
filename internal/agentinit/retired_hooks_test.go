package agentinit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Historical asset bytes, used only to exercise removal of real installations.
const retiredStopHookContent = "#!/bin/bash\n# mnemo session lifecycle is owned by the MCP stdio connection.\nexit 0\n"

func TestRetireStopHooks(t *testing.T) {
	for _, agent := range []string{"codex", "cursor"} {
		for _, action := range []string{"refresh", "uninstall"} {
			t.Run(agent+"/"+action, func(t *testing.T) {
				home := t.TempDir()
				if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(home, "."+agent)
				hooksPath := filepath.Join(dir, "hooks.json")
				stopPath := filepath.Join(dir, "hooks", "stop.sh")
				if _, err := os.Lstat(stopPath); !os.IsNotExist(err) {
					t.Fatalf("fresh setup installed retired hook: %v", err)
				}
				var root map[string]any
				if err := json.Unmarshal([]byte(readTestFile(t, hooksPath)), &root); err != nil {
					t.Fatal(err)
				}
				hooks := root["hooks"].(map[string]any)
				event := "stop"
				if agent == "codex" {
					event = "Stop"
				}
				if _, exists := hooks[event]; exists {
					t.Fatal("fresh setup registered retired hook")
				}

				userPath := filepath.Join(dir, "hooks", "personal-stop.sh")
				user := map[string]any{"command": userPath, "timeout": 17}
				managed := map[string]any{"command": stopPath}
				after := map[string]any{"command": "/bin/after"}
				var want []any
				if agent == "codex" {
					group := func(matcher string, entries ...any) map[string]any {
						return map[string]any{"matcher": matcher, "hooks": entries}
					}
					before := group("before", user)
					hooks[event] = []any{
						before,
						group("mixed", user, managed, after),
						group("removed", managed),
						group("shifted", after),
					}
					want = []any{before, group("mixed", user, after), group("shifted", after)}
					// Keep unrelated trust and the positions before a removal;
					// clear both the removed and the shifted positions.
					configPath := filepath.Join(dir, "config.toml")
					config := readTestFile(t, configPath)
					for _, pos := range [][2]int{{0, 0}, {1, 0}, {1, 1}, {1, 2}, {2, 0}, {3, 0}} {
						identity := codexHookTrustIdentity(hooksPath, event, pos[0], pos[1])
						config += fmt.Sprintf("\n%s\ntrusted_hash = %q\n", codexHookTrustSection(identity), fmt.Sprintf("sha256:stop-%d-%d", pos[0], pos[1]))
					}
					config += "\n[personal] # preserve this table\nvalue = \"kept\"\n"
					writeTestFile(t, configPath, config)
				} else {
					hooks[event] = []any{user, managed, after}
					want = []any{user, after}
				}
				root["custom"] = "preserved"
				writeTestFile(t, hooksPath, prettyJSON(root))
				writeTestFile(t, stopPath, retiredStopHookContent)
				if check := CheckRuntime(home, agent); check.Status != "warning" || !strings.Contains(check.Message, "obsolete") {
					t.Fatalf("retired file not detected: %+v", check)
				}
				if err := os.Remove(stopPath); err != nil {
					t.Fatal(err)
				}
				if check := CheckRuntime(home, agent); check.Status != "warning" || !strings.Contains(check.Message, "obsolete") {
					t.Fatalf("retired registration not detected without file: %+v", check)
				}
				writeTestFile(t, stopPath, retiredStopHookContent)
				if action == "refresh" {
					if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
						t.Fatal(err)
					}
				} else if _, err := Uninstall(home, agent); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(stopPath); !os.IsNotExist(err) {
					t.Fatalf("retired script remains: %v", err)
				}
				if err := json.Unmarshal([]byte(readTestFile(t, hooksPath)), &root); err != nil {
					t.Fatal(err)
				}
				got := root["hooks"].(map[string]any)[event]
				if prettyJSON(got) != prettyJSON(want) || root["custom"] != "preserved" {
					t.Fatalf("unrelated hooks or settings changed: got %s want %s", prettyJSON(got), prettyJSON(want))
				}
				if agent == "codex" {
					config := readTestFile(t, filepath.Join(dir, "config.toml"))
					for _, value := range []string{"sha256:stop-0-0", "sha256:stop-1-0", "[personal] # preserve this table", "value = \"kept\""} {
						if !strings.Contains(config, value) {
							t.Fatalf("unrelated trust or settings removed: %q", value)
						}
					}
					for _, value := range []string{"sha256:stop-1-1", "sha256:stop-1-2", "sha256:stop-2-0", "sha256:stop-3-0"} {
						if strings.Contains(config, value) {
							t.Fatalf("removed or shifted trust remains: %q", value)
						}
					}
				}
				before := readTestFile(t, hooksPath)
				if action == "refresh" {
					if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
						t.Fatal(err)
					}
				} else if _, err := Uninstall(home, agent); err != nil {
					t.Fatal(err)
				}
				if after := readTestFile(t, hooksPath); after != before {
					t.Fatalf("repeat %s changed hooks:\n%s", action, after)
				}
			})
		}
	}
}

func TestCodexRetiredHookTrustFailurePreservesRegistration(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".codex")
	hooksPath := filepath.Join(dir, "hooks.json")
	stopPath := filepath.Join(dir, "hooks", "stop.sh")
	configPath := filepath.Join(dir, "config.toml")
	hooks := prettyJSON(map[string]any{
		"hooks": map[string]any{
			"Stop": []any{map[string]any{"matcher": "", "hooks": []any{map[string]any{"command": stopPath}}}},
		},
	})
	writeTestFile(t, hooksPath, hooks)
	writeTestFile(t, stopPath, retiredStopHookContent)
	// Invalid trust configuration must not leave the hook positions changed.
	writeTestFile(t, configPath, "invalid = [")
	if _, err := codexRemoveObsoleteRuntime(home); err == nil {
		t.Fatal("invalid trust config accepted")
	}
	if got := readTestFile(t, hooksPath); got != hooks {
		t.Fatalf("hooks changed on trust failure: %s", got)
	}
	if got := readTestFile(t, stopPath); got != retiredStopHookContent {
		t.Fatalf("script changed on trust failure: %s", got)
	}
}

func TestPreserveUnownedRetiredHook(t *testing.T) {
	for _, agent := range []string{"codex", "cursor"} {
		for _, kind := range []string{"custom", "symlink"} {
			t.Run(agent+"/"+kind, func(t *testing.T) {
				home := t.TempDir()
				if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(home, "."+agent)
				hooksPath := filepath.Join(dir, "hooks.json")
				stopPath := filepath.Join(dir, "hooks", "stop.sh")
				custom := "#!/bin/bash\nprintf 'personal hook'\n"
				if kind == "symlink" {
					target := filepath.Join(home, "personal.sh")
					writeTestFile(t, target, retiredStopHookContent)
					if err := os.Symlink(target, stopPath); err != nil {
						t.Fatal(err)
					}
				} else {
					writeTestFile(t, stopPath, custom)
				}
				var root map[string]any
				if err := json.Unmarshal([]byte(readTestFile(t, hooksPath)), &root); err != nil {
					t.Fatal(err)
				}
				hooks := root["hooks"].(map[string]any)
				event := "stop"
				var user []any
				handler := map[string]any{"command": stopPath}
				if agent == "codex" {
					event = "Stop"
					user = []any{map[string]any{"matcher": "personal", "hooks": []any{handler}}}
				} else {
					user = []any{handler}
				}
				hooks[event] = user
				writeTestFile(t, hooksPath, prettyJSON(root))

				if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
					t.Fatal(err)
				}
				if check := CheckRuntime(home, agent); strings.Contains(check.Message, "obsolete") {
					t.Fatalf("personal file classified as retired: %+v", check)
				}
				if _, err := Uninstall(home, agent); err != nil {
					t.Fatal(err)
				}
				if kind == "symlink" {
					info, err := os.Lstat(stopPath)
					if err != nil || info.Mode()&os.ModeSymlink == 0 {
						t.Fatalf("personal symlink changed: %v", err)
					}
					if got := readTestFile(t, stopPath); got != retiredStopHookContent {
						t.Fatalf("personal target changed: %q", got)
					}
				} else if got := readTestFile(t, stopPath); got != custom {
					t.Fatalf("personal script changed: %q", got)
				}
				root = nil
				if err := json.Unmarshal([]byte(readTestFile(t, hooksPath)), &root); err != nil {
					t.Fatal(err)
				}
				if got := root["hooks"].(map[string]any)[event]; prettyJSON(got) != prettyJSON(user) {
					t.Fatalf("personal hook registration changed: %s", prettyJSON(got))
				}
			})
		}
	}
}

func TestRefreshReconcilesManagedHooks(t *testing.T) {
	for _, agent := range []string{"codex", "cursor"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(home, "."+agent)
			path := filepath.Join(dir, "hooks.json")
			var root map[string]any
			if err := json.Unmarshal([]byte(readTestFile(t, path)), &root); err != nil {
				t.Fatal(err)
			}
			hooks := root["hooks"].(map[string]any)
			var event string
			var want []any
			if agent == "codex" {
				event = "SessionStart"
				canonical := hooks[event].([]any)[0]
				command := filepath.Join(dir, "hooks", "session-start.sh")
				stale := map[string]any{"command": command, "timeout": 1}
				user := map[string]any{"command": "/bin/personal"}
				mixed := map[string]any{"matcher": "old", "hooks": []any{stale, user}}
				other := map[string]any{"matcher": "other", "hooks": []any{user}}
				duplicate := map[string]any{"matcher": "obsolete", "hooks": []any{stale}}
				hooks[event] = []any{mixed, other, duplicate}
				want = []any{map[string]any{"matcher": "old", "hooks": []any{user}}, other, canonical}
				configPath := filepath.Join(dir, "config.toml")
				config := readTestFile(t, configPath)
				for _, pos := range [][2]int{{0, 0}, {0, 1}, {1, 0}, {2, 0}} {
					id := codexHookTrustIdentity(path, event, pos[0], pos[1])
					config += fmt.Sprintf("\n%s\ntrusted_hash = %q\n", codexHookTrustSection(id), fmt.Sprintf("sha256:active-%d-%d", pos[0], pos[1]))
				}
				writeTestFile(t, configPath, config)
			} else {
				event = "preToolUse"
				canonical := hooks[event].([]any)[0]
				command := filepath.Join(dir, "hooks", "pre-tool-use.sh")
				stale := map[string]any{"command": command, "matcher": ".*", "failClosed": false}
				user := map[string]any{"command": "/bin/personal"}
				hooks[event] = []any{stale, user, canonical, stale}
				want = []any{user, canonical}
			}
			root["personal"] = "preserved"
			writeTestFile(t, path, prettyJSON(root))
			if check := CheckRuntime(home, agent); check.Status == "ok" {
				t.Fatalf("stale or duplicate managed hooks not detected: %+v", check)
			}
			if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
				t.Fatal(err)
			}
			before := readTestFile(t, path)
			root = nil
			if err := json.Unmarshal([]byte(before), &root); err != nil {
				t.Fatal(err)
			}
			if got := root["hooks"].(map[string]any)[event]; prettyJSON(got) != prettyJSON(want) || root["personal"] != "preserved" {
				t.Fatalf("hook reconciliation = %s; want %s", prettyJSON(got), prettyJSON(want))
			}
			if agent == "codex" {
				config := readTestFile(t, filepath.Join(dir, "config.toml"))
				if !strings.Contains(config, "sha256:active-1-0") {
					t.Fatal("unaffected trust lost")
				}
				for _, marker := range []string{"sha256:active-0-0", "sha256:active-0-1", "sha256:active-2-0"} {
					if strings.Contains(config, marker) {
						t.Fatalf("changed trust remains: %s", marker)
					}
				}
			} else if check := CheckRuntime(home, agent); check.Status != "ok" {
				t.Fatalf("credential hook not repaired: %+v", check)
			}
			if _, err := Refresh(home, "/bin/mnemo", agent); err != nil {
				t.Fatal(err)
			}
			if got := readTestFile(t, path); got != before {
				t.Fatalf("repeated refresh changed hooks: %s", got)
			}
		})
	}
}
