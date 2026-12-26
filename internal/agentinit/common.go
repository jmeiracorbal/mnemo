// Package agentinit owns every agent-specific setup surface.
// cmd/mnemo orchestrates CLI flags, reports, and printing; it must not encode
// per-agent paths, config snippets, runtime files, or diagnostics.
package agentinit

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const sectionStart = "<!-- mnemo:start -->"
const sectionEnd = "<!-- mnemo:end -->"
const claudeSectionStart = "<!-- mnemo:claude-start -->"
const claudeSectionEnd = "<!-- mnemo:claude-end -->"
const globalSkillName = "mnemo-memory"

// GlobalSkillPath returns the canonical path used by the skills CLI for a
// globally installed mnemo-memory skill.
func GlobalSkillPath(home string) string {
	return filepath.Join(home, ".agents", "skills", globalSkillName, "SKILL.md")
}

// GlobalSkillInstalled reports whether the canonical global skill file exists.
func GlobalSkillInstalled(home string) bool {
	info, err := os.Stat(GlobalSkillPath(home))
	return err == nil && !info.IsDir()
}

// AppendSection creates or updates the managed mnemo protocol section in path.
// Content outside the markers is preserved.
func AppendSection(path, content string) error {
	return upsertManagedSection(path, sectionStart, sectionEnd, content, "")
}

// RemoveSection removes the managed mnemo protocol section from path.
// Content outside the markers is preserved.
func RemoveSection(path string) (bool, error) {
	return removeManagedSection(path, sectionStart, sectionEnd)
}

// AppendClaudeSection creates or updates the Claude-specific managed section.
// It also adds @AGENTS.md once when creating the section.
func AppendClaudeSection(path, content string) error {
	return upsertManagedSection(path, claudeSectionStart, claudeSectionEnd, content, "@AGENTS.md")
}

func upsertManagedSection(path, startMarker, endMarker, content, prelude string) error {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	current := string(existing)
	startCount := strings.Count(current, startMarker)
	endCount := strings.Count(current, endMarker)
	if startCount != endCount || startCount > 1 {
		return fmt.Errorf(
			"malformed managed section: found %d %q marker(s) and %d %q marker(s)",
			startCount, startMarker, endCount, endMarker,
		)
	}

	block := startMarker + "\n" + strings.TrimRight(content, "\n") + "\n" + endMarker
	var updated string

	if startCount == 1 {
		start := strings.Index(current, startMarker)
		end := strings.Index(current, endMarker)
		if end < start {
			return fmt.Errorf("malformed managed section: %q appears before %q", endMarker, startMarker)
		}
		end += len(endMarker)
		updated = current[:start] + block + current[end:]
	} else {
		addition := block
		if prelude != "" && !containsLine(current, prelude) {
			addition = prelude + "\n\n" + addition
		}
		updated = appendSection(current, addition)
	}

	if updated == current {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(updated), 0644)
}

func containsLine(content, target string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) == target {
			return true
		}
	}
	return false
}

func appendSection(existing, addition string) string {
	if existing == "" {
		return addition + "\n"
	}
	if strings.HasSuffix(existing, "\n\n") {
		return existing + addition + "\n"
	}
	if strings.HasSuffix(existing, "\n") {
		return existing + "\n" + addition + "\n"
	}
	return existing + "\n\n" + addition + "\n"
}

func removeManagedSection(path, startMarker, endMarker string) (bool, error) {
	existing, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	current := string(existing)
	startCount := strings.Count(current, startMarker)
	endCount := strings.Count(current, endMarker)
	if startCount != endCount || startCount > 1 {
		return false, fmt.Errorf(
			"malformed managed section: found %d %q marker(s) and %d %q marker(s)",
			startCount, startMarker, endCount, endMarker,
		)
	}
	if startCount == 0 {
		return false, nil
	}
	start := strings.Index(current, startMarker)
	end := strings.Index(current, endMarker)
	if end < start {
		return false, fmt.Errorf("malformed managed section: %q appears before %q", endMarker, startMarker)
	}
	end += len(endMarker)
	updated := current[:start] + current[end:]
	updated = strings.TrimRight(updated, "\n")
	if strings.TrimSpace(updated) == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return false, err
		}
		return true, nil
	}
	updated += "\n"
	if updated == current {
		return false, nil
	}
	return true, os.WriteFile(path, []byte(updated), 0644)
}

// WriteFile writes data to path, creating parent directories. An existing file
// with the same content is left untouched.
func WriteFile(path string, data []byte) error {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// WriteFileIfChanged writes data with mode unless path already holds the same
// content and permissions, so repeated setup runs leave files untouched. It
// reports whether the file changed.
func WriteFileIfChanged(path string, data []byte, mode os.FileMode) (bool, error) {
	if info, err := os.Stat(path); err == nil && info.Mode().Perm() == mode.Perm() {
		if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return false, err
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		return false, err
	}
	return true, os.Chmod(path, mode)
}
