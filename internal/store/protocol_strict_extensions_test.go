package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestStrictCreationUniqueExtensionConflictDoesNotMutateWinner(t *testing.T) {
	_, api, _ := newProtocolFixtureWithConfig(t, inventoryExtensionConfig)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	input := protocol.ObservationCreateInput{
		Mode: protocol.CreateStrict, ProjectID: "stock", Type: "asset",
		Title: "original asset", Content: "original content", TopicKey: "asset/one",
		Extensions: protocol.Extensions{"inventory": {Version: 1, Fields: map[string]json.RawMessage{
			"serial": json.RawMessage(`"ABC"`), "count": json.RawMessage("1"),
		}}},
	}
	ref, err := api.Create(ctx, "strict-unique-first", input)
	if err != nil {
		t.Fatal(err)
	}
	before, err := api.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	other := input
	other.TopicKey, other.Title, other.Content = "asset/two", "competing asset", "competing content"
	other.Extensions = protocol.Extensions{"inventory": {Version: 1, Fields: map[string]json.RawMessage{
		"serial": json.RawMessage(`"ABC"`), "count": json.RawMessage("2"),
	}}}
	_, err = api.Create(ctx, "strict-unique-second", other)
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Code != protocol.CodeConflict || coded.Reason != protocol.ConflictIdentityExists {
		t.Fatalf("wrong conflict: %v", err)
	}
	after, err := api.Get(ctx, ref)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("winning observation modified: %+v %v", after, err)
	}
	page, err := api.ListObservations(ctx, protocol.ObservationListInput{ProjectID: "stock"})
	if err != nil || page.TotalCount != 1 {
		t.Fatalf("partial strict creation: %+v %v", page, err)
	}
}
