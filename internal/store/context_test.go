package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestStoreContextAwareOperationsObserveCancellation(t *testing.T) {
	s := newTestStore(t)
	sessionID, err := s.ResolveMCPInstanceSession("project-ctx", t.TempDir(), "inst-ctx", 1)
	if err != nil {
		t.Fatal(err)
	}
	obsID, err := s.AddObservation(AddObservationParams{
		SessionID: sessionID, Project: "project-ctx", Type: "manual",
		Title: "Seed", Content: "Seed observation for context tests",
	})
	if err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.SearchContext(canceled, "Seed", SearchOptions{Project: "project-ctx"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SearchContext(canceled) = %v, want context.Canceled", err)
	}
	if _, err := s.StatsContext(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("StatsContext(canceled) = %v, want context.Canceled", err)
	}
	if _, err := s.GetObservationContext(canceled, obsID); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetObservationContext(canceled) = %v, want context.Canceled", err)
	}
	if _, err := s.TimelineContext(canceled, obsID, 2, 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("TimelineContext(canceled) = %v, want context.Canceled", err)
	}
	if _, err := s.FormatContextOptsContext(canceled, "project-ctx", "project", ContextOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("FormatContextOptsContext(canceled) = %v, want context.Canceled", err)
	}
	if _, err := s.ResolveMCPInstanceSessionContext(canceled, "project-ctx", t.TempDir(), "inst-2", 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveMCPInstanceSessionContext(canceled) = %v, want context.Canceled", err)
	}
	if _, err := s.AddObservationContext(canceled, AddObservationParams{
		SessionID: sessionID, Project: "project-ctx", Type: "manual",
		Title: "Blocked", Content: "Should not persist",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("AddObservationContext(canceled) = %v, want context.Canceled", err)
	}

	searchReq, err := protocol.NewRequest(protocol.OperationObservationSearch, "", protocol.ObservationSearchInput{
		ProjectID: "project-ctx", Query: "Seed",
	})
	if err != nil {
		t.Fatal(err)
	}
	rawSearch, err := json.Marshal(searchReq)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteProtocolRequest(canceled, rawSearch); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecuteProtocolRequest(canceled) = %v, want context.Canceled", err)
	}

	createReq, err := protocol.NewRequest(protocol.OperationObservationCreate, "req-ctx-cancel", protocol.ObservationCreateInput{
		SessionID: sessionID, ProjectID: "project-ctx", Type: "manual",
		Title: "Blocked cmd", Content: "Should not commit",
	})
	if err != nil {
		t.Fatal(err)
	}
	rawCreate, err := json.Marshal(createReq)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyCommandContext(canceled, "cmd-ctx-cancel", rawCreate); !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyCommandContext(canceled) = %v, want context.Canceled", err)
	}

	// Verify existing non-context callers continue working unchanged and the
	// canceled write did not persist.
	results, err := s.Search("Seed", SearchOptions{Project: "project-ctx"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d search results, want 1", len(results))
	}
}
