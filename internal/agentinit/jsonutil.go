package agentinit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/jsonmerge"
)

func removeMCPServer(path, rootKey, serverName string) (bool, error) {
	return updateJSONFile(path, func(root map[string]any) (bool, error) {
		servers, ok := root[rootKey].(map[string]any)
		if !ok {
			return false, nil
		}
		if _, ok := servers[serverName]; !ok {
			return false, nil
		}
		delete(servers, serverName)
		if len(servers) == 0 {
			delete(root, rootKey)
		}
		return true, nil
	})
}

func removeNestedMCPServer(path, rootKey, nestedKey, serverName string) (bool, error) {
	return updateJSONFile(path, func(root map[string]any) (bool, error) {
		parent, ok := root[rootKey].(map[string]any)
		if !ok {
			return false, nil
		}
		servers, ok := parent[nestedKey].(map[string]any)
		if !ok {
			return false, nil
		}
		if _, ok := servers[serverName]; !ok {
			return false, nil
		}
		delete(servers, serverName)
		if len(servers) == 0 {
			delete(parent, nestedKey)
		}
		if len(parent) == 0 {
			delete(root, rootKey)
		}
		return true, nil
	})
}

// hookPosition identifies a command in a Codex matcher group. Trust is
// indexed by these positions, so removed or shifted positions must be invalidated.
type hookPosition struct {
	group   int
	handler int
}

// reconcileHookCommands is the single reconciliation path for Codex and
// Cursor managed hooks. A nil desired configuration removes the commands.
func reconcileHookCommands(path string, commands map[string]string, desired map[string]any, invalidate func(map[string][]hookPosition) error) (bool, error) {
	return updateJSONFile(path, func(root map[string]any) (bool, error) {
		hooks, _ := root["hooks"].(map[string]any)
		if hooks == nil {
			if _, exists := root["hooks"]; exists {
				return false, fmt.Errorf("invalid hooks object in %s", path)
			}
			hooks = map[string]any{}
		}
		want, _ := desired["hooks"].(map[string]any)
		changed := false
		affected := map[string][]hookPosition{}
		for event, command := range commands {
			items, _ := hooks[event].([]any)
			if _, exists := hooks[event]; exists && items == nil {
				return false, fmt.Errorf("invalid %s hooks in %s", event, path)
			}
			target, _ := want[event].([]any)
			// Leave an already canonical single registration in its current
			// position, including its existing trust and neighboring hooks.
			if len(target) == 1 {
				count, exact := 0, false
				for _, item := range items {
					if containsCommand(item, command) {
						count++
						exact = exact || reflect.DeepEqual(item, target[0])
					}
				}
				if count == 1 && exact {
					continue
				}
			}
			kept, removed := withoutHookCommand(items, command)
			if !removed && len(target) == 0 {
				continue
			}
			kept = append(kept, target...)
			if reflect.DeepEqual(items, kept) {
				continue
			}
			changed = true
			affected[event] = changedHookPositions(items, kept)
			if len(kept) == 0 {
				delete(hooks, event)
			} else {
				hooks[event] = kept
			}
		}
		for key, value := range desired {
			if key != "hooks" && !reflect.DeepEqual(root[key], value) {
				root[key] = value
				changed = true
			}
		}
		if !changed {
			return false, nil
		}
		if len(hooks) == 0 {
			delete(root, "hooks")
		} else {
			root["hooks"] = hooks
		}
		if invalidate != nil && len(affected) > 0 {
			if err := invalidate(affected); err != nil {
				return false, err
			}
		}
		return true, nil
	})
}

// withoutHookCommand removes only matching commands, not their siblings or
// matcher metadata. The original items are left untouched for trust comparison.
func withoutHookCommand(items []any, command string) ([]any, bool) {
	kept := make([]any, 0, len(items))
	changed := false
	for _, item := range items {
		group, ok := item.(map[string]any)
		if !ok {
			kept = append(kept, item)
			continue
		}
		handlers, nested := group["hooks"].([]any)
		if !nested {
			if group["command"] == command {
				changed = true
				continue
			}
			kept = append(kept, item)
			continue
		}
		remaining := make([]any, 0, len(handlers))
		for _, handler := range handlers {
			entry, _ := handler.(map[string]any)
			if entry["command"] == command {
				changed = true
				continue
			}
			remaining = append(remaining, handler)
		}
		if len(remaining) == len(handlers) {
			kept = append(kept, item)
			continue
		}
		if len(remaining) == 0 {
			continue
		}
		copied := make(map[string]any, len(group))
		for key, value := range group {
			copied[key] = value
		}
		copied["hooks"] = remaining
		kept = append(kept, copied)
	}
	return kept, changed
}

// Trust belongs to the handler and its matcher metadata at an exact
// position. Compare both old and new positions, including new positions
// which may have stale trust left in the agent's configuration.
func changedHookPositions(before, after []any) []hookPosition {
	old, next := hookTrustEntries(before), hookTrustEntries(after)
	var affected []hookPosition
	for pos, entry := range old {
		if replacement, ok := next[pos]; !ok || !reflect.DeepEqual(entry, replacement) {
			affected = append(affected, pos)
		}
	}
	for pos := range next {
		if _, ok := old[pos]; !ok {
			affected = append(affected, pos)
		}
	}
	return affected
}

