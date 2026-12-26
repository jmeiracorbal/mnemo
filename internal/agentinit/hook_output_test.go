package agentinit

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStopHooksDoNotEmitZeroMemoryWarning(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test filename")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	for _, path := range []string{
		"scripts/codex/hooks/stop.sh",
		"scripts/cursor/hooks/stop.sh",
	} {
		t.Run(path, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(repoRoot, path))
			if err != nil {
				t.Fatalf("read hook: %v", err)
			}
			if strings.Contains(string(content), "session ended with 0 memories saved") ||
				strings.Contains(string(content), "project-obs-count") {
				t.Fatalf("%s should end sessions silently when no memories were captured", path)
			}
		})
	}
}

func TestCursorContextHookRequiresExplicitWorkspace(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test filename")
	}
	hook := filepath.Join(filepath.Dir(filename), "..", "..", "scripts", "cursor", "hooks", "before-submit-prompt.sh")
	cwd := t.TempDir()
	workspace := t.TempDir()
	for _, root := range []string{cwd, workspace} {
		if err := os.WriteFile(filepath.Join(root, ".mnemo"), []byte(`{"id":"test-project"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	// Stub only the CLI boundary. A context call produces observable output
	// even if the hook incorrectly selects the process's working directory.
	stub := `#!/bin/bash
case "$*" in
  "json workspace_roots 0") printf '%s' "$MNEMO_TEST_WORKSPACE" ;;
  "json prompt") printf 'short' ;;
  "projects id "*) [[ "$3" = /* && -d "$3" ]] || exit 1; printf 'test-project' ;;
  "context test-project") printf 'probe context' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "mnemo"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		workspace string
		want      bool
	}{
		{name: "missing"},
		{name: "relative", workspace: "."},
		{name: "nonexistent", workspace: filepath.Join(workspace, "missing")},
		{name: "explicit", workspace: workspace, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("/bin/bash", hook)
			cmd.Dir = cwd
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "MNEMO_TEST_WORKSPACE="+tc.workspace)
			cmd.Stdin = strings.NewReader("{}")
			out, err := cmd.CombinedOutput()
			if tc.want {
				if err != nil {
					t.Fatalf("run hook: %v: %s", err, out)
				}
				if !strings.Contains(string(out), "probe context") {
					t.Fatalf("explicit workspace did not recover context: %q", out)
				}
			} else if len(out) != 0 {
				t.Fatalf("invalid workspace recovered context: %q", out)
			}
		})
	}
}
