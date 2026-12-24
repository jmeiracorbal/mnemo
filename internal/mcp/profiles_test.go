package mcp

import "testing"

func TestToolProfilesMatchRegisteredTools(t *testing.T) {
	all, err := NewServerWithTools(nil, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	registered := all.ListTools()
	classified := make(map[string]string, len(registered))

	for name, expected := range Profiles {
		t.Run(name, func(t *testing.T) {
			if len(expected) == 0 {
				t.Fatal("profile is empty")
			}
			srv, err := NewServerWithTools(nil, "test", ResolveTools(name))
			if err != nil {
				t.Fatal(err)
			}
			actual := srv.ListTools()
			if len(actual) != len(expected) {
				t.Errorf("registered %d tools, want %d", len(actual), len(expected))
			}
			for tool := range expected {
				if _, ok := actual[tool]; !ok {
					t.Errorf("profile tool %q is not registered", tool)
				}
				if previous, ok := classified[tool]; ok {
					t.Errorf("tool %q belongs to both %q and %q", tool, previous, name)
				}
				classified[tool] = name
			}
			for tool := range actual {
				if !expected[tool] {
					t.Errorf("unexpected registered tool %q", tool)
				}
			}
		})
	}

	for tool := range registered {
		if _, ok := classified[tool]; !ok {
			t.Errorf("registered tool %q has no profile", tool)
		}
	}
	for tool := range classified {
		if _, ok := registered[tool]; !ok {
			t.Errorf("profile tool %q is missing from the full registry", tool)
		}
	}
}
