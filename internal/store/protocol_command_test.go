package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestPublicArchiveImportIsAtomicAndIdempotent(t *testing.T) {
	src, err := New(testStoreConfig(t, t.TempDir()))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = src.Close() })
	sessionID, err := src.ResolveMCPInstanceSession(context.Background(), "import-project", t.TempDir(), "instance-import", 1)
	if err != nil { t.Fatal(err) }
	if _, err := src.AddObservation(context.Background(), AddObservationParams{
		SessionID: sessionID, Project: "import-project", Type: "manual",
		Title: "imported obs", Content: "content for import test",
	}); err != nil { t.Fatal(err) }
	exported, err := src.ExecuteProtocolRequest(context.Background(), mustPublicRequest(t, protocol.OperationArchiveExport, "", nil))
	if err != nil { t.Fatal(err) }
	var exportedResponse protocol.Response
	if err := json.Unmarshal(exported, &exportedResponse); err != nil { t.Fatal(err) }
	if exportedResponse.Error != nil { t.Fatal(exportedResponse.Error) }
	var archive protocol.ArchiveExportOutput
	if err := json.Unmarshal(exportedResponse.Payload, &archive); err != nil { t.Fatal(err) }
	dst, err := New(testStoreConfig(t, t.TempDir()))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = dst.Close() })
	request := mustPublicRequest(t, protocol.OperationArchiveImport, "import-cmd-1", protocol.ArchiveImportInput{Archive: archive})
	first, err := applyTestCommand(dst, "transport-1", request)
	if err != nil { t.Fatal(err) }
	var firstResponse protocol.Response
	if err := json.Unmarshal(first, &firstResponse); err != nil { t.Fatal(err) }
	if firstResponse.Error != nil { t.Fatal(firstResponse.Error) }
	var imported protocol.ArchiveImportOutput
	if err := json.Unmarshal(firstResponse.Payload, &imported); err != nil { t.Fatal(err) }
	if imported.ObservationsImported != 1 { t.Fatalf("imported %d observations", imported.ObservationsImported) }
	second, err := applyTestCommand(dst, "transport-2", request)
	if err != nil { t.Fatal(err) }
	if string(first) != string(second) { t.Fatal("replayed import returned a different result") }
	rows, err := dst.q.ExportObservations(context.Background())
	if err != nil { t.Fatal(err) }
	if len(rows) != 1 || rows[0].Title != "imported obs" {
		t.Fatalf("import was not atomic or duplicated: %+v", rows)
	}
}

func mustPublicRequest(t *testing.T, operation protocol.Operation, id string, payload any) json.RawMessage {
	t.Helper()
	request, err := protocol.NewRequest(operation, id, payload)
	if err != nil { t.Fatal(err) }
	body, err := json.Marshal(request)
	if err != nil { t.Fatal(err) }
	return body
}

func TestDurableCommandReturnsStoredResultWithoutRepeatingMutation(t *testing.T) {
	memory, err := New(testStoreConfig(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memory.Close() })
	sessionID, err := memory.ResolveMCPInstanceSession(context.Background(), "project-command", t.TempDir(), "instance-command", 1)
	if err != nil {
		t.Fatal(err)
	}
	request, err := protocol.NewRequest(protocol.OperationObservationCreate, "command-1", protocol.ObservationCreateInput{
		SessionID: sessionID, Type: "manual", Title: "exactly once",
		Content: "a durable command must not repeat", ProjectID: "project-command",
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	first, err := applyTestCommand(memory, "delivery-1", payload)
	if err != nil {
		t.Fatal(err)
	}
	second, err := applyTestCommand(memory, "delivery-2", payload)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("replayed result = %s, want %s", second, first)
	}
	observations, err := observationsInSession(context.Background(), memory, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(observations) != 1 {
		t.Fatalf("observations = %d, want 1", len(observations))
	}
}

func TestNativeSessionResolveUsesCanonicalExecutionIdentity(t *testing.T) {
	memory, err := New(testStoreConfig(t, t.TempDir()))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = memory.Close() })
	const project = "project-external-tool"
	const nativeID = "external-native-session"
	input := protocol.SessionResolveInput{
		ProjectID: project, AgentID: "external-agent",
		NativeID: nativeID, Directory: t.TempDir(),
	}
	request, err := protocol.NewRequest(protocol.OperationSessionResolve, "external-resolve-1", input)
	if err != nil { t.Fatal(err) }
	body, err := json.Marshal(request)
	if err != nil { t.Fatal(err) }
	raw, err := applyTestCommand(memory, "delivery-1", body)
	if err != nil { t.Fatal(err) }
	var response protocol.Response
	if err := json.Unmarshal(raw, &response); err != nil { t.Fatal(err) }
	if response.Error != nil { t.Fatal(response.Error) }
	var out protocol.SessionResolveOutput
	if err := json.Unmarshal(response.Payload, &out); err != nil { t.Fatal(err) }
	identity, err := domain.NewExecutionIdentity("external-agent", project, nativeID)
	if err != nil { t.Fatal(err) }
	if out.SessionID != "execution-"+identity.Execution {
		t.Fatalf("native session = %q; want canonical execution session", out.SessionID)
	}
}

