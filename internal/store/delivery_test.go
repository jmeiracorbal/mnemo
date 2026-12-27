package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// Test-only delivery fixtures preserve the real input bytes and avoid
// maintaining a second implementation of application or classification.
func applyTestCommand(s *Store, id string, payload json.RawMessage) (json.RawMessage, error) {
	return s.ApplyCommand(context.Background(), protocol.NewDeliveryIdentity(id, payload), payload)
}

func testEventIdentity(t *testing.T, event protocol.Event) protocol.DeliveryIdentity {
	t.Helper()
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.NewDeliveryIdentity(event.ID, data)
}

func applyTestEvent(t *testing.T, s *Store, event protocol.Event) error {
	t.Helper()
	return s.ApplyDurableEvent(context.Background(), testEventIdentity(t, event), event)
}

func failureRecord(t *testing.T, s *Store, kind protocol.DeliveryKind, identity protocol.DeliveryIdentity) dbgen.DurableDeliveryFailure {
	t.Helper()
	record, err := s.q.GetDeliveryFailure(context.Background(), dbgen.GetDeliveryFailureParams{
		Kind: string(kind), DeliveryID: identity.ID, Fingerprint: identity.Fingerprint,
	})
	if err != nil {
		t.Fatalf("read durable failure: %v", err)
	}
	return record
}

func TestPermanentDeliveryRejectionIsCommittedAndCannotBeReplayed(t *testing.T) {
	s := newTestStore(t)
	event := protocol.Event{
		ID: "invalid-event", Type: protocol.EventWorkspaceFileChanged, ProjectID: "project",
		ExecutionKey: "execution", OccurredAt: time.Now().UTC(),
		Payload: json.RawMessage(`{"private":"PRIVATE-PAYLOAD"}`),
	}
	identity := testEventIdentity(t, event)
	for range 2 {
		if err := s.ApplyDurableEvent(context.Background(), identity, event); err != nil {
			t.Fatalf("permanent rejection was not durably completed: %v", err)
		}
	}
	record := failureRecord(t, s, protocol.DeliveryEvent, identity)
	if record.Classification != string(protocol.DeliveryPermanent) || record.Reason != string(protocol.ReasonInvalidEventPayload) || record.Attempts != 1 {
		t.Fatalf("unexpected permanent rejection: %+v", record)
	}
	if strings.Contains(record.Reason, "PRIVATE-PAYLOAD") {
		t.Fatal("private payload in diagnostic")
	}
	// A restart and a later decoder must not reinterpret a committed rejection.
	cfg := s.cfg
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	event.Payload = json.RawMessage(`{"path":"file.go","action":"modified"}`)
	if err := s.ApplyDurableEvent(context.Background(), identity, event); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM processed_events WHERE id = ?", event.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rejected event applied: %d (%v)", count, err)
	}
}

