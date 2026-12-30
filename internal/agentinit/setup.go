package agentinit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	mnemoassets "github.com/jmeiracorbal/mnemo/v2"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/jsonmerge"
	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
)

// ConfigSnippet is a file fragment to print or apply during setup.
type ConfigSnippet struct {
	Agent   string
	Path    string
	Format  string
	Content string
}

// assetTarget installs an embedded asset. Path is relative to the home
// directory unless it is absolute, as for agents whose config directory can
// live elsewhere.
type assetTarget struct {
	Asset string
	Path  string
	Mode  os.FileMode
}

func (t assetTarget) target(home string) string {
	if filepath.IsAbs(t.Path) {
		return t.Path
	}
	return filepath.Join(home, t.Path)
}

// Refresh writes global instructions, config, and runtime files for agent.
func Refresh(home, mnemoBin, agent string) ([]string, error) {
	var updated []string

	instructionsPath, err := InstallGlobalInstructions(home, agent)
	if err != nil {
		return nil, err
	}
	updated = append(updated, instructionsPath)

	snippets, err := ConfigSnippets(home, mnemoBin, agent)
	if err != nil {
		return nil, err
	}
	for _, snippet := range snippets {
		if err := applyConfig(snippet); err != nil {
			return nil, err
		}
		updated = append(updated, snippet.Path)
	}
	if agent == "pi" {
		removed, err := piUninstallConfig(home)
		if err != nil {
			return nil, err
		}
		updated = append(updated, removed...)
	}

	runtimeFiles, err := writeRuntime(home, agent)
	if err != nil {
		return nil, err
	}
	updated = append(updated, runtimeFiles...)
	if spec, ok := Spec(agent); ok {
		for _, hook := range spec.Hooks {
			if hook.Install == nil {
				continue
			}
			registered, err := hook.Install(home)
			if err != nil {
				return nil, err
			}
			updated = append(updated, registered...)
		}
	}

	if _, ok := agents.CredentialAdapterFor(agents.Agent(agent)); ok {
		key, err := requestauth.EnsureKey(filepath.Join(home, ".mnemo"))
		if err != nil {
			return nil, fmt.Errorf("request authentication key: %w", err)
		}
		updated = append(updated, key)
	}

	if agent == "codex" {
		codexFiles, err := writeCodexCompactionPrompt(home)
		if err != nil {
			return nil, err
		}
		updated = append(updated, codexFiles...)
	}

	return updated, nil
}

// Uninstall removes mnemo instructions, config, and runtime files for agent.
func Uninstall(home, agent string) ([]string, error) {
	var removed []string

	instructionsPath, changed, err := RemoveGlobalInstructions(home, agent)
	if err != nil {
		return removed, err
	}
	if changed {
		removed = append(removed, instructionsPath)
	}

	configFiles, err := uninstallConfig(home, agent)
	removed = append(removed, configFiles...)
	if err != nil {
		return removed, err
	}

	if spec, ok := Spec(agent); ok {
		for _, hook := range spec.Hooks {
			if hook.Remove == nil {
				continue
			}
			unregistered, err := hook.Remove(home)
			removed = append(removed, unregistered...)
			if err != nil {
				return removed, err
			}
		}
	}

	runtimeFiles, err := removeRuntime(home, agent)
	removed = append(removed, runtimeFiles...)
	if err != nil {
		return removed, err
	}
	return removed, nil
}

// ConfigSnippets returns the config fragments owned by agent.
func ConfigSnippets(home, mnemoBin, agent string) ([]ConfigSnippet, error) {
	spec, ok := Spec(agent)
	if !ok || spec.MCP.Snippets == nil {
		return nil, fmt.Errorf("unsupported agent %q for setup print-config", agent)
	}
	return spec.MCP.Snippets(home, mnemoBin), nil
}

