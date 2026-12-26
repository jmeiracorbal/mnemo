package agentinit

import (
	"encoding/json"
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
			} else if tc.workspace == "" {
				if err != nil || len(out) != 0 {
					t.Fatalf("workspace-free hook must stay inactive: %q (%v)", out, err)
				}
			} else if err == nil || !strings.Contains(string(out), "Project marker resolution failed") || strings.Contains(string(out), "probe context") {
				t.Fatalf("invalid workspace was not reported safely: %q (%v)", out, err)
			}
		})
	}
}

func TestContextHooksReportFailuresWithoutSuccessfulActivation(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test filename")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	bin := t.TempDir()
	workspace := t.TempDir()
	// The production scripts run unchanged; only the Mnemo executable is
	// replaced. Deliberately include a private error detail and partial output.
	stub := `#!/bin/bash
case "$*" in
  "json session_id") printf 'native-session' ;;
  "json cwd"|"json workspace_roots 0") printf '%s' "$MNEMO_TEST_WORKSPACE" ;;
  "json prompt") printf 'search for an existing memory about the project' ;;
  "projects id "*) case "$MNEMO_TEST_MODE" in
      inactive) exit 3 ;;
      marker) echo 'PRIVATE-ERROR' >&2; exit 1 ;;
      *) printf 'test-project' ;;
    esac ;;
  "context test-project") if [ "$MNEMO_TEST_MODE" = context ]; then
      printf 'PARTIAL-CONTEXT'; echo 'PRIVATE-ERROR' >&2; exit 1
    fi
    printf 'probe context' ;;
  "search "*)
    [ "$3" = "--project=test-project" ] && [ "$4" = "--limit=3" ] || exit 9
    if [ "$MNEMO_TEST_MODE" = search ]; then
      printf 'PARTIAL-CONTEXT'; echo 'PRIVATE-ERROR' >&2; exit 1
    fi
    printf 'No memories found for query' ;;
  *) exit 9 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "mnemo"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{
		"scripts/claudecode/hooks/session-start.sh",
		"scripts/claudecode/hooks/post-compact-resume.sh",
		"scripts/codex/hooks/session-start.sh",
		"scripts/cursor/hooks/before-submit-prompt.sh",
	} {
		t.Run(hook, func(t *testing.T) {
			modes := []string{"inactive", "marker", "context", "ok", "missing-protocol"}
			if strings.Contains(hook, "/cursor/") {
				modes = []string{"inactive", "marker", "context", "ok"}
			}
			if strings.Contains(hook, "/cursor/") {
				modes = append(modes, "search")
			}
			for _, mode := range modes {
				t.Run(mode, func(t *testing.T) {
					hookPath := filepath.Join(repoRoot, hook)
					if mode == "missing-protocol" {
						data, err := os.ReadFile(hookPath)
						if err != nil {
							t.Fatal(err)
						}
						hookPath = filepath.Join(t.TempDir(), filepath.Base(hookPath))
						if err := os.WriteFile(hookPath, data, 0700); err != nil {
							t.Fatal(err)
						}
					}
					cmd := exec.Command("/bin/bash", hookPath)
					cmd.Env = append(os.Environ(),
						"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
						"MNEMO_TEST_MODE="+mode, "MNEMO_TEST_WORKSPACE="+workspace)
					cmd.Stdin = strings.NewReader("{}")
					out, err := cmd.CombinedOutput()
					got := string(out)
					switch mode {
					case "inactive":
						if err != nil || strings.Contains(got, "mnemo doctor") || strings.Contains(got, "probe context") {
							t.Fatalf("inactive project treated as failure or success: %q (%v)", got, err)
						}
					case "ok":
						if err != nil || !strings.Contains(got, "probe context") || strings.Contains(got, "mnemo doctor") || strings.Contains(got, "Relevant memories for this prompt") {
							t.Fatalf("valid context was not recovered: %q (%v)", got, err)
						}
					default:
						if !strings.Contains(got, "mnemo doctor") || strings.Contains(got, "PRIVATE-ERROR") || strings.Contains(got, "PARTIAL-CONTEXT") || strings.Contains(got, "probe context") ||
							strings.Contains(got, "Memory context retrieved") || strings.Contains(got, "Context restored") || strings.Contains(got, "Project context (") {
							t.Fatalf("failure masked or private data disclosed: %q (%v)", got, err)
						}
						if strings.Contains(hook, "/codex/") {
							var result struct {
								Continue      bool   `json:"continue"`
								SystemMessage string `json:"systemMessage"`
							}
							if err != nil || json.Unmarshal(out, &result) != nil || !result.Continue || result.SystemMessage == "" {
								t.Fatalf("Codex did not emit a non-blocking warning: %q (%v)", got, err)
							}
						} else if err == nil {
							t.Fatalf("hook reported successful exit on failure: %q", got)
						}
					}
				})
			}
		})
	}
}