func TestMissingExecutionIsPendingUntilTheOriginalFactArrives(t *testing.T) {
	s := newTestStore(t)
	event, err := protocol.NewEvent(protocol.EventWorkspaceFileChanged, "project", "execution", map[string]string{"path": "file.go", "action": "modified"})
	if err != nil {
		t.Fatal(err)
	}
	identity := testEventIdentity(t, event)
	for range 2 {
		err := s.ApplyDurableEvent(context.Background(), identity, event)
		var fault *protocol.DeliveryFault
		if !errors.As(err, &fault) || fault.Class != protocol.DeliveryDependency || fault.Reason != protocol.ReasonMissingExecution {
			t.Fatalf("missing dependency was not retained: %v", err)
		}
	}
	record := failureRecord(t, s, protocol.DeliveryEvent, identity)
	if record.Classification != string(protocol.DeliveryDependency) || record.Attempts != 2 {
		t.Fatalf("pending delivery progress: %+v", record)
	}
	start, err := protocol.NewEvent(protocol.EventExecutionStarted, event.ProjectID, event.ExecutionKey, map[string]string{"directory": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyTestEvent(t, s, start); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.ApplyDurableEvent(context.Background(), identity, event); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.q.GetDeliveryFailure(context.Background(), dbgen.GetDeliveryFailureParams{
		Kind: string(protocol.DeliveryEvent), DeliveryID: identity.ID, Fingerprint: identity.Fingerprint,
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("resolved dependency still pending: %v", err)
	}
	count, err := s.q.CountSessionObservations(context.Background(), canonicalExecutionSessionID(event.ExecutionKey))
	if err != nil || count != 1 {
		t.Fatalf("event not applied exactly once: %d (%v)", count, err)
	}
}

func TestMalformedCommandRejectionAndFailedOutcomeCommit(t *testing.T) {
	s := newTestStore(t)
	payload := json.RawMessage(`{"private":"PRIVATE-PAYLOAD"}`)
	id := protocol.NewDeliveryIdentity("invalid-command", payload)
	first, err := s.ApplyCommand(context.Background(), id, payload)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.ApplyCommand(context.Background(), id, payload)
	if err != nil || string(first) != string(second) {
		t.Fatalf("rejection replay differs: %s (%v)", second, err)
	}
	record := failureRecord(t, s, protocol.DeliveryCommand, id)
	if record.Classification != string(protocol.DeliveryPermanent) || record.Reason != string(protocol.ReasonInvalidCommand) {
		t.Fatalf("command rejection not durable: %+v", record)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyCommand(context.Background(), protocol.NewDeliveryIdentity("uncommitted", payload), payload); err == nil {
		t.Fatal("uncommitted rejection authorized acknowledgment")
	}
}

func TestTransientEventWriteRollsBackAndCanBeRedelivered(t *testing.T) {
	s := newTestStore(t)
	start, err := protocol.NewEvent(protocol.EventExecutionStarted, "project", "execution", map[string]string{"directory": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyTestEvent(t, s, start); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER test_fail_observation BEFORE INSERT ON observations
BEGIN SELECT RAISE(ABORT, 'PRIVATE-FAILURE'); END`); err != nil {
		t.Fatal(err)
	}
	event, err := protocol.NewEvent(protocol.EventWorkspaceFileChanged, "project", "execution", map[string]string{"path": "file.go", "action": "modified"})
	if err != nil {
		t.Fatal(err)
	}
	identity := testEventIdentity(t, event)
	err = s.ApplyDurableEvent(context.Background(), identity, event)
	var fault *protocol.DeliveryFault
	if !errors.As(err, &fault) || fault.Class != protocol.DeliveryTransient {
		t.Fatalf("transaction failure was not retained: %v", err)
	}
	record := failureRecord(t, s, protocol.DeliveryEvent, identity)
	if record.Classification != string(protocol.DeliveryTransient) || record.Reason != string(protocol.ReasonProcessingFailed) || strings.Contains(record.Reason, "PRIVATE-FAILURE") {
		t.Fatalf("unexpected transient outcome: %+v", record)
	}
	var markers int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM processed_events WHERE id = ?", event.ID).Scan(&markers); err != nil || markers != 0 {
		t.Fatalf("failed domain work left an idempotency marker: %d (%v)", markers, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER test_fail_observation"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.ApplyDurableEvent(context.Background(), identity, event); err != nil {
			t.Fatal(err)
		}
	}
	count, err := s.q.CountSessionObservations(context.Background(), canonicalExecutionSessionID(event.ExecutionKey))
	if err != nil || count != 1 {
		t.Fatalf("redelivery effect = %d (%v)", count, err)
	}
}

func TestDeliveryDiagnosticsBoundHistoryAndPrioritizePending(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	initial, err := s.checkDeliveryFailures(ctx)
	if err != nil || initial.Permanent != 0 || initial.Dependency != 0 || initial.Transient != 0 || initial.Details == nil || initial.Truncated {
		t.Fatalf("empty snapshot: %+v (%v)", initial, err)
	}
	// Seed a long rejection history through the same persistence boundary.
	for i := 0; i <= protocol.DeliveryFailureDetailLimit; i++ {
		identity := protocol.NewDeliveryIdentity(fmt.Sprintf("rejected-%d", i), []byte("{"))
		if _, err := s.RecordRejectedDelivery(context.Background(), protocol.DeliveryEvent, identity, protocol.ReasonMalformedEnvelope); err != nil {
			t.Fatal(err)
		}
	}
	event, err := protocol.NewEvent(protocol.EventWorkspaceFileChanged, "project", "execution", map[string]string{"path": "file.go", "action": "modified"})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyTestEvent(t, s, event); err == nil {
		t.Fatal("missing execution unexpectedly resolved")
	}
	result, err := s.checkDeliveryFailures(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.Permanent != int64(protocol.DeliveryFailureDetailLimit+1) || result.Dependency != 1 ||
		result.Transient != 0 || !result.Truncated || len(result.Details) != protocol.DeliveryFailureDetailLimit {
		t.Fatalf("incorrect bounded snapshot: %+v", result)
	}
	if first := result.Details[0]; first.DeliveryID != event.ID || first.Classification != protocol.DeliveryDependency || first.Attempts != 1 {
		t.Fatalf("active dependency hidden by rejection history: %+v", first)
	}
	again, err := s.checkDeliveryFailures(ctx)
	if err != nil || again.Details[0] != result.Details[0] {
		t.Fatalf("read-only diagnostic changed delivery progress: %+v (%v)", again, err)
	}
}