func applyConfig(snippet ConfigSnippet) error {
	switch snippet.Format {
	case "json":
		var patch any
		if err := json.Unmarshal([]byte(snippet.Content), &patch); err != nil {
			return fmt.Errorf("parse generated JSON for %s: %w", snippet.Path, err)
		}
		if root, ok := patch.(map[string]any); ok {
			if hooks, ok := root["hooks"].(map[string]any); ok {
				commands, err := managedHookCommands(hooks)
				if err != nil {
					return err
				}
				var invalidate func(map[string][]hookPosition) error
				if snippet.Agent == codexLabel() {
					invalidate = func(affected map[string][]hookPosition) error {
						_, err := invalidateCodexHookTrust(snippet.Path, affected)
						return err
					}
				}
				_, err = reconcileHookCommands(snippet.Path, commands, root, invalidate)
				return err
			}
		}
		var replace [][]string
		if snippet.Agent == openCodeLabel() {
			// Replace the mnemo entry, including the legacy nested location,
			// instead of deep-merging into a stale one.
			replace = [][]string{{"mcp", "mnemo"}, {"mcp", "servers", "mnemo"}}
		}
		if _, err := jsonmerge.MergeValueReplacing(snippet.Path, patch, replace...); err != nil {
			return err
		}
	case "toml":
		if err := upsertCodexMCPConfig(snippet.Path, snippet.Content); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported config format %q for %s", snippet.Format, snippet.Path)
	}
	return nil
}

func uninstallConfig(home, agent string) ([]string, error) {
	spec, ok := Spec(agent)
	if !ok || spec.MCP.Uninstall == nil {
		return nil, fmt.Errorf("unsupported agent %q for setup uninstall", agent)
	}
	return spec.MCP.Uninstall(home)
}

func runtimeAssets(home, agent string) ([]assetTarget, error) {
	spec, ok := Spec(agent)
	if !ok {
		return nil, fmt.Errorf("unsupported agent %q for setup runtime files", agent)
	}
	var targets []assetTarget
	for _, hook := range spec.Hooks {
		if hook.RuntimeAssets != nil {
			targets = append(targets, hook.RuntimeAssets(home)...)
		}
	}
	return targets, nil
}

func writeRuntime(home, agent string) ([]string, error) {
	targets, err := runtimeAssets(home, agent)
	if err != nil {
		return nil, err
	}
	return writeSetupAssets(home, targets)
}

func removeRuntime(home, agent string) ([]string, error) {
	targets, err := runtimeAssets(home, agent)
	if err != nil {
		return nil, err
	}
	removed := make([]string, 0, len(targets))
	for _, target := range targets {
		path := target.target(home)
		if err := os.Remove(path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, err
		}
		removed = append(removed, path)
	}
	return removed, nil
}

func writeSetupAssets(home string, targets []assetTarget) ([]string, error) {
	updated := make([]string, 0, len(targets))
	for _, target := range targets {
		data, err := mnemoassets.SetupAssets.ReadFile(target.Asset)
		if err != nil {
			return nil, fmt.Errorf("read embedded asset %s: %w", target.Asset, err)
		}
		path := target.target(home)
		if _, err := WriteFileIfChanged(path, data, target.Mode); err != nil {
			return nil, err
		}
		updated = append(updated, path)
	}
	return updated, nil
}

func mcpServersJSON(mnemoBin, agent string) string {
	return prettyJSON(map[string]any{
		"mcpServers": map[string]any{
			"mnemo": map[string]any{
				"command": mnemoBin,
				"args":    []string{"mcp", "--tools=agent"},
				"env": map[string]string{
					"MNEMO_AGENT":         agent,
					"MNEMO_MCP_CLIENT":    agent,
					"MNEMO_MCP_TRANSPORT": "stdio",
				},
			},
		},
	})
}

func prettyJSON(v any) string {
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return string(out) + "\n"
}

func appendChanged(path string, changed bool, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	if changed {
		return []string{path}, nil
	}
	return nil, nil
}