func TestRetiredActionStringIsNotPublicProtocol(t *testing.T) {
	memory, err := New(testStoreConfig(t, t.TempDir()))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = memory.Close() })
	for _, operation := range []protocol.Operation{"add_observation", "get_observation", "agent_tool", "search", "merge_projects", "session.bind_execution"} {
		request := protocol.Request{Version: protocol.Version, Operation: operation, RequestID: "old-command", Payload: json.RawMessage(`{}`)}
		payload, err := json.Marshal(request)
		if err != nil { t.Fatal(err) }
		body, err := applyTestCommand(memory, "old-command", payload)
		if err != nil { t.Fatal(err) }
		var response protocol.Response
		if err := json.Unmarshal(body, &response); err != nil { t.Fatal(err) }
		if response.Error == nil || response.Error.Code != protocol.CodeInvalidRequest {
			t.Fatalf("retired operation %q accepted: %s", operation, body)
		}
	}
}

func TestRetiredOperationPreservesCommittedCommandOutcome(t *testing.T) {
	memory := newTestStore(t)
	ctx := context.Background()
	request := protocol.Request{
		Version: protocol.Version, Operation: protocol.Operation("session.bind_execution"),
		RequestID: "previously-completed", Payload: json.RawMessage(`{"project_id":"old","agent_id":"pi","native_id":"native","session_id":"old-session"}`),
	}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	key := protocol.Version + ":" + request.RequestID
	// Seed a ledger entry produced by the retired operation, not a second
	// implementation of it. The original bytes and outcome must survive.
	committed := `{"version":"mnemo/1","request_id":"previously-completed","payload":{}}`
	if err := memory.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		n, err := q.ClaimProcessedMCPCommand(ctx, dbgen.ClaimProcessedMCPCommandParams{
			ID: key, Action: protocol.Version, RequestHash: protocol.NewDeliveryIdentity("original", payload).Fingerprint,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			t.Fatalf("seed command reservation: %d", n)
		}
		n, err = q.CompleteProcessedMCPCommand(ctx, dbgen.CompleteProcessedMCPCommandParams{ID: key, ResultJson: committed})
		if err == nil && n != 1 {
			t.Fatalf("seed command result: %d", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, delivery := range []string{"original", "redelivery"} {
		raw, err := applyTestCommand(memory, delivery, payload)
		if err != nil || string(raw) != committed {
			t.Fatalf("historical outcome changed: %s (%v)", raw, err)
		}
	}
	request.RequestID = "unprocessed-retired-operation"
	pending, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	identity := protocol.NewDeliveryIdentity("pending-old", pending)
	for range 2 {
		raw, err := memory.ApplyCommand(ctx, identity, pending)
		var response protocol.Response
		if err != nil || json.Unmarshal(raw, &response) != nil || response.Error == nil || response.Error.Code != protocol.CodeInvalidRequest {
			t.Fatalf("retired operation was not rejected definitively: %s (%v)", raw, err)
		}
	}
	record := failureRecord(t, memory, protocol.DeliveryCommand, identity)
	if record.Classification != string(protocol.DeliveryPermanent) || record.Reason != string(protocol.ReasonInvalidCommand) {
		t.Fatalf("missing durable rejection: %+v", record)
	}
}

// Competing durable commands enter independent SQLite transactions here,
// without relying on the broker's handler scheduling or a shared request ID.
func TestConcurrentDurableTransportSessionResolution(t *testing.T) {
	memory := newTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	input := protocol.SessionResolveInput{
		ProjectID: "concurrent-transport", Directory: t.TempDir(),
		InstanceID: "shared-instance",
	}

	const workers = 12
	type outcome struct {
		raw json.RawMessage
		err error
	}
	start := make(chan struct{})
	ready := make(chan struct{}, workers)
	results := make(chan outcome, workers)
	for i := range workers {
		requestID := fmt.Sprintf("resolve-%d", i)
		payload := mustPublicRequest(t, protocol.OperationSessionResolve, requestID, input)
		identity := protocol.NewDeliveryIdentity("delivery-"+requestID, payload)
		go func() {
			ready <- struct{}{}
			<-start
			raw, err := memory.ApplyCommand(ctx, identity, payload)
			results <- outcome{raw: raw, err: err}
		}()
	}
	for range workers {
		<-ready
	}
	close(start)

	var sessionID string
	for range workers {
		result := <-results
		if result.err != nil {
			t.Error(result.err)
			continue
		}
		var response protocol.Response
		if err := json.Unmarshal(result.raw, &response); err != nil || response.Error != nil {
			t.Errorf("resolution failed: %s (%v)", result.raw, err)
			continue
		}
		var output protocol.SessionResolveOutput
		if err := json.Unmarshal(response.Payload, &output); err != nil || output.SessionID == "" {
			t.Errorf("invalid resolution: %s (%v)", response.Payload, err)
			continue
		}
		if sessionID == "" {
			sessionID = output.SessionID
		} else if output.SessionID != sessionID {
			t.Errorf("one transport resolved multiple sessions: %q and %q", sessionID, output.SessionID)
		}
	}
	archive, err := memory.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.Sessions) != 1 || archive.Sessions[0].ID != sessionID ||
		archive.Sessions[0].Project != input.ProjectID || archive.Sessions[0].EndedAt != nil {
		t.Fatalf("unexpected persisted sessions: %+v", archive.Sessions)
	}
}
