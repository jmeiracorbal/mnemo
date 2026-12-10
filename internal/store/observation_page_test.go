package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestStructuredObservationPages(t *testing.T) {
	const definitions = `[[extensions.records]]
version = 1
[extensions.records.fields.priority]
kind = "integer"
indexed = true
[extensions.records.fields.status]
kind = "string"
indexed = true
[[extensions.records]]
version = 2
[extensions.records.fields.priority]
kind = "integer"
indexed = true
[extensions.records.fields.status]
kind = "string"
indexed = true
[extensions.records.fields.active]
kind = "boolean"
indexed = true
`
	_, api, _ := newProtocolFixtureWithConfig(t, definitions)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for i := 0; i < 27; i++ {
		id := fmt.Sprintf("record-%02d", i)
		version := int64(i%2+1)
		_, err := api.Create(ctx, id, protocol.ObservationCreateInput{
			ProjectID: "page-project", Type: "asset", Title: id, Content: id,
			Extensions: protocol.Extensions{"records": {Version: version, Fields: map[string]json.RawMessage{
				"priority": json.RawMessage(fmt.Sprint(int64(9007199254740990)+int64(i))),
				"status": json.RawMessage(`"open"`),
			}}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	input := protocol.ObservationListInput{ProjectID: "page-project", Type: "asset", Limit: 5}
	seen := map[protocol.ResourceRef]bool{}
	lastCreated, lastRef := "", ""
	for {
		page, err := api.ListObservations(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		if page.TotalCount != 27 || len(page.Observations) == 0 || len(page.Observations) > 5 {
			t.Fatalf("unexpected page: %+v", page)
		}
		for _, obs := range page.Observations {
			if seen[obs.Ref] || (lastCreated != "" && (obs.CreatedAt > lastCreated || (obs.CreatedAt == lastCreated && obs.Ref.SyncID >= lastRef))) {
				t.Fatalf("invalid order or repeated observation: %+v", obs)
			}
			lastCreated, lastRef = obs.CreatedAt, obs.Ref.SyncID
			seen[obs.Ref] = true
		}
		if page.NextCursor == "" {
			break
		}
		if input.Cursor == "" {
			wrong := input
			wrong.ProjectID, wrong.Cursor = "other-project", page.NextCursor
			_, err := api.ListObservations(ctx, wrong)
			extensionCode(t, err, protocol.CodeInvalidRequest)
		}
		input.Cursor = page.NextCursor
		if len(seen) > 27 {
			t.Fatal("pagination did not terminate")
		}
	}
	if len(seen) != 27 {
		t.Fatalf("enumerated %d records", len(seen))
	}
	rangeInput := protocol.ObservationListInput{ProjectID: "page-project", ExtensionFilters: []protocol.ExtensionFilter{
		{Namespace: "records", Field: "priority", Operator: protocol.FilterGreaterEqual, Value: json.RawMessage("9007199254740993")},
		{Namespace: "records", Field: "priority", Operator: protocol.FilterLess, Value: json.RawMessage("9007199254740995")},
		{Namespace: "records", Field: "status", Operator: protocol.FilterIn, Values: []json.RawMessage{json.RawMessage(`"open"`), json.RawMessage(`"closed"`)}},
	}}
	page, err := api.ListObservations(ctx, rangeInput)
	if err != nil || page.TotalCount != 2 || len(page.Observations) != 2 || page.NextCursor != "" {
		t.Fatalf("typed filters: %+v %v", page, err)
	}
	empty, err := api.ListObservations(ctx, protocol.ObservationListInput{ProjectID: "page-project", CreatedBefore: "2000-01-01T00:00:00Z"})
	if err != nil || empty.TotalCount != 0 || len(empty.Observations) != 0 || empty.NextCursor != "" {
		t.Fatalf("empty page: %+v %v", empty, err)
	}
	for _, invalid := range []protocol.ObservationListInput{
		{Cursor: "not-a-cursor"}, {Limit: -1}, {Limit: 1000}, {Scope: "invalid"},
		{CreatedFrom: "yesterday"},
		{ProjectID: "page-project", ExtensionFilters: []protocol.ExtensionFilter{{Namespace: "records", Field: "active", Operator: protocol.FilterGreater, Value: json.RawMessage("true")}}},
		{ProjectID: "page-project", ExtensionFilters: []protocol.ExtensionFilter{{Namespace: "records", Field: "priority", Operator: protocol.FilterIn, Values: []json.RawMessage{json.RawMessage(`"not an integer"`)}}}},
	} {
		_, err := api.ListObservations(ctx, invalid)
		extensionCode(t, err, protocol.CodeInvalidRequest)
	}
}

func TestStructuredPagesAfterChangesBetweenRequests(t *testing.T) {
	_, api, _ := newProtocolFixtureWithConfig(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	create := func(id string) protocol.ResourceRef {
		t.Helper()
		ref, err := api.Create(ctx, id, protocol.ObservationCreateInput{
			ProjectID: "changing-pages", Type: "asset", Title: id, Content: id,
		})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	for i := 0; i < 6; i++ {
		create(fmt.Sprintf("initial-%d", i))
	}
	input := protocol.ObservationListInput{ProjectID: "changing-pages", Type: "asset", Limit: 2}
	first, err := api.ListObservations(ctx, input)
	if err != nil || len(first.Observations) != 2 || first.TotalCount != 6 || first.NextCursor == "" {
		t.Fatalf("first page: %+v %v", first, err)
	}
	// A continuation remains valid when its boundary observation is deleted.
	boundary := first.Observations[1]
	if err := api.Delete(ctx, "delete-boundary", boundary.Ref); err != nil {
		t.Fatal(err)
	}
	newRef := create("insert-after-first-page")
	newObservation, err := api.Get(ctx, newRef)
	if err != nil {
		t.Fatal(err)
	}
	title := "changed title"
	if _, err := api.Update(ctx, "update-first", protocol.ObservationUpdateInput{
		Ref: first.Observations[0].Ref, Changes: protocol.ObservationChanges{Title: &title},
	}); err != nil {
		t.Fatal(err)
	}
	seen := map[protocol.ResourceRef]bool{first.Observations[0].Ref: true, boundary.Ref: true}
	input.Cursor = first.NextCursor
	for {
		page, err := api.ListObservations(ctx, input)
		if err != nil || page.TotalCount != 6 {
			t.Fatalf("continuation: %+v %v", page, err)
		}
		for _, obs := range page.Observations {
			if seen[obs.Ref] {
				t.Fatalf("repeated observation after mutation: %v", obs.Ref)
			}
			seen[obs.Ref] = true
		}
		if page.NextCursor == "" {
			break
		}
		input.Cursor = page.NextCursor
	}
	afterBoundary := newObservation.CreatedAt < boundary.CreatedAt ||
		(newObservation.CreatedAt == boundary.CreatedAt && newRef.SyncID < boundary.Ref.SyncID)
	if seen[newRef] != afterBoundary {
		t.Fatal("insert did not respect documented continuation order")
	}
	expected := 6
	if afterBoundary {
		expected++
	}
	if len(seen) != expected {
		t.Fatalf("continuation lost existing observations: got %d want %d", len(seen), expected)
	}
}

func TestDecodeObservationListInputRejectsUnknownFilters(t *testing.T) {
	for _, raw := range []string{
		"null", "[]", "{\"projectd_id\":\"wrong\"}",
		"{\"extension_filters\":[{\"namespace\":\"inventory\",\"operator_typo\":\"in\"}]}",
	} {
		_, err := protocol.DecodeObservationListInput([]byte(raw))
		extensionCode(t, err, protocol.CodeInvalidRequest)
	}
}
