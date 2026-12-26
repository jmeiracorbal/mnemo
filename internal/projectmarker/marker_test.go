package projectmarker

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func TestProjectIDForMigrationPreservesExistingMarker(t *testing.T) {
	root := t.TempDir()
	marker := "{\n  \"version\": 1,\n  \"id\": \"existing-project-id\",\n  \"agents\": [\"cursor\"]\n}\n"
	path := filepath.Join(root, ".mnemo")
	if err := os.WriteFile(path, []byte(marker), 0644); err != nil {
		t.Fatal(err)
	}
	id, err := ProjectIDForMigration(root)
	if err != nil {
		t.Fatal(err)
	}
	if id != "existing-project-id" {
		t.Fatalf("migration changed project ID: %q", id)
	}
	if err := EnsureMarkerWithID(root, id); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != marker {
		t.Fatalf("existing marker was rewritten: %q", got)
	}
}

func TestProjectIDForMigrationDerivesIDOnlyForLegacyMarkers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		marker string
	}{
		{name: "missing marker"},
		{name: "marker without ID", marker: "{\"version\":1,\"agents\":[\"codex\"]}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, ".mnemo")
			if tc.marker != "" {
				if err := os.WriteFile(path, []byte(tc.marker), 0644); err != nil {
					t.Fatal(err)
				}
			}
			id, err := ProjectIDForMigration(root)
			if err != nil {
				t.Fatal(err)
			}
			if expected := projectUUIDFromPath(root); id != expected {
				t.Fatalf("wrong derived ID: got %s want %s", id, expected)
			}
			got, err := os.ReadFile(path)
			if tc.marker == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("migration ID lookup created marker: %v", err)
				}
			} else if err != nil || string(got) != tc.marker {
				t.Fatalf("migration ID lookup mutated legacy marker: %q, %v", got, err)
			}
		})
	}
}

func TestProjectIDForMigrationRejectsMalformedMarker(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".mnemo"), []byte("{invalid"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectIDForMigration(root); err == nil {
		t.Fatal("expected malformed marker error")
	}
}

func TestEnsureProjectIDGeneratesRandomStableUUID(t *testing.T) {
	root := t.TempDir()
	first, err := EnsureProjectID(root)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := uuid.Parse(first)
	if err != nil || parsed.Version() != uuid.Version(4) {
		t.Fatalf("project id must be random UUID v4: %q %v", first, err)
	}
	again, err := EnsureProjectID(root)
	if err != nil || again != first {
		t.Fatalf("existing project id changed: %q -> %q (%v)", first, again, err)
	}
	another, err := EnsureProjectID(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if another == first {
		t.Fatal("independent projects received the same id")
	}
}

func TestEnsureProjectIDPreservesExistingValue(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".mnemo")
	content := "{\"version\":1,\"id\":\"00000000-0000-5000-8000-000000000001\",\"agents\":[\"codex\"]}\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := EnsureProjectID(root)
	if err != nil || got != "00000000-0000-5000-8000-000000000001" {
		t.Fatalf("existing id was not preserved: %s %v", got, err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || string(actual) != content {
		t.Fatalf("marker was unexpectedly rewritten: %q %v", actual, err)
	}
}

func TestResolveRequiresExplicitWorkspaceAndValidMarker(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, Name)
	if _, err := Resolve(root); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("absent marker: %v", err)
	}
	for _, data := range []string{`null`, `{}`, `{"id":""}`, `{"id":" "}`, `{"id":" project"}`, `{"id":42}`, `{"id":"a\nb"}`, `{invalid`} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
		if _, err := Resolve(root); err == nil || errors.Is(err, ErrNotInitialized) {
			t.Fatalf("invalid marker %s: %v", data, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"id":"canonical-project"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Validate("canonical-project", root); err != nil {
		t.Fatal(err)
	}
	if err := Validate("other", root); err == nil {
		t.Fatal("mismatched project accepted")
	}
	for _, dir := range []string{"", ".", filepath.Join(root, "absent"), path} {
		if _, err := Resolve(dir); err == nil || errors.Is(err, ErrNotInitialized) {
			t.Fatalf("invalid workspace %q: %v", dir, err)
		}
	}
}

func TestGitRootOwnsProjectMarker(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	sub := filepath.Join(root, "nested")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	for dir, id := range map[string]string{root: "root-project", sub: "rogue-project"} {
		if err := os.WriteFile(filepath.Join(dir, Name), []byte(`{"id":"`+id+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	}
	if err := Validate("root-project", sub); err != nil {
		t.Fatal(err)
	}
	if err := Validate("rogue-project", sub); err == nil {
		t.Fatal("subdirectory marker bypassed Git root")
	}
	if err := os.Remove(filepath.Join(root, Name)); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(sub); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("missing root marker: %v", err)
	}
	// A broken Git discovery must not turn a repository into a non-Git workspace.
	t.Setenv("PATH", t.TempDir())
	if _, err := Resolve(sub); err == nil || errors.Is(err, ErrNotInitialized) {
		t.Fatalf("Git failure: %v", err)
	}
}

func TestNonGitWorkspaceDoesNotSearchParentMarkers(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, Name), []byte(`{"id":"parent-project"}`), 0600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "workspace")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(sub); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("unexpected parent resolution: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, Name), []byte(`{"id":"local-project"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Validate("local-project", sub); err != nil {
		t.Fatal(err)
	}
}
