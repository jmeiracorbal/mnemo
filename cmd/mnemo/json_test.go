package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestJSONCommandRejectsMalformedInput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"", "{", "{} {}", "{\"cwd\":"} {
		cmd := exec.Command(exe, "json", "cwd")
		cmd.Env = append(os.Environ(), "MNEMO_TEST_RUN_MAIN=1", "HOME="+t.TempDir())
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "invalid JSON input") {
			t.Fatalf("malformed input %q was accepted: %s (%v)", input, out, err)
		}
	}
}
