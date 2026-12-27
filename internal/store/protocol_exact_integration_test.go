package store_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestPublicExactWritePreservesContentAndIndexes(t *testing.T) {
	_, api, _ := newProtocolFixtureWithConfig(t, inventoryExtensionConfig)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	input := protocol.ObservationCreateInput{
		ProjectID: "stock", Type: "asset", TopicKey: "snapshot/one",
		Title: "  Snapshot  ", Content: " {\r\n \"state\": \"originaltoken é\"\r\n}\n ",
		Mode: protocol.CreateStrict, WriteMode: protocol.WriteExact, ContentFormat: protocol.ContentJSON,
		Tags: []string{"original"},
		Extensions: protocol.Extensions{"inventory": {Version: 1, Fields: map[string]json.RawMessage{
			"serial": json.RawMessage(`"ABC"`), "count": json.RawMessage("1"),
		}}},
	}
	ref, err := api.Create(ctx, "exact-integration-create", input)
	if err != nil {
		t.Fatal(err)
	}
	before, err := api.Get(ctx, ref)
	if err != nil || before.Title != input.Title || before.Content != input.Content {
		t.Fatalf("public create lost text: %+v %v", before, err)
	}
	private := `{"state":"rejectedtoken \u003cprivate\u003esecret\u003c/private\u003e"}`
	changedFields := protocol.Extensions{"inventory": {Version: 1, Fields: map[string]json.RawMessage{
		"serial": json.RawMessage(`"NEW"`), "count": json.RawMessage("2"),
	}}}
	tags := []string{"rejected"}
	update := protocol.ObservationUpdateInput{
		Ref: ref, ExpectedRevision: &before.RevisionCount,
		WriteMode: protocol.WriteExact, ContentFormat: protocol.ContentJSON,
		Changes: protocol.ObservationChanges{Content: &private, Extensions: &changedFields, Tags: &tags},
	}
	_, err = api.Update(ctx, "exact-integration-private", update)
	extensionCode(t, err, protocol.CodePrivacyRestricted)
	after, err := api.Get(ctx, ref)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("rejected update changed observation: %+v %v", after, err)
	}
	for _, query := range []struct {
		text, serial string
		want int
	}{
		{"originaltoken", "ABC", 1},
		{"rejectedtoken", "ABC", 0},
		{"", "NEW", 0},
	} {
		matches, err := api.Search(ctx, protocol.ObservationSearchInput{
			ProjectID: input.ProjectID, Query: query.text,
			ExtensionFilters: []protocol.ExtensionFilter{{
				Namespace: "inventory", Field: "serial", Value: json.RawMessage(`"`+query.serial+`"`),
			}},
		})
		if err != nil || len(matches) != query.want || (query.want == 1 && matches[0].Observation.Ref != ref) {
			t.Fatalf("unexpected index results: %+v %v", matches, err)
		}
	}
	content := " \n{\n \"state\": \"updatedtoken 世界\"\n}\n "
	update.Changes.Content = &content
	updated, err := api.Update(ctx, "exact-integration-update", update)
	if err != nil || updated.Content != content || updated.Ref != ref || updated.RevisionCount != before.RevisionCount+1 {
		t.Fatalf("public update lost exact content: %+v %v", updated, err)
	}
	read, err := api.Get(ctx, ref)
	if err != nil || !reflect.DeepEqual(updated, read) {
		t.Fatalf("public get differs after exact update: %+v %v", read, err)
	}
}

func TestPublicCaptureJSONUsesFormatPrivacyPolicy(t *testing.T) {
	_, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw := `{"value":"before\u003cprivate\u003eHIDDEN\u003c/private\u003eafter","number":9007199254740993}`
	ref, err := api.Create(ctx, "capture-json", protocol.ObservationCreateInput{
		ProjectID: "capture-json-project", Type: "note",
		Title: "structured capture", Content: raw, Mode: protocol.CreateStrict,
		WriteMode: protocol.WriteCapture, ContentFormat: protocol.ContentJSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	obs, err := api.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Content != `{"value":"before[REDACTED]after","number":9007199254740993}` {
		t.Fatalf("JSON capture changed public values: %q", obs.Content)
	}
}