type hookTrustEntry struct {
	matcher map[string]any
	handler any
}

func hookTrustEntries(items []any) map[hookPosition]hookTrustEntry {
	entries := map[hookPosition]hookTrustEntry{}
	for groupIndex, item := range items {
		group, _ := item.(map[string]any)
		handlers, _ := group["hooks"].([]any)
		matcher := make(map[string]any, len(group))
		for key, value := range group {
			if key != "hooks" {
				matcher[key] = value
			}
		}
		for handlerIndex, handler := range handlers {
			entries[hookPosition{group: groupIndex, handler: handlerIndex}] = hookTrustEntry{matcher: matcher, handler: handler}
		}
	}
	return entries
}

// managedHookCommands derives ownership from the actual generated snippets.
// Each managed event contains a single command, flat or in a matcher group.
func managedHookCommands(hooks map[string]any) (map[string]string, error) {
	commands := make(map[string]string, len(hooks))
	for event, raw := range hooks {
		items, ok := raw.([]any)
		if !ok || len(items) != 1 {
			return nil, fmt.Errorf("invalid generated hook group for %s", event)
		}
		entry, ok := items[0].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid generated hook for %s", event)
		}
		if handlers, nested := entry["hooks"].([]any); nested {
			if len(handlers) != 1 {
				return nil, fmt.Errorf("invalid generated hook handlers for %s", event)
			}
			entry, _ = handlers[0].(map[string]any)
		}
		command, _ := entry["command"].(string)
		if command == "" {
			return nil, fmt.Errorf("missing generated hook command for %s", event)
		}
		commands[event] = command
	}
	return commands, nil
}

func updateJSONFile(path string, mutate func(map[string]any) (bool, error)) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	var root map[string]any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &root); err != nil {
			return false, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if root == nil {
		root = map[string]any{}
	}
	changed, err := mutate(root)
	if err != nil || !changed {
		return false, err
	}
	if len(root) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return false, err
		}
		return true, nil
	}
	if err := jsonmerge.WriteValue(path, root); err != nil {
		return false, err
	}
	return true, nil
}

func containsCommand(v any, command string) bool {
	switch value := v.(type) {
	case map[string]any:
		for key, item := range value {
			if key == "command" {
				if got, ok := item.(string); ok && got == command {
					return true
				}
			}
			if containsCommand(item, command) {
				return true
			}
		}
	case []any:
		for _, item := range value {
			if containsCommand(item, command) {
				return true
			}
		}
	}
	return false
}

// upsertOwnedHooks replaces every hook whose command lives under ownedDir with
// the entries in hooks (event name to matcher groups), keeping the user's other
// hooks and settings. It writes path only when the result differs, and returns
// whether it did. A nil hooks map removes the owned hooks.
func upsertOwnedHooks(path, ownedDir string, hooks map[string][]any) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	root := map[string]any{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &root); err != nil {
			return false, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if root == nil {
		root = map[string]any{}
	}
	before, err := json.Marshal(root)
	if err != nil {
		return false, err
	}

	existing, _ := root["hooks"].(map[string]any)
	merged := map[string]any{}
	for event, groups := range existing {
		list, ok := groups.([]any)
		if !ok {
			merged[event] = groups
			continue
		}
		if kept := withoutOwnedHooks(list, ownedDir); len(kept) > 0 {
			merged[event] = kept
		}
	}
	for event, groups := range hooks {
		list, _ := merged[event].([]any)
		merged[event] = append(list, groups...)
	}
	if len(merged) == 0 {
		delete(root, "hooks")
	} else {
		root["hooks"] = merged
	}

	after, err := json.Marshal(root)
	if err != nil {
		return false, err
	}
	if string(before) == string(after) {
		return false, nil
	}
	if len(data) == 0 && len(root) == 0 {
		return false, nil
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false, err
	}
	return true, WriteFile(path, append(out, '\n'))
}

// withoutOwnedHooks drops hooks whose command is under ownedDir from matcher
// groups, and groups left without hooks.
func withoutOwnedHooks(groups []any, ownedDir string) []any {
	prefix := filepath.Clean(ownedDir) + string(filepath.Separator)
	var kept []any
	for _, group := range groups {
		g, ok := group.(map[string]any)
		if !ok {
			kept = append(kept, group)
			continue
		}
		hooks, ok := g["hooks"].([]any)
		if !ok {
			kept = append(kept, group)
			continue
		}
		var own []any
		for _, hook := range hooks {
			h, ok := hook.(map[string]any)
			if command, _ := h["command"].(string); ok && strings.HasPrefix(command, prefix) {
				continue
			}
			own = append(own, hook)
		}
		if len(own) == 0 {
			continue
		}
		copied := make(map[string]any, len(g))
		for k, v := range g {
			copied[k] = v
		}
		copied["hooks"] = own
		kept = append(kept, copied)
	}
	return kept
}
