package main

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/spf13/cobra"
)

type observationListFixture struct {
	inputs []protocol.ObservationListInput
	pages  []protocol.ObservationListOutput
}

func (f *observationListFixture) ListObservations(_ context.Context, input protocol.ObservationListInput) (protocol.ObservationListOutput, error) {
	f.inputs = append(f.inputs, input)
	if len(f.pages) == 0 {
		return protocol.ObservationListOutput{Observations: []protocol.Observation{}}, nil
	}
	page := f.pages[0]
	f.pages = f.pages[1:]
	return page, nil
}

func (f *observationListFixture) ListProjects(context.Context) ([]protocol.ProjectSummary, error) {
	return []protocol.ProjectSummary{{ID: "stock", Name: "Inventory"}}, nil
}

func (f *observationListFixture) ListExtensionSchemas(context.Context) ([]protocol.ExtensionSchema, error) {
	return []protocol.ExtensionSchema{
		{Namespace: "inventory", Version: 1, Fields: map[string]protocol.ExtensionField{
			"quantity": {Kind: protocol.FieldInteger, Indexed: true},
			"status":   {Kind: protocol.FieldString, Indexed: true},
			"private":  {Kind: protocol.FieldString},
		}},
		{Namespace: "inventory", Version: 2, Fields: map[string]protocol.ExtensionField{
			"quantity": {Kind: protocol.FieldInteger, Indexed: true},
			"status":   {Kind: protocol.FieldString, Indexed: true},
			"private":  {Kind: protocol.FieldString},
			"active":   {Kind: protocol.FieldBoolean, Indexed: true},
		}},
	}, nil
}

func listTestCommand(f *observationListFixture, terminal bool) *cobra.Command {
	cmd := newObservationListCommand(func() (observationListBackend, error) { return f, nil }, func(*cobra.Command) bool { return terminal })
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetOut(&bytes.Buffer{})
	return cmd
}

func TestObservationListExplicitFlags(t *testing.T) {
	f := &observationListFixture{}
	cmd := listTestCommand(f, false)
	cmd.SetArgs([]string{
		"--project", "stock", "--type", "asset", "--limit", "20",
		"--extension", "inventory", "--field", "quantity", "--min", "9007199254740993", "--max", "9007199254740995",
		"--extension", "inventory", "--version", "2", "--field", "status", "--value", "active", "--value", "pending",
		"--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(f.inputs) != 1 {
		t.Fatalf("unexpected requests: %+v", f.inputs)
	}
	want := protocol.ObservationListInput{ProjectID: "stock", Type: "asset", Limit: 20, ExtensionFilters: []protocol.ExtensionFilter{
		{Namespace: "inventory", Field: "quantity", Operator: protocol.FilterGreaterEqual, Value: json.RawMessage("9007199254740993")},
		{Namespace: "inventory", Field: "quantity", Operator: protocol.FilterLessEqual, Value: json.RawMessage("9007199254740995")},
		{Namespace: "inventory", Version: 2, Field: "status", Operator: protocol.FilterIn, Values: []json.RawMessage{json.RawMessage(`"active"`), json.RawMessage(`"pending"`)}},
	}}
	if !reflect.DeepEqual(f.inputs[0], want) {
		t.Fatalf("input = %+v, want %+v", f.inputs[0], want)
	}
}

func TestObservationListInteractive(t *testing.T) {
	f := &observationListFixture{pages: []protocol.ObservationListOutput{{TotalCount: 2, NextCursor: "next"}, {TotalCount: 2}}}
	cmd := listTestCommand(f, true)
	cmd.SetArgs([]string{})
	// Project, type, scope, extension, all versions, quantity, at least,
	// value, no more filters, page size, next page.
	cmd.SetIn(strings.NewReader("2\nasset\n\n2\n\n2\n3\n10\n\n5\n2\n"))
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(f.inputs) != 2 || f.inputs[0].ProjectID != "stock" || f.inputs[0].Limit != 5 || f.inputs[1].Cursor != "next" {
		t.Fatalf("unexpected inputs: %+v", f.inputs)
	}
	want := []protocol.ExtensionFilter{{Namespace: "inventory", Field: "quantity", Operator: protocol.FilterGreaterEqual, Value: json.RawMessage("10")}}
	if !reflect.DeepEqual(f.inputs[0].ExtensionFilters, want) || !reflect.DeepEqual(f.inputs[1].ExtensionFilters, want) {
		t.Fatalf("unexpected filters: %+v", f.inputs)
	}
	if strings.Contains(out.String(), "private") || !strings.Contains(out.String(), "Inventory (stock)") {
		t.Fatalf("unexpected assistant output: %s", out.String())
	}
}

func TestObservationListRejectsInvalidInput(t *testing.T) {
	for _, args := range [][]string{
		{}, {"{}"}, {"--field", "quantity"},
		{"--extension", "inventory", "--field", "private", "--value", "secret"},
		{"--extension", "inventory", "--field", "quantity", "--value", "not a number"},
		{"--extension", "inventory", "--version", "1", "--field", "active", "--value", "true"},
		{"--extension", "inventory", "--field", "active", "--min", "true"},
		{"--extension", "inventory", "--field", "quantity"},
		{"--all", "--project", "stock"}, {"--limit", "0"},
	} {
		f := &observationListFixture{}
		cmd := listTestCommand(f, false)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil || len(f.inputs) != 0 {
			t.Fatalf("accepted invalid input %v: %v, requests %+v", args, err, f.inputs)
		}
	}
}

func TestObservationListCompletions(t *testing.T) {
	f := &observationListFixture{}
	cmd := listTestCommand(f, false)
	if err := cmd.ParseFlags([]string{"--extension", "inventory", "--version", "1"}); err != nil {
		t.Fatal(err)
	}
	complete, ok := cmd.GetFlagCompletionFunc("field")
	if !ok {
		t.Fatal("missing field completion")
	}
	got, directive := complete(cmd, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp || !reflect.DeepEqual(got, []string{"quantity", "status"}) {
		t.Fatalf("unexpected completions: %v (%v)", got, directive)
	}
}

func TestObservationListProvenanceFlags(t *testing.T) {
	f := &observationListFixture{}
	cmd := listTestCommand(f,false)
	cmd.SetArgs([]string{"--project=stock","--agent=cursor","--source=mcp","--tool=mem_save","--model=model","--mcp-client=client","--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	want := protocol.ProvenanceFilter{AgentID:"cursor",SourceKindID:"mcp",ToolID:"mem_save",ModelID:"model",MCPClientID:"client"}
	if len(f.inputs) != 1 || f.inputs[0].Provenance == nil || *f.inputs[0].Provenance != want {
		t.Fatalf("incorrect list filter: %+v",f.inputs)
	}
	for _, args := range [][]string{{"--agent="}, {"--source= mcp"}, {"--agent=cursor", "--agent=codex"}} {
		bad := &observationListFixture{}
		cmd := listTestCommand(bad,false)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil || len(bad.inputs) != 0 {
			t.Fatalf("invalid filter reached controller: %v (%v)", args, err)
		}
	}
}
