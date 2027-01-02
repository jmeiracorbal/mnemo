package main

import (
	"strings"
	"testing"
)

func TestParseSearchArgsPreservesPublicProjectFilters(t *testing.T) {
	value, err := parseSearchArgs([]string{
		"architecture", "--project=project-1", "--type=decision",
		"--scope=project", "--limit=7",
	})
	if err != nil { t.Fatal(err) }
	if value.Query != "architecture" || value.ProjectID != "project-1" ||
		value.Type != "decision" || value.Scope != "project" || value.Limit != 7 {
		t.Fatalf("CLI search did not preserve documented options: %+v", value)
	}
	for _, args := range [][]string{
		{}, {"--project=project-1"}, {"topic", "--unknown=value"},
		{"topic", "--limit=0"}, {"topic", "--limit=not-a-number"},
	} {
		if _, err := parseSearchArgs(args); err == nil {
			t.Fatalf("invalid search syntax accepted: %q", strings.Join(args, " "))
		}
	}
}

func TestParseSearchProvenanceFlags(t *testing.T) {
	input, err := parseSearchArgs([]string{"architecture","--agent=cursor","--source=mcp","--tool=mem_save","--model=model","--mcp-client=client"})
	if err != nil || input.Provenance == nil {
		t.Fatalf("missing provenance: %+v (%v)",input,err)
	}
	f := input.Provenance
	if f.AgentID != "cursor" || f.SourceKindID != "mcp" || f.ToolID != "mem_save" || f.ModelID != "model" || f.MCPClientID != "client" {
		t.Fatalf("incorrect provenance: %+v",f)
	}
	for _, args := range [][]string{{"topic","--agent="},{"topic","--source= mcp"},{"topic","--agent=cursor","--agent=codex"}} {
		if _, err := parseSearchArgs(args); err == nil {
			t.Fatalf("accepted invalid flags: %v",args)
		}
	}
}
