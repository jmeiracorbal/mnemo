package agentinit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	mnemoassets "github.com/jmeiracorbal/mnemo/v2"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
)

// Check is a diagnostic result for one agent-owned concern.
type Check struct {
	ID       string
	Status   string
	Severity string
	Message  string
	Agent    string
	Path     string
	Details  map[string]string
	// Fix is the command that repairs a failing check.
	Fix string
}

// Label returns the display name owned by agent.
func Label(agent string) string {
	if spec, ok := Spec(agent); ok {
		return spec.Label
	}
	if agent == "" {
		return ""
	}
	return strings.ToUpper(agent[:1]) + agent[1:]
}

// Detected reports whether agent's user-scope directory exists under home.
func Detected(home, agent string) bool {
	spec, ok := Spec(agent)
	if !ok || spec.Detect == nil {
		return false
	}
	return spec.Detect(home)
}

// CheckInstructions reports whether agent's global instructions look installed.
func CheckInstructions(home, agent string) Check {
	spec, ok := Spec(agent)
	if !ok {
		return Check{ID: "global_instructions." + agent, Status: "error", Severity: "error", Message: fmt.Sprintf("unknown agent %q", agent)}
	}
	instruction, ok := globalInstructionSpec(spec)
	if !ok || instruction.Check == nil {
		return Check{ID: "global_instructions." + agent, Status: "error", Severity: "error", Message: fmt.Sprintf("agent %q has no global instruction check", agent)}
	}
	return instruction.Check(home)
}

// CheckMCP reports whether agent's MCP config contains the mnemo server.
func CheckMCP(home, agent string) Check {
	spec, ok := Spec(agent)
	if !ok || spec.MCP.Check == nil {
		return checkError(agent, "mcp_config."+agent, "unknown agent", "")
	}
	return spec.MCP.Check(home)
}

// CheckLegacy reports an integration from earlier releases that would register
// mnemo a second time. A zero Check means the agent never had one.
func CheckLegacy(home, agent string) Check {
	spec, ok := Spec(agent)
	if !ok || spec.Legacy.Check == nil {
		return Check{}
	}
	return spec.Legacy.Check(home)
}

// RemoveLegacy removes agent's legacy integration through the agent's own CLI.
func RemoveLegacy(home, agent string) ([]string, error) {
	spec, ok := Spec(agent)
	if !ok || spec.Legacy.Remove == nil {
		return nil, nil
	}
	return spec.Legacy.Remove(home)
}

// CheckRuntime checks agent configuration and the binary-owned runtime assets.
// A zero Check means the agent has no runtime surface to report.
func CheckRuntime(home, agent string) Check {
	spec, ok := Spec(agent)
	if !ok {
		return Check{}
	}
	for _, hook := range spec.Hooks {
		if hook.Check == nil {
			continue
		}
		check := hook.Check(home)
		if check.ID != "" {
			if check.Status != "ok" {
				return check
			}
			targets, err := runtimeAssets(home, agent)
			if err != nil {
				return checkError(agent, check.ID, err.Error(), home)
			}
			if drift := checkManagedAssets(home, agent, check.ID, targets); drift.ID != "" {
				return drift
			}
			if _, ok := agents.CredentialAdapterFor(agents.Agent(agent)); ok {
				return checkRequestAuthKey(agent, home, check)
			}
			return check
		}
	}
	return Check{}
}

// checkManagedAssets compares the exact files owned by setup against this
// binary. A zero Check means every asset matches; agent-specific configuration
// and skill link checks remain at their respective boundaries.
func checkManagedAssets(home, agent, id string, targets []assetTarget) Check {
	for _, target := range targets {
		path := target.target(home)
		expected, err := mnemoassets.SetupAssets.ReadFile(target.Asset)
		if err != nil {
			return checkError(agent, id, "read bundled asset: "+err.Error(), target.Asset)
		}
		actual, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return checkWarning(agent, id, "managed asset is missing", path)
		}
		if err != nil {
			return checkError(agent, id, "read managed asset: "+err.Error(), path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return checkError(agent, id, "inspect managed asset: "+err.Error(), path)
		}
		if !bytes.Equal(actual, expected) || info.Mode().Perm() != target.Mode.Perm() {
			return checkWarning(agent, id, "managed asset differs from the installed binary", path)
		}
	}
	return Check{}
}

// checkRequestAuthKey downgrades an otherwise healthy runtime check when the
// agent's adapter is a CredentialAdapter and the key is unusable.
func checkRequestAuthKey(agent, home string, ok Check) Check {
	dir := filepath.Join(home, ".mnemo")
	if _, err := requestauth.LoadKey(dir); err != nil {
		return checkError(agent, ok.ID, "request authentication key unavailable: "+err.Error(), filepath.Join(dir, requestauth.KeyFilename))
	}
	return ok
}

func checkInstructionFile(agent, path string, requireMarkers bool) Check {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return checkWarning(agent, "global_instructions."+agent, "global instructions not found", path)
	}
	if err != nil {
		return checkError(agent, "global_instructions."+agent, "read global instructions: "+err.Error(), path)
	}
	content := string(data)
	if !strings.Contains(content, ".mnemo") || !strings.Contains(content, "mnemo init") {
		return checkWarning(agent, "global_instructions."+agent, "global instructions do not look like mnemo instructions", path)
	}
	if requireMarkers && (!strings.Contains(content, "<!-- mnemo:start -->") || !strings.Contains(content, "<!-- mnemo:end -->")) {
		return checkWarning(agent, "global_instructions."+agent, "global instructions are missing mnemo managed markers", path)
	}
	return checkOK(agent, "global_instructions."+agent, "global instructions installed", path)
}

