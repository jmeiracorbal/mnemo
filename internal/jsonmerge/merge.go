// Package jsonmerge provides a deep-merge operation for JSON files.
// It is used by the mnemo json-merge command to idempotently patch
// configuration files (mcp.json, hooks.json) without external tools.
package jsonmerge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// MergeFile reads filePath (or starts from {} if it does not exist),
// reads a JSON patch from stdin, deep-merges the patch into the file,
// and writes the result back atomically.
//
// Merge rules:
//   - Objects are merged recursively: patch keys are added or overwrite target.
//   - Arrays are concatenated; items already present (by JSON equality) are not duplicated.
//   - Scalars: patch value wins.
//
// Returns true if the file was changed, false if it was already up to date.
func MergeFile(filePath string) (changed bool, err error) {
	var patch any
	if err := json.NewDecoder(os.Stdin).Decode(&patch); err != nil {
		return false, fmt.Errorf("read patch from stdin: %w", err)
	}
	return MergeValue(filePath, patch)
}

// MergeValue reads filePath (or starts from {} if it does not exist),
// deep-merges patch into it, and writes the result back atomically.
func MergeValue(filePath string, patch any) (changed bool, err error) {
	return MergeValueReplacing(filePath, patch)
}

// MergeValueReplacing behaves like MergeValue but first deletes each key path
// in replace from the existing content, pruning objects left empty, so stale
// entries are replaced instead of deep-merged. The file is written only when
// the final result differs from its current content.
func MergeValueReplacing(filePath string, patch any, replace ...[]string) (changed bool, err error) {
	filePath, err = resolvePath(filePath)
	if err != nil {
		return false, err
	}

	// Read existing content.
	var target any = map[string]any{}
	data, err := os.ReadFile(filePath)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("read %s: %w", filePath, err)
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &target); err != nil {
			return false, fmt.Errorf("parse %s: %w", filePath, err)
		}
	}

	for _, keys := range replace {
		deletePath(target, keys)
	}
	merged := deepMerge(target, patch)

	mergedBytes, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return false, fmt.Errorf("marshal result: %w", err)
	}
	mergedBytes = append(mergedBytes, '\n')

	// Detect no-op: normalize existing content through a round-trip and compare.
	if len(data) > 0 {
		var norm any
		if json.Unmarshal(data, &norm) == nil {
			normBytes, _ := json.MarshalIndent(norm, "", "  ")
			normBytes = append(normBytes, '\n')
			if string(mergedBytes) == string(normBytes) {
				return false, nil
			}
		}
	}

	if err := writeAtomically(filePath, mergedBytes); err != nil {
		return false, err
	}
	return true, nil
}

// WriteValue replaces the complete JSON value atomically, without merging
// arrays or retaining keys which the caller has explicitly removed.
func WriteValue(filePath string, value any) error {
	path, err := resolvePath(filePath)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal result: %w", err)
	}
	return writeAtomically(path, append(data, '\n'))
}

func resolvePath(filePath string) (string, error) {
	// Preserve dotfile symlinks; replace their target, not the symlink.
	if fi, err := os.Lstat(filePath); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(filePath)
		if err != nil {
			return "", fmt.Errorf("resolve symlink %s: %w", filePath, err)
		}
		return resolved, nil
	} else if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("stat %s: %w", filePath, err)
	}
	return filePath, nil
}

func writeAtomically(filePath string, data []byte) (err error) {
	// Write atomically: temp file in the same directory, then rename.
	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(filePath), ".mnemo-jsonmerge-*")
	if err != nil {
		return fmt.Errorf("tempfile: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			if removeErr := os.Remove(tmpName); removeErr != nil && !os.IsNotExist(removeErr) {
				// best-effort cleanup; primary error takes precedence
				_ = removeErr
			}
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close temp: %w", err)
	}
	if err = os.Rename(tmpName, filePath); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// deletePath removes keys from target and prunes objects it leaves empty.
func deletePath(target any, keys []string) {
	obj, ok := target.(map[string]any)
	if !ok || len(keys) == 0 {
		return
	}
	if len(keys) == 1 {
		delete(obj, keys[0])
		return
	}
	child, ok := obj[keys[0]].(map[string]any)
	if !ok {
		return
	}
	deletePath(child, keys[1:])
	if len(child) == 0 {
		delete(obj, keys[0])
	}
}

// deepMerge merges patch into target following the rules described in MergeFile.
func deepMerge(target, patch any) any {
	tMap, tIsMap := target.(map[string]any)
	pMap, pIsMap := patch.(map[string]any)
	if tIsMap && pIsMap {
		result := make(map[string]any, len(tMap))
		for k, v := range tMap {
			result[k] = v
		}
		for k, pv := range pMap {
			if tv, exists := result[k]; exists {
				result[k] = deepMerge(tv, pv)
			} else {
				result[k] = pv
			}
		}
		return result
	}

	tSlice, tIsSlice := target.([]any)
	pSlice, pIsSlice := patch.([]any)
	if tIsSlice && pIsSlice {
		return dedupConcat(tSlice, pSlice)
	}

	// Scalar or type mismatch: patch wins.
	return patch
}

// dedupConcat returns a concatenated slice where items from b that are
// already present in a (by JSON equality) are skipped.
func dedupConcat(a, b []any) []any {
	result := make([]any, len(a))
	copy(result, a)
	for _, item := range b {
		if !containsJSON(result, item) {
			result = append(result, item)
		}
	}
	return result
}

// containsJSON reports whether slice contains an item that is JSON-equal to item.
func containsJSON(slice []any, item any) bool {
	itemBytes, err := json.Marshal(item)
	if err != nil {
		return false
	}
	for _, existing := range slice {
		existingBytes, err := json.Marshal(existing)
		if err != nil {
			continue
		}
		if string(existingBytes) == string(itemBytes) {
			return true
		}
	}
	return false
}
