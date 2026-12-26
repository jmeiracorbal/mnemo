// Package projectmarker owns the on-disk project identity and workspace
// resolution independently of agent integrations and memory persistence.
package projectmarker

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

const Name = ".mnemo"

// ErrNotInitialized identifies an absent marker, not a malformed marker or
// invalid workspace. Hooks may skip inactive projects without masking errors.
var ErrNotInitialized = errors.New("project not initialized")

// mnemoNamespace is the UUID v5 namespace for mnemo project identifiers.
// Fixed forever — changing this would invalidate all existing project IDs.
var mnemoNamespace = uuid.MustParse("6f3e4b2a-1c5d-4e7f-8a9b-0c1d2e3f4a5b")

// projectUUIDFromPath preserves the legacy UUID v5 derivation for migrations.
// New projects use random UUIDs; existing legacy identities must remain stable.
// Panics if absPath is not absolute to prevent non-deterministic migration IDs.
func projectUUIDFromPath(absPath string) string {
	if !filepath.IsAbs(absPath) {
		panic("projectUUIDFromPath: path must be absolute, got: " + absPath)
	}
	return uuid.NewSHA1(mnemoNamespace, []byte(absPath)).String()
}

// Marker is the .mnemo file format.
type Marker struct {
	Version int      `json:"version"`
	ID      string   `json:"id,omitempty"`
	Agents  []string `json:"agents"`
}

// Root resolves an explicit, existing workspace. Git worktrees use their
// repository root; non-Git workspaces use the supplied directory itself.
// Git discovery errors never authorize using a different marker.
func Root(directory string) (string, error) {
	if strings.TrimSpace(directory) == "" || !filepath.IsAbs(directory) {
		return "", fmt.Errorf("workspace directory must be absolute")
	}
	real, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return "", fmt.Errorf("resolve workspace: %w", err)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", fmt.Errorf("inspect workspace: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace is not a directory: %s", directory)
	}
	for dir := real; ; dir = filepath.Dir(dir) {
		_, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			out, err := exec.Command("git", "-C", real, "rev-parse", "--show-toplevel").Output()
			if err != nil {
				return "", fmt.Errorf("resolve Git worktree: %w", err)
			}
			root := strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")
			if !filepath.IsAbs(root) {
				return "", fmt.Errorf("invalid worktree root returned by Git")
			}
			root, err = filepath.EvalSymlinks(root)
			if err != nil {
				return "", fmt.Errorf("resolve Git root: %w", err)
			}
			if root != dir {
				return "", fmt.Errorf("workspace does not match the Git worktree root")
			}
			return root, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("inspect Git worktree: %w", err)
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return filepath.Clean(directory), nil
}

// readMarker decodes the single marker format. Initialization and explicit
// migration may read a legacy marker without an ID, but runtime readers may not.
func readMarker(root string) (*Marker, error) {
	data, err := os.ReadFile(filepath.Join(root, Name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w at %s — run mnemo init", ErrNotInitialized, root)
	}
	if err != nil {
		return nil, fmt.Errorf("read .mnemo: %w", err)
	}
	var m *Marker
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("malformed .mnemo: %w", err)
	}
	if m == nil {
		return nil, fmt.Errorf("malformed .mnemo: expected an object")
	}
	if m.ID != "" && !validID(m.ID) {
		return nil, fmt.Errorf("invalid project ID in .mnemo")
	}
	return m, nil
}

func validID(id string) bool {
	return id != "" && strings.TrimSpace(id) == id && strings.IndexFunc(id, unicode.IsControl) < 0
}

func readForInitialization(root string) (*Marker, error) {
	m, err := readMarker(root)
	if errors.Is(err, ErrNotInitialized) {
		return &Marker{Version: 1}, nil
	}
	return m, err
}

// Read reads and validates the marker at an already resolved project root.
func Read(root string) (*Marker, error) {
	m, err := readMarker(root)
	if err != nil {
		return nil, err
	}
	if !validID(m.ID) {
		return nil, fmt.Errorf(".mnemo has no project ID in %s — run mnemo init", root)
	}
	return m, nil
}

// Resolve reads the authoritative marker for an explicit workspace.
func Resolve(directory string) (*Marker, error) {
	root, err := Root(directory)
	if err != nil {
		return nil, err
	}
	return Read(root)
}

// Validate requires the request project to match the workspace marker exactly.
func Validate(project, directory string) error {
	if !validID(project) {
		return fmt.Errorf("project is required and must be a valid ID")
	}
	m, err := Resolve(directory)
	if err != nil {
		return err
	}
	if m.ID != project {
		return fmt.Errorf("project id mismatch — .mnemo has %q but request carries %q", m.ID, project)
	}
	return nil
}

func writeMarker(root string, m *Marker) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, Name), append(data, '\n'), 0644)
}

// EnsureProjectID returns the project UUID from .mnemo. If not set, creates
// a random UUID v4 once, persists it, and returns it. Existing IDs are preserved.
func EnsureProjectID(root string) (string, error) {
	m, err := readForInitialization(root)
	if err != nil {
		return "", err
	}
	if m.ID != "" {
		return m.ID, nil
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("generate project UUID: %w", err)
	}
	m.ID = id.String()
	if err := writeMarker(root, m); err != nil {
		return "", fmt.Errorf("write project ID to .mnemo: %w", err)
	}
	return m.ID, nil
}

// ProjectIDForMigration returns the existing project ID without modifying the marker.
// Legacy projects without an ID receive a deterministic ID only when migration completes.
func ProjectIDForMigration(root string) (string, error) {
	m, err := readForInitialization(root)
	if err != nil {
		return "", err
	}
	if m.ID != "" {
		return m.ID, nil
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve path: %w", err)
	}
	return projectUUIDFromPath(abs), nil
}

// EnsureMarkerWithID writes id into the .mnemo at root, preserving existing
// fields. Creates the file if absent. Used by migrate-projects.
func EnsureMarkerWithID(root, id string) error {
	if !validID(id) {
		return fmt.Errorf("invalid project ID")
	}
	m, err := readForInitialization(root)
	if err != nil {
		return err
	}
	if m.ID == id {
		return nil
	}
	m.ID = id
	return writeMarker(root, m)
}

// AddAgent adds an agent to an initialized marker. Idempotent.
func AddAgent(root, agent string) error {
	m, err := Read(root)
	if err != nil {
		return err
	}
	for _, a := range m.Agents {
		if a == agent {
			return nil
		}
	}
	m.Agents = append(m.Agents, agent)
	return writeMarker(root, m)
}