func checkFiles(agent, id, okMessage string, paths []string, executableScripts bool) Check {
	missing := []string{}
	notExecutable := []string{}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				missing = append(missing, path)
				continue
			}
			return checkError(agent, id, "stat runtime file: "+err.Error(), path)
		}
		if info.IsDir() {
			missing = append(missing, path)
			continue
		}
		if executableScripts && strings.HasSuffix(path, ".sh") && info.Mode()&0111 == 0 {
			notExecutable = append(notExecutable, path)
		}
	}
	if len(missing) > 0 || len(notExecutable) > 0 {
		details := map[string]string{}
		if len(missing) > 0 {
			details["missing"] = strings.Join(missing, ",")
		}
		if len(notExecutable) > 0 {
			details["not_executable"] = strings.Join(notExecutable, ",")
		}
		return Check{ID: id, Status: "warning", Severity: "warning", Agent: agent, Message: "runtime files are incomplete", Details: details}
	}
	return checkOK(agent, id, okMessage, strings.Join(paths, ","))
}

func checkJSONMCPWithEnv(path, id, agent, envKey string, keys ...string) Check {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return checkWarning(agent, id, "MCP config not found", path)
	}
	if err != nil {
		return checkError(agent, id, "read MCP config: "+err.Error(), path)
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return checkError(agent, id, "parse MCP config JSON: "+err.Error(), path)
	}
	server, ok := jsonPathValue(raw, keys...)
	if !ok {
		return checkWarning(agent, id, "MCP config does not contain mnemo server", path)
	}
	if !jsonPathEquals(server, agent, envKey, "MNEMO_AGENT") {
		return checkWarning(agent, id, "MCP config is missing mnemo provenance environment", path)
	}
	if !jsonMCPInvokesAgentTools(server) {
		return checkWarning(agent, id, "MCP config is missing mnemo agent tool invocation", path)
	}
	return checkOK(agent, id, "MCP config contains mnemo server", path)
}

func jsonMCPInvokesAgentTools(server any) bool {
	m, ok := server.(map[string]any)
	if !ok {
		return false
	}
	command, ok := m["command"]
	if !ok {
		return false
	}
	switch value := command.(type) {
	case string:
		if strings.TrimSpace(value) == "" {
			return false
		}
		return jsonStringSliceContains(m["args"], "mcp") && jsonStringSliceContains(m["args"], "--tools=agent")
	case []any:
		return jsonStringSliceContains(value, "mcp") && jsonStringSliceContains(value, "--tools=agent")
	default:
		return false
	}
}

func jsonStringSliceContains(value any, want string) bool {
	items, ok := value.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if got, ok := item.(string); ok && got == want {
			return true
		}
	}
	return false
}

func checkJSONHookCommands(path, id, agent, okMessage string, eventCommands map[string][]string) Check {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return checkWarning(agent, id, "hooks config not found", path)
	}
	if err != nil {
		return checkError(agent, id, "read hooks config: "+err.Error(), path)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return checkError(agent, id, "parse hooks config JSON: "+err.Error(), path)
	}
	hooks, ok := root["hooks"].(map[string]any)
	if !ok {
		return checkWarning(agent, id, "hooks config does not contain hooks", path)
	}

	var missing []string
	for event, commands := range eventCommands {
		items, ok := hooks[event].([]any)
		if !ok {
			missing = append(missing, event)
			continue
		}
		for _, command := range commands {
			found := false
			for _, item := range items {
				if containsCommand(item, command) {
					found = true
					break
				}
			}
			if !found {
				missing = append(missing, event)
				break
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return Check{
			ID:       id,
			Status:   "warning",
			Severity: "warning",
			Message:  "hooks config is missing mnemo hook commands",
			Agent:    agent,
			Path:     path,
			Details:  map[string]string{"missing_hooks": strings.Join(missing, ",")},
		}
	}
	return checkOK(agent, id, okMessage, path)
}

// checkRetiredHook detects a managed hook left by an earlier installation,
// even when its script is already absent.
func checkRetiredHook(path, agent, event, command string) Check {
	id := "runtime_files." + agent
	owned, err := retiredStopHookOwned(command)
	if err != nil {
		return checkError(agent, id, "inspect obsolete hook: "+err.Error(), command)
	}
	if !owned {
		return Check{}
	}
	if _, err := os.Lstat(command); err == nil {
		return checkWarning(agent, id, "obsolete mnemo hook is installed; run mnemo setup refresh", command)
	} else if !os.IsNotExist(err) {
		return checkError(agent, id, "inspect obsolete hook: "+err.Error(), command)
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Check{}
	}
	if err != nil {
		return checkError(agent, id, "read hooks config: "+err.Error(), path)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return checkError(agent, id, "parse hooks config JSON: "+err.Error(), path)
	}
	hooks, _ := root["hooks"].(map[string]any)
	items, _ := hooks[event].([]any)
	if _, removed := withoutHookCommand(items, command); removed {
		return checkWarning(agent, id, "obsolete mnemo hook is registered; run mnemo setup refresh", path)
	}
	return Check{}
}

func jsonPathValue(v any, keys ...string) (any, bool) {
	current := v
	for _, key := range keys {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func jsonPathEquals(v any, want string, keys ...string) bool {
	value, ok := jsonPathValue(v, keys...)
	if !ok {
		return false
	}
	got, ok := value.(string)
	return ok && got == want
}

func checkOK(agent, id, message, path string) Check {
	return Check{ID: id, Status: "ok", Severity: "info", Message: message, Agent: agent, Path: path}
}

func checkWarning(agent, id, message, path string) Check {
	return Check{ID: id, Status: "warning", Severity: "warning", Message: message, Agent: agent, Path: path}
}

func checkError(agent, id, message, path string) Check {
	return Check{ID: id, Status: "error", Severity: "error", Message: message, Agent: agent, Path: path}
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
