package store_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestPublicObservationProvenanceFilters(t *testing.T) {
	_, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	create := func(project, name string, p protocol.Provenance) protocol.ResourceRef {
		t.Helper()
		ref, err := api.Create(ctx, "filter-"+name, protocol.ObservationCreateInput{
			ProjectID: project, Type: "decision", Title: "architecture "+name,
			Content: "architecture "+name, Provenance: p, Mode: protocol.CreateStrict,
			Tags: []string{"design"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	p := protocol.Provenance{AgentID:"cursor", SourceKindID:"mcp", ToolID:"mem_save", ModelID:"model", MCPClientID:"client"}
	first := create("owner","first",p)
	second := create("alias","second",p)
	foreign := create("foreign","foreign",p)
	other := p
	other.ModelID = "other"
	create("owner","wrong-model",other)
	create("owner","missing",protocol.Provenance{})
	create("owner","unknown",protocol.Provenance{AgentID:"unknown"})
	if _, err := api.MergeProjects(ctx,"filter-merge",protocol.ProjectPairInput{From:"alias",To:"owner"}); err != nil {
		t.Fatal(err)
	}
	filter := &protocol.ProvenanceFilter{AgentID:"cursor", SourceKindID:"mcp", ToolID:"mem_save", ModelID:"model", MCPClientID:"client"}
	for _, query := range []string{"","architecture"} {
		results, err := api.Search(ctx,protocol.ObservationSearchInput{ProjectID:"owner",Query:query,Tags:[]string{"design"},Provenance:filter,Limit:1})
		if err != nil || len(results)!=1 || (results[0].Observation.Ref.SyncID!=first.SyncID && results[0].Observation.Ref.SyncID!=second.SyncID) {
			t.Fatalf("search %q did not apply filters before limit: %+v (%v)",query,results,err)
		}
		results, err = api.Search(ctx,protocol.ObservationSearchInput{ProjectID:"owner",Query:query,Provenance:filter})
		if err != nil || len(results)!=2 {
			t.Fatalf("search %q did not isolate owner: %+v (%v)",query,results,err)
		}
		for _, match := range results {
			if match.Observation.Ref.ProjectID!="owner" || match.Observation.Ref.SyncID==foreign.SyncID {
				t.Fatalf("foreign result: %+v",match)
			}
		}
	}
	input := protocol.ObservationListInput{ProjectID:"alias",Provenance:filter,Tags:[]string{"design"},Limit:1}
	page, err := api.ListObservations(ctx,input)
	if err != nil || page.TotalCount!=2 || len(page.Observations)!=1 || page.NextCursor=="" || page.Observations[0].Ref.ProjectID!="alias" {
		t.Fatalf("first page: %+v (%v)",page,err)
	}
	wrong := input
	wrong.Cursor = page.NextCursor
	wrong.Provenance = &protocol.ProvenanceFilter{AgentID:"cursor"}
	_, err = api.ListObservations(ctx,wrong)
	extensionCode(t,err,protocol.CodeInvalidRequest)
	input.Cursor = page.NextCursor
	next, err := api.ListObservations(ctx,input)
	if err != nil || next.TotalCount!=2 || len(next.Observations)!=1 || next.NextCursor!="" || next.Observations[0].Ref==page.Observations[0].Ref {
		t.Fatalf("continuation: %+v (%v)",next,err)
	}
	for _, tc := range []struct{ filter *protocol.ProvenanceFilter; count int64 }{
		{nil,5},{&protocol.ProvenanceFilter{},5},{&protocol.ProvenanceFilter{AgentID:"unknown"},1},{&protocol.ProvenanceFilter{AgentID:"nonexistent"},0},
	} {
		t.Run(fmt.Sprint(tc.filter),func(t *testing.T){
			page,err:=api.ListObservations(ctx,protocol.ObservationListInput{ProjectID:"owner",Provenance:tc.filter})
			if err!=nil || page.TotalCount!=tc.count || int64(len(page.Observations))!=tc.count {
				t.Fatalf("filter %+v returned %+v (%v)",tc.filter,page,err)
			}
		})
	}
	// Both search paths must distinguish unrestricted queries from an
	// effective filter that resolves to an empty catalog identity set.
	for _, query := range []string{"", "architecture"} {
		for _, tc := range []struct {
			filter *protocol.ProvenanceFilter
			count int
		}{
			{nil, 5},
			{&protocol.ProvenanceFilter{}, 5},
			{&protocol.ProvenanceFilter{AgentID:"unknown"}, 1},
			{&protocol.ProvenanceFilter{AgentID:"nonexistent"}, 0},
		} {
			results, err := api.Search(ctx, protocol.ObservationSearchInput{ProjectID:"owner",Query:query,Provenance:tc.filter})
			if err != nil || len(results) != tc.count {
				t.Fatalf("search %q filter %+v: %+v (%v)", query, tc.filter, results, err)
			}
		}
	}
	invalid := &protocol.ProvenanceFilter{AgentID:" cursor"}
	_,err=api.ListObservations(ctx,protocol.ObservationListInput{Provenance:invalid})
	extensionCode(t,err,protocol.CodeInvalidRequest)
	_,err=api.Search(ctx,protocol.ObservationSearchInput{Provenance:invalid})
	extensionCode(t,err,protocol.CodeInvalidRequest)
}
