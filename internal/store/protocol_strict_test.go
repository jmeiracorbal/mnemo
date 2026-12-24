package store

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func strictResponse(t *testing.T, s *Store, delivery string, payload json.RawMessage) protocol.Response {
	t.Helper()
	raw, err := s.ApplyCommand(context.Background(), delivery, payload)
	if err != nil {
		t.Fatal(err)
	}
	var out protocol.Response
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func strictRef(t *testing.T, response protocol.Response) protocol.ResourceRef {
	t.Helper()
	if response.Error != nil {
		t.Fatal(response.Error)
	}
	var out protocol.ObservationCreateOutput
	if err := json.Unmarshal(response.Payload, &out); err != nil {
		t.Fatal(err)
	}
	return out.Ref
}

func assertConflictReason(t *testing.T, response protocol.Response, reason protocol.ConflictReason) {
	t.Helper()
	if response.Error == nil || response.Error.Code != protocol.CodeConflict || response.Error.Reason != reason {
		t.Fatalf("expected conflict %s, got %+v", reason, response)
	}
}

func TestStrictCreationConcurrentAcrossDatabaseConnectionsAndDurableReplay(t *testing.T) {
	cfg := FallbackConfig(t.TempDir())
	first, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := first.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()
	second, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := second.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()
	input := protocol.ObservationCreateInput{
		Mode: protocol.CreateStrict, ProjectID: "strict-project", Type: "asset",
		TopicKey: "Asset/One", Title: "original", Content: "original content", Tags: []string{"original-tag"},
	}
	other := input
	other.Title, other.Content, other.Tags = "competing", "competing content", []string{"competing-tag"}
	payloads := []json.RawMessage{
		mustPublicRequest(t, protocol.OperationObservationCreate, "strict-first", input),
		mustPublicRequest(t, protocol.OperationObservationCreate, "strict-second", other),
	}
	type result struct {
		raw json.RawMessage
		err error
	}
	results := make([]result, 2)
	stores := []*Store{first, second}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, s := range stores {
		wg.Add(1)
		go func(i int, s *Store) {
			defer wg.Done()
			<-start
			results[i].raw, results[i].err = s.ApplyCommand(context.Background(), "concurrent-delivery", payloads[i])
		}(i, s)
	}
	close(start)
	wg.Wait()
	winner, loser := -1, -1
	var ref protocol.ResourceRef
	for i, r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		var response protocol.Response
		if err := json.Unmarshal(r.raw, &response); err != nil {
			t.Fatal(err)
		}
		if response.Error == nil {
			if winner != -1 {
				t.Fatal("two strict creates succeeded")
			}
			winner = i
			ref = strictRef(t, response)
		} else {
			assertConflictReason(t, response, protocol.ConflictIdentityExists)
			loser = i
		}
	}
	if winner < 0 || loser < 0 {
		t.Fatal("expected one winner and one conflict")
	}
	before, code, err := first.protocolGetObservation(context.Background(), ref)
	if err != nil {
		t.Fatalf("winner lookup: %s %v", code, err)
	}
	expected := []protocol.ObservationCreateInput{input, other}[winner]
	if before.Title != expected.Title || before.Content != expected.Content || !reflect.DeepEqual(before.Tags, expected.Tags) || before.RevisionCount != 1 || before.DuplicateCount != 1 {
		t.Fatalf("winning observation changed: %+v", before)
	}
	page, err := first.ListObservationPage(context.Background(), protocol.ObservationListInput{ProjectID: input.ProjectID})
	if err != nil || page.TotalCount != 1 {
		t.Fatalf("expected one observation: %+v %v", page, err)
	}
	// Reopen an independent database handle: neither result depends on memory.
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()
	for i, r := range results {
		replayed, err := reopened.ApplyCommand(context.Background(), "replayed-delivery", payloads[i])
		if err != nil || string(replayed) != string(r.raw) {
			t.Fatalf("durable replay changed result: %s %v", replayed, err)
		}
	}
	var request protocol.Request
	if err := json.Unmarshal(payloads[winner], &request); err != nil {
		t.Fatal(err)
	}
	changed := expected
	changed.Content = "changed request payload"
	assertConflictReason(t, strictResponse(t, reopened, "incompatible-reuse",
		mustPublicRequest(t, protocol.OperationObservationCreate, request.RequestID, changed)), protocol.ConflictRequestIDReuse)
	revision := before.RevisionCount + 1
	title := "must not change"
	assertConflictReason(t, strictResponse(t, reopened, "stale-update",
		mustPublicRequest(t, protocol.OperationObservationUpdate, "stale-update", protocol.ObservationUpdateInput{
			Ref: ref, ExpectedRevision: &revision, Changes: protocol.ObservationChanges{Title: &title},
		})), protocol.ConflictStaleRevision)
	after, _, err := reopened.protocolGetObservation(context.Background(), ref)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("conflict modified winner: %+v %v", after, err)
	}
	// Even when the original topic is removed, an already recorded failed
	// request must not unexpectedly turn into a successful creation.
	deleted := strictResponse(t, reopened, "delete",
		mustPublicRequest(t, protocol.OperationObservationDelete, "delete-winner", protocol.ObservationDeleteInput{Ref: ref}))
	if deleted.Error != nil {
		t.Fatal(deleted.Error)
	}
	replayed, err := reopened.ApplyCommand(context.Background(), "replay-after-delete", payloads[loser])
	if err != nil || string(replayed) != string(results[loser].raw) {
		t.Fatalf("previous conflict was not stable: %s %v", replayed, err)
	}
}

func TestStrictCreationScopeAndConsolidation(t *testing.T) {
	s, err := New(FallbackConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()
	create := func(id string, input protocol.ObservationCreateInput) protocol.Response {
		return strictResponse(t, s, id, mustPublicRequest(t, protocol.OperationObservationCreate, id, input))
	}
	input := protocol.ObservationCreateInput{
		Mode: protocol.CreateStrict, ProjectID: "strict-isolation", Type: "manual", TopicKey: "topic/1",
		Title: "same", Content: "same",
	}
	ref := strictRef(t, create("scope-1", input))
	assertConflictReason(t, create("scope-2", input), protocol.ConflictIdentityExists)
	another := input
	another.Scope = "personal"
	if strictRef(t, create("scope-3", another)) == ref {
		t.Fatal("personal scope reused project identity")
	}
	another = input
	another.ProjectID = "another-project"
	if strictRef(t, create("scope-4", another)) == ref {
		t.Fatal("another project reused identity")
	}
	another = input
	another.TopicKey = ""
	one := strictRef(t, create("text-1", another))
	two := strictRef(t, create("text-2", another))
	if one == two {
		t.Fatal("strict creation deduplicated equal text")
	}
	input.Mode = protocol.CreateConsolidate
	input.Title = "ordinary update"
	if got := strictRef(t, create("consolidate-1", input)); got != ref {
		t.Fatal("ordinary topic consolidation did not reuse identity")
	}
	obs, _, err := s.protocolGetObservation(context.Background(), ref)
	if err != nil || obs.Title != "ordinary update" || obs.RevisionCount != 2 {
		t.Fatalf("ordinary consolidation regression: %+v %v", obs, err)
	}
}
