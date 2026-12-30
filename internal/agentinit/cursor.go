package agentinit

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jmeiracorbal/mnemo/v2/templates"
)

func cursorLabel() string { return "Cursor" }

// cursorCredentialTools matches the session-associated mnemo tools whose calls
// the preToolUse hook signs. It must equal the tools that declare the
// credential argument; a test enforces it.
const cursorCredentialTools = "^MCP:(mem_save|mem_save_prompt|mem_session_summary|mem_capture_passive)$"

func cursorDetectionPaths(home string) []string {
	return []string{filepath.Join(home, ".cursor")}
}

func cursorInstructionPath(home string) string {
	return filepath.Join(home, ".cursor", "rules", "mnemo.mdc")
}

func cursorInstallInstructions(home string) (string, error) {
	path := cursorInstructionPath(home)
	if err := WriteFile(path, []byte(templates.CursorGlobal)); err != nil {
		return "", err
	}
	return path, nil
}

func cursorRemoveInstructions(home string) (string, bool, error) {
	path := cursorInstructionPath(home)
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return path, false, nil
		}
		return path, false, err
	}
	return path, true, nil
}

func cursorConfigSnippets(home, mnemoBin string) []ConfigSnippet {
	hooksDir := filepath.Join(home, ".cursor", "hooks")
	return []ConfigSnippet{
		{
			Agent:   cursorLabel(),
			Path:    filepath.Join(home, ".cursor", "mcp.json"),
			Format:  "json",
			Content: mcpServersJSON(mnemoBin, AgentCursor),
		},
		{
			Agent:  cursorLabel(),
			Path:   filepath.Join(home, ".cursor", "hooks.json"),
			Format: "json",
			Content: prettyJSON(map[string]any{
				"version": 1,
				"hooks": map[string]any{
					"beforeSubmitPrompt": []any{map[string]any{"command": filepath.Join(hooksDir, "before-submit-prompt.sh")}},
					"preToolUse": []any{map[string]any{
						"matcher":    cursorCredentialTools,
						"command":    filepath.Join(hooksDir, "pre-tool-use.sh"),
						"failClosed": true,
					}},
				},
			}),
		},
	}
}

func cursorRuntimeAssets(_ string) []assetTarget {
	return []assetTarget{
		{Asset: "scripts/cursor/hooks/before-submit-prompt.sh", Path: filepath.Join(".cursor", "hooks", "before-submit-prompt.sh"), Mode: 0755},
		{Asset: "scripts/cursor/hooks/pre-tool-use.sh", Path: filepath.Join(".cursor", "hooks", "pre-tool-use.sh"), Mode: 0755},
	}
}

func cursorUninstallConfig(home string) ([]string, error) {
	var removed []string
	mcpPath := filepath.Join(home, ".cursor", "mcp.json")
	changed, err := removeMCPServer(mcpPath, "mcpServers", "mnemo")
	paths, err := appendChanged(mcpPath, changed, err)
	removed = append(removed, paths...)
	if err != nil {
		return removed, err
	}

	hooksPath := filepath.Join(home, ".cursor", "hooks.json")
	hooksDir := filepath.Join(home, ".cursor", "hooks")
	changed, err = reconcileHookCommands(hooksPath, map[string]string{
		"beforeSubmitPrompt": filepath.Join(hooksDir, "before-submit-prompt.sh"),
		"preToolUse":         filepath.Join(hooksDir, "pre-tool-use.sh"),
	}, nil, nil)
	paths, err = appendChanged(hooksPath, changed, err)
	removed = append(removed, paths...)
	return removed, err
}

func cursorCheckInstructions(home string) Check {
	return checkInstructionFile("cursor", cursorInstructionPath(home), false)
}

func cursorCheckMCP(home string) Check {
	path := filepath.Join(home, ".cursor", "mcp.json")
	return checkJSONMCPWithEnv(path, "mcp_config.cursor", "cursor", "env", "mcpServers", "mnemo")
}

// Remove retired managed resources during refresh and uninstall.
func cursorRemoveObsoleteRuntime(home string) ([]string, error) {
	hooksDir := filepath.Join(home, ".cursor", "hooks")
	hooksPath := filepath.Join(home, ".cursor", "hooks.json")
	stopPath := filepath.Join(hooksDir, "stop.sh")
	var removed []string
	owned, err := retiredStopHookOwned(stopPath)
	if err != nil {
		return removed, err
	}
	if owned {
		changed, err := reconcileHookCommands(hooksPath, map[string]string{"stop": stopPath}, nil, nil)
		paths, err := appendChanged(hooksPath, changed, err)
		removed = append(removed, paths...)
		if err != nil {
			return removed, err
		}
		changed, err = removeRetiredStopHook(stopPath)
		if changed {
			removed = append(removed, stopPath)
		}
		if err != nil {
			return removed, err
		}
	}
	path := filepath.Join(hooksDir, "session-start-protocol.md")
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return removed, nil
		}
		return removed, err
	}
	return append(removed, path), nil
}

func cursorCheckRuntime(home string) Check {
	hooksPath := filepath.Join(home, ".cursor", "hooks.json")
	hooksDir := filepath.Join(home, ".cursor", "hooks")
	paths := []string{
		hooksPath,
		filepath.Join(hooksDir, "before-submit-prompt.sh"),
		filepath.Join(hooksDir, "pre-tool-use.sh"),
	}
	check := checkFiles("cursor", "runtime_files.cursor", "Cursor global hooks installed", paths, true)
	if check.Status != "ok" {
		return check
	}
	if pathExists(filepath.Join(hooksDir, "session-start-protocol.md")) {
		return checkWarning("cursor", "runtime_files.cursor", "obsolete Cursor session protocol is installed", hooksDir)
	}
	if retired := checkRetiredHook(hooksPath, "cursor", "stop", filepath.Join(hooksDir, "stop.sh")); retired.ID != "" {
		return retired
	}
	check = checkJSONHookCommands(hooksPath, "runtime_files.cursor", "cursor", "Cursor global hooks installed", map[string][]string{
		"beforeSubmitPrompt": {filepath.Join(hooksDir, "before-submit-prompt.sh")},
		"preToolUse":         {filepath.Join(hooksDir, "pre-tool-use.sh")},
	})
	if check.Status != "ok" {
		return check
	}
	if problem := cursorCredentialHookProblem(hooksPath, filepath.Join(hooksDir, "pre-tool-use.sh")); problem != "" {
		return checkError("cursor", "runtime_files.cursor", problem, hooksPath)
	}
	return check
}

// cursorCredentialHookProblem verifies that the preToolUse entry signs exactly
// the credential tools and blocks the call when the hook cannot run: a hook
// that fails open would let unsigned calls through to the server unnoticed.
func cursorCredentialHookProblem(hooksPath, command string) string {
	data, err := os.ReadFile(hooksPath)
	if err != nil {
		return "read hooks config: " + err.Error()
	}
	var root struct {
		Hooks map[string][]map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return "parse hooks config JSON: " + err.Error()
	}
	count := 0
	for _, entry := range root.Hooks["preToolUse"] {
		if entry["command"] != command {
			continue
		}
		count++
		if entry["matcher"] != cursorCredentialTools {
			return "preToolUse hook matcher does not select the credential tools; run mnemo setup refresh"
		}
		if entry["failClosed"] != true {
			return "preToolUse hook is not failClosed; run mnemo setup refresh"
		}
	}
	switch count {
	case 0:
		return "preToolUse credential hook missing; run mnemo setup refresh"
	case 1:
		return ""
	default:
		return "duplicate preToolUse credential hooks; run mnemo setup refresh"
	}
}
