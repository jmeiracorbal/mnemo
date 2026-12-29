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

	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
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

func TestEventObservationsUseSharedCaptureRules(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	s.cfg.MaxObservationLength = 200
	identity, err := domain.NewExecutionIdentity("pi", "project", "native")
	if err != nil {
		t.Fatal(err)
	}
	publish := func(kind string, payload any) protocol.Event {
		t.Helper()
		event, err := protocol.NewEvent(kind, identity.Project, identity.Execution, payload)
		if err != nil {
			t.Fatal(err)
		}
		event.AgentID, event.NativeID = string(identity.Agent), identity.NativeID
		if err := applyTestEvent(t, s, event); err != nil {
			t.Fatal(err)
		}
		return event
	}
	publish(protocol.EventExecutionStarted, protocol.ExecutionStartedPayload{Directory: t.TempDir()})
	toolPayload := json.RawMessage(`{"tool":"read","output":"public \u003cPRIVATE\u003eHIDDEN_TOOL\u003c/private\u003e","nested":[{"result":"<private>HIDDEN_NESTED</private>"}],"number":9007199254740993}`)
	tool := publish(protocol.EventAgentToolResult, toolPayload)
	// Equal content is not equal execution identity.
	other := publish(protocol.EventAgentToolResult, toolPayload)
	if tool.ID == other.ID {
		t.Fatal("distinct facts share an event identity")
	}
	file := publish(protocol.EventWorkspaceFileChanged, protocol.WorkspaceFileChangedPayload{
		Path: "file-<private>HIDDEN_PATH</private>.go", Action: "modified",
	})
	commit := publish(protocol.EventGitCommitCreated, protocol.GitCommitCreatedPayload{
		Hash: "commit", Message: "<private>HIDDEN_COMMIT</private>" + strings.Repeat("x", s.cfg.MaxObservationLength-len("[REDACTED]")-1) + strings.Repeat("é", 10),
	})
	for _, fact := range []protocol.Event{tool, other, file, commit} {
		if err := applyTestEvent(t, s, fact); err != nil {
			t.Fatal(err)
		}
	}

	sessionID := canonicalExecutionSessionID(identity.Execution)
	rows, err := observationsInSession(ctx, s, sessionID)
	if err != nil || len(rows) != 4 {
		t.Fatalf("distinct facts and replays: %d (%v)", len(rows), err)
	}
	ids := map[string]bool{}
	counts := map[string]int{}
	for _, row := range rows {
		if row.Project == nil || *row.Project != identity.Project || row.Scope != "project" ||
			row.SessionID != sessionID || row.Provenance == nil ||
			row.Provenance.AgentID != "pi" || row.Provenance.SourceKindID != SourceDurableEvent {
			t.Fatalf("event ownership or provenance lost: %+v", row)
		}
		if ids[row.SyncID] {
			t.Fatal("distinct event observations reused a sync identity")
		}
		ids[row.SyncID] = true
		counts[row.Type]++
		encoded, err := json.Marshal(row)
		if err != nil || strings.Contains(string(encoded), "HIDDEN_") {
			t.Fatalf("private content survived event capture (%v)", err)
		}
		switch row.Type {
		case "tool_use":
			if row.Provenance.ToolID != "read" || !json.Valid([]byte(row.Content)) ||
				!strings.Contains(row.Content, "9007199254740993") || strings.Count(row.Content, "[REDACTED]") != 2 {
				t.Fatalf("structured tool observation changed: %+v", row)
			}
		case "file_change":
			if row.Title != "File modified: file-[REDACTED].go" || !json.Valid([]byte(row.Content)) ||
				!strings.Contains(row.Content, "[REDACTED]") {
				t.Fatalf("file capture not redacted: %+v", row)
			}
		case "decision":
			want := "[REDACTED]" + strings.Repeat("x", s.cfg.MaxObservationLength-len("[REDACTED]")-1) + "... [truncated]"
			if row.Content != want {
				t.Fatalf("commit capture did not use ordinary content limit: %q", row.Content)
			}
		default:
			t.Fatalf("unexpected event observation: %+v", row)
		}
	}
	if counts["tool_use"] != 2 || counts["file_change"] != 1 || counts["decision"] != 1 {
		t.Fatalf("event types or identity changed: %+v", counts)
	}
	results, err := s.Search(ctx, "HIDDEN_TOOL HIDDEN_PATH HIDDEN_COMMIT HIDDEN_NESTED", SearchOptions{Project: identity.Project})
	if err != nil || len(results) != 0 {
		t.Fatalf("private event content reached search: %d (%v)", len(results), err)
	}

	// Ambiguous markers and private JSON keys are permanently rejected, not
	// replayed indefinitely or marked applied with a partial observation.
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"tool":"read","output":"<private>outer<private>inner</private>HIDDEN_TAIL"}`),
		json.RawMessage(`{"tool":"read","output":"\u003cprivate\u003eHIDDEN_UNCLOSED"}`),
		json.RawMessage(`{"tool":"read","<private>HIDDEN_KEY</private>":"value"}`),
	} {
		fact := publish(protocol.EventAgentToolResult, raw)
		record := failureRecord(t, s, protocol.DeliveryEvent, testEventIdentity(t, fact))
		if record.Classification != string(protocol.DeliveryPermanent) ||
			record.Reason != string(protocol.ReasonInvalidObservation) || record.ErrorCode != string(protocol.CodePrivacyRestricted) {
			t.Fatalf("unsafe observation disposition: %+v", record)
		}
		if err := applyTestEvent(t, s, fact); err != nil {
			t.Fatal(err)
		}
		var processed int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM processed_events WHERE id = ?", fact.ID).Scan(&processed); err != nil || processed != 0 {
			t.Fatalf("rejected observation marked applied: %d (%v)", processed, err)
		}
	}
	rows, err = observationsInSession(ctx, s, sessionID)
	if err != nil || len(rows) != 4 {
		t.Fatalf("permanent rejection changed observation count: %d (%v)", len(rows), err)
	}
}

func TestDurableEventsResolveAndValidateCanonicalIdentity(t *testing.T) {
	memory := newTestStore(t)
	ctx := context.Background()
	start := protocol.Event{
		ID: "external-start", Type: protocol.EventExecutionStarted, ProjectID: "external-project",
		AgentID: "external-agent", NativeID: "native-session", OccurredAt: time.Now().UTC(),
		Payload: json.RawMessage(`{"directory":"/workspace"}`),
	}
	expected, err := domain.NewExecutionIdentity(start.AgentID, start.ProjectID, start.NativeID)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise Store without broker-side identity normalization or registration.
	if err := applyTestEvent(t, memory, start); err != nil {
		t.Fatal(err)
	}
	sessionID := canonicalExecutionSessionID(expected.Execution)
	if _, err := memory.GetSession(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	fact := start
	fact.ID, fact.Type = "external-tool", protocol.EventAgentToolResult
	fact.Payload = json.RawMessage(`{"tool":"read"}`)
	if err := applyTestEvent(t, memory, fact); err != nil {
		t.Fatal(err)
	}
	if err := applyTestEvent(t, memory, fact); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, agent, native, key string
		reason protocol.DeliveryReason
	}{
		{"wrong-execution", start.AgentID, start.NativeID, "different-key", protocol.ReasonIdentityMismatch},
		{"partial-identity", start.AgentID, "", expected.Execution, protocol.ReasonInvalidEvent},
	} {
		bad := fact
		bad.ID, bad.AgentID, bad.NativeID, bad.ExecutionKey = tc.id, tc.agent, tc.native, tc.key
		identity := testEventIdentity(t, bad)
		if err := memory.ApplyDurableEvent(ctx, identity, bad); err != nil {
			t.Fatalf("durable rejection failed: %v", err)
		}
		record := failureRecord(t, memory, protocol.DeliveryEvent, identity)
		if record.Classification != string(protocol.DeliveryPermanent) || record.Reason != string(tc.reason) {
			t.Fatalf("incorrect disposition: %+v", record)
		}
	}
	unknown := fact
	unknown.ID, unknown.Type = "external-unknown", "external.agent.delegated"
	unknown.Payload = json.RawMessage(`{}`)
	if err := applyTestEvent(t, memory, unknown); err != nil {
		t.Fatalf("unknown event rejection failed: %v", err)
	}
	record := failureRecord(t, memory, protocol.DeliveryEvent, testEventIdentity(t, unknown))
	if record.Classification != string(protocol.DeliveryPermanent) || record.Reason != string(protocol.ReasonUnsupportedEvent) || record.Operation != "unknown" {
		t.Fatalf("unknown event was interpreted: %+v", record)
	}
	rows, err := observationsInSession(ctx, memory, sessionID)
	if err != nil || len(rows) != 1 || rows[0].Provenance == nil || rows[0].Provenance.AgentID != start.AgentID {
		t.Fatalf("canonical event effects changed: %+v (%v)", rows, err)
	}
}
