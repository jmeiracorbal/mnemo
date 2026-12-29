package domain

import "testing"

func TestExecutionKeysRemainStable(t *testing.T) {
	cases := []struct {
		agent   string
		project string
		native  string
		want    string
	}{
		{"codex", "project-codex", "codex-session", "d35459bf7e66fce2fc9be610afe5ac283ccebdea92d0d764fd40424ec943e3dc"},
		{"claudecode", "project-claude", "claude-session", "5d71b91a4702cb6d9d60208e0bb64a868216e6db4d56db26dc7ca46018caa6ad"},
		{"cursor", "project-cursor", "conversation-1", "f22fac9b34f0d6f9b687824e0441cba06f17c7c9d2ffb0c6deff5418cffa6341"},
		{"opencode", "project-opencode", "opencode-1", "01470ab095fbaa0643282603b401f674c1cb7d3a126de31e1e1324ef7a5ad7b3"},
		{"pi", "project-pi", "pi-1", "3d3df5c8a8ae7b360a12a69270211896a1fb7184232fb98f6af584991cc50364"},
	}
	for _, tc := range cases {
		t.Run(tc.agent, func(t *testing.T) {
			got, err := NewExecutionIdentity(tc.agent, tc.project, tc.native)
			if err != nil {
				t.Fatal(err)
			}
			if got.Execution != tc.want || got.Agent != tc.agent || got.Project != tc.project || got.NativeID != tc.native {
				t.Fatalf("execution identity changed: %+v", got)
			}
		})
	}
}

func TestExecutionIdentityIsIndependentOfAgentRegistry(t *testing.T) {
	first, err := NewExecutionIdentity("external-agent", "project", "native")
	if err != nil || len(first.Execution) != 64 {
		t.Fatalf("explicit execution identity: %+v (%v)", first, err)
	}
	for _, values := range [][3]string{
		{"another-agent", "project", "native"},
		{"external-agent", "other-project", "native"},
		{"external-agent", "project", "other-native"},
	} {
		got, err := NewExecutionIdentity(values[0], values[1], values[2])
		if err != nil || got.Execution == first.Execution {
			t.Fatalf("execution namespace collision: %+v (%v)", got, err)
		}
	}
	for _, values := range [][3]string{
		{"", "project", "native"}, {"agent", "", "native"}, {"agent", "project", ""},
		{"agent\x00project", "project", "native"}, {"agent", "project\x00native", "native"},
		{"agent", "project", "native\x00"},
	} {
		if _, err := NewExecutionIdentity(values[0], values[1], values[2]); err == nil {
			t.Fatalf("invalid execution identity accepted: %q", values)
		}
	}
}
