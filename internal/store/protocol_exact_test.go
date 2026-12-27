package store

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestExactWritePreservesTextAndRejectsAtomicChanges(t *testing.T) {
	cfg := testStoreConfig(t, t.TempDir())
	cfg.MaxObservationLength = 100
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()
	ctx := context.Background()
	create := func(id string, input protocol.ObservationCreateInput) protocol.Response {
		return strictResponse(t, s, id, mustPublicRequest(t, protocol.OperationObservationCreate, id, input))
	}
	assertCode := func(response protocol.Response, code protocol.ErrorCode) {
		t.Helper()
		if response.Error == nil || response.Error.Code != code {
			t.Fatalf("expected %s, got %+v", code, response)
		}
	}
	input := protocol.ObservationCreateInput{
		Mode: protocol.CreateStrict, WriteMode: protocol.WriteExact, ContentFormat: protocol.ContentJSON,
		ProjectID: "exact-project", Type: "asset", TopicKey: "snapshot/1",
		Title: "  title é  ", Content: "  {\r\n  \"value\": \"café 世界\"\r\n}\n ", Tags: []string{"original"},
	}
	ref := strictRef(t, create("exact-create", input))
	if again := strictRef(t, create("exact-create", input)); again != ref {
		t.Fatal("exact creation replay changed identity")
	}
	before, _, err := s.protocolGetObservation(ctx, ref)
	if err != nil || before.Title != input.Title || before.Content != input.Content {
		t.Fatalf("exact creation changed text: %+v %v", before, err)
	}
	for i, rejected := range []struct {
		content string
		code protocol.ErrorCode
	}{
		{strings.Repeat("x", 101), protocol.CodeContentTooLarge},
		{"<private>secret</private>", protocol.CodePrivacyRestricted},
		{`{"value":"\u003cPRIVATE\u003esecret\u003c/private\u003e"}`, protocol.CodePrivacyRestricted},
		{`{"incomplete":`, protocol.CodeInvalidContent},
	} {
		change := protocol.ObservationUpdateInput{
			Ref: ref, ExpectedRevision: &before.RevisionCount,
			WriteMode: protocol.WriteExact, Changes: protocol.ObservationChanges{Content: &rejected.content},
		}
		if i >= 2 {
			change.ContentFormat = protocol.ContentJSON
		}
		tags := []string{"must-not-persist"}
		change.Changes.Tags = &tags
		id := "rejected-" + string(rune('a'+i))
		payload := mustPublicRequest(t, protocol.OperationObservationUpdate, id, change)
		response := strictResponse(t, s, id, payload)
		assertCode(response, rejected.code)
		if replay := strictResponse(t, s, "replay-"+id, payload); !reflect.DeepEqual(replay, response) {
			t.Fatal("rejected update replay changed its outcome")
		}
		after, _, err := s.protocolGetObservation(ctx, ref)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("rejected update modified observation: %+v %v", after, err)
		}
	}
	// The limit is measured in UTF-8 bytes, not runes.
	boundary := strings.Repeat("é", 50)
	change := protocol.ObservationUpdateInput{
		Ref: ref, ExpectedRevision: &before.RevisionCount, WriteMode: protocol.WriteExact,
		Changes: protocol.ObservationChanges{Content: &boundary},
	}
	payload := mustPublicRequest(t, protocol.OperationObservationUpdate, "boundary", change)
	updated := strictResponse(t, s, "boundary", payload)
	if updated.Error != nil {
		t.Fatal(updated.Error)
	}
	var out protocol.ObservationGetOutput
	if err := json.Unmarshal(updated.Payload, &out); err != nil {
		t.Fatal(err)
	}
	if out.Observation.Content != boundary || out.Observation.RevisionCount != before.RevisionCount+1 {
		t.Fatalf("incorrect exact update: %+v", out)
	}
	assertConflictReason(t, strictResponse(t, s, "stale", mustPublicRequest(t, protocol.OperationObservationUpdate, "stale", change)), protocol.ConflictStaleRevision)
	over := boundary + "é"
	bad := input
	bad.TopicKey, bad.Content, bad.ContentFormat = "rejected", over, ""
	assertCode(create("oversize-create", bad), protocol.CodeContentTooLarge)
	bad.Content = "valid"
	bad.Title = " <private>hidden</private>"
	assertCode(create("private-title", bad), protocol.CodePrivacyRestricted)
	bad.Title, bad.Content, bad.ContentFormat = "valid title", "{", protocol.ContentJSON
	assertCode(create("invalid-json-create", bad), protocol.CodeInvalidContent)
	page, err := s.ListObservationPage(ctx, protocol.ObservationListInput{ProjectID: input.ProjectID})
	if err != nil || page.TotalCount != 1 || len(page.Observations) != 1 || page.Observations[0].Ref != ref || page.Observations[0].Content != boundary {
		t.Fatalf("rejected creates changed enumeration: %+v %v", page, err)
	}
	// Compare the native record before and after reopening, and compare the
	// public representation separately: omitted empty fields need not have
	// identical Go allocation state after a JSON round trip.
	committed, _, err := s.protocolGetObservation(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if committed.Title != input.Title || committed.Content != boundary ||
		committed.RevisionCount != before.RevisionCount+1 || committed.DuplicateCount != before.DuplicateCount ||
		!reflect.DeepEqual(committed.Tags, before.Tags) {
		t.Fatalf("unexpected committed record: %+v", committed)
	}
	committedJSON, err := json.Marshal(protocol.ObservationGetOutput{Observation: committed})
	if err != nil {
		t.Fatal(err)
	}
	updatedJSON, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(committedJSON) != string(updatedJSON) {
		t.Fatalf("update response differs from committed record:\nresponse: %s\nrecord: %s", updatedJSON, committedJSON)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s = reopened
	if replay := strictResponse(t, s, "after-reopen", payload); !reflect.DeepEqual(replay, updated) {
		t.Fatal("exact update replay changed after reopen")
	}
	persisted, _, err := s.protocolGetObservation(ctx, ref)
	if err != nil || !reflect.DeepEqual(persisted, committed) {
		t.Fatalf("exact record changed after reopen:\nexpected: %+v\nactual: %+v\nerror: %v", committed, persisted, err)
	}
}

func TestExactCreationDoesNotDeduplicateNormalizedText(t *testing.T) {
	cfg := testStoreConfig(t, t.TempDir())
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()
	input := protocol.ObservationCreateInput{ProjectID: "exact-dedupe", Type: "manual", Title: "same", Content: "same"}
	create := func(id string) protocol.ResourceRef {
		return strictRef(t, strictResponse(t, s, id, mustPublicRequest(t, protocol.OperationObservationCreate, id, input)))
	}
	first := create("ordinary")
	if got := create("ordinary-repeat"); got != first {
		t.Fatal("ordinary deduplication changed")
	}
	input.WriteMode = protocol.WriteExact
	input.Content = "  SAME\n"
	second := create("exact")
	if second == first {
		t.Fatal("exact write reused normalized text")
	}
	obs, _, err := s.protocolGetObservation(context.Background(), second)
	if err != nil || obs.Content != input.Content {
		t.Fatalf("exact content lost: %+v %v", obs, err)
	}
}
