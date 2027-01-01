package main

import "testing"

func TestParseProjectPruneRequiresExplicitSelectionAndMode(t *testing.T) {
	for _, args := range [][]string{
		{}, {"--id=project"}, {"--yes"}, {"--id=project", "--path=/tmp/project", "--yes"},
		{"--id=project", "--dry-run", "--yes"}, {"--id=project", "--id=other", "--yes"},
		{"--id=", "--path=/tmp/project", "--yes"},
	} {
		var opts projectSelectionOptions
		if err := opts.parse(args, nil); err == nil {
			t.Fatalf("unsafe prune arguments accepted: %v", args)
		}
	}
	for _, args := range [][]string{
		{"--id=project", "--dry-run"}, {"--path=/tmp/project", "--yes", "--json"},
	} {
		var opts projectSelectionOptions
		if err := opts.parse(args, nil); err != nil {
			t.Fatalf("explicit prune arguments rejected: %v (%v)", args, err)
		}
	}
}
