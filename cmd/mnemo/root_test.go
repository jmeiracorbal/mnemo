package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
	"github.com/spf13/cobra"
)

func TestRootCommandContainsEveryMenuCommand(t *testing.T) {
	root := newRootCommand()

	want := []string{
		"mcp", "search", "get", "context", "session", "stats", "export", "import",
		"projects", "memories", "extensions", "doctor", "db", "update", "setup", "init", "install-instructions",
		"migrate", "json", "json-merge", "extract-transcript", "version",
	}
	for _, name := range want {
		if findChild(root, name) == nil {
			t.Fatalf("root command %q is missing", name)
		}
	}
}

func TestRootCommandNestedMenu(t *testing.T) {
	root := newRootCommand()
	checks := map[string][]string{
		"db":       {"migrate"},
		"controller": {"serve", "status", "start", "stop", "restart"},
		"extensions": {"list"},
		"setup":    {"status", "print-config", "refresh", "uninstall", "codex", "all"},
		"projects": {"id", "list", "merge", "rename", "prune"},
		"memories": {"list", "review", "mark-reviewed", "mark-stale", "supersede", "consolidate-topic"},
		"session":  {"exists", "obs-count", "project-obs-count"},
	}
	for parentName, children := range checks {
		parent, _, err := root.Find([]string{parentName})
		if err != nil {
			t.Fatalf("find %s: %v", parentName, err)
		}
		for _, childName := range children {
			if parent.CommandPath() == "" || findChild(parent, childName) == nil {
				t.Errorf("nested command %s %s is missing", parentName, childName)
			}
		}
	}
}

func TestLeafHelpIsGeneratedWithoutOpeningStore(t *testing.T) {
	root := newRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"get", "--help"})

	if err := root.Execute(); err != nil {
		t.Fatalf("help failed: %v", err)
	}
	if !strings.Contains(out.String(), "Read an observation") || !strings.Contains(out.String(), "mnemo get") {
		t.Fatalf("unexpected generated help:\n%s", out.String())
	}
}

func TestAllMenuNodesHaveHelp(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cmd.Name() == "completion" {
			return
		}
		child := newRootCommand()
		var out bytes.Buffer
		child.SetOut(&out)
		child.SetErr(&out)
		args := strings.Fields(cmd.CommandPath())[1:]
		args = append(args, "--help")
		child.SetArgs(args)
		if err := child.Execute(); err != nil {
			t.Errorf("help failed for %s: %v", cmd.CommandPath(), err)
		}
		for _, nested := range cmd.Commands() {
			walk(nested)
		}
	}
	walk(newRootCommand())
}

func findChild(parent *cobra.Command, name string) *cobra.Command {
	for _, child := range parent.Commands() {
		if child.Name() == name {
			return child
		}
	}
	return nil
}

func TestProjectIDCommandReadsOnlyExplicitWorkspace(t *testing.T) {
	dir := t.TempDir()
	run := func(directory string) (string, error) {
		t.Helper()
		root := newRootCommand()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs([]string{"projects", "id", directory})
		err := root.Execute()
		return strings.TrimSpace(out.String()), err
	}
	if out, err := run(dir); !errors.Is(err, projectmarker.ErrNotInitialized) || out != "" {
		t.Fatalf("inactive project output=%q err=%v", out, err)
	}
	if err := os.WriteFile(filepath.Join(dir, projectmarker.Name), []byte(`{"id":"test-project"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(dir); err != nil || out != "test-project" {
		t.Fatalf("project ID output=%q err=%v", out, err)
	}
	if out, err := run("."); err == nil || out != "" {
		t.Fatalf("relative directory output=%q err=%v", out, err)
	}
}

func TestProjectCommandsRejectUnsafeArgumentsBeforeControllerAccess(t *testing.T) {
	for _, args := range [][]string{
		{"projects"},
		{"projects", "unknown"},
		{"projects", "prune", "--id=project"},
		{"projects", "rename", "--id=project", "--name=Name", "--yes", "--dry-run"},
		{"projects", "merge", "--from=one", "--from=two", "--to=three", "--yes"},
	} {
		root := newRootCommand()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatalf("unsafe project invocation succeeded: %v", args)
		}
	}
}
