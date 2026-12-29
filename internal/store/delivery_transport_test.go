package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

// Exercise real JetStream ACK/redelivery and SQLite outcomes together.
// No application failure classification is implemented by the test broker.
func TestDurableBrokerRejectsMalformedAndRecoversOutOfOrderFacts(t *testing.T) {
	memory := newTestStore(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := events.Config{Port: port, DataDir: filepath.Join(memory.DataDir(), "events")}
	controller, err := events.NewController(cfg, memory)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	done := make(chan error, 1)
	go func() { done <- controller.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("controller stopped: %v", err)
		}
		controller.Close()
	}()

	nc, err := nats.Connect(cfg.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	publish := func(subject, id string, body []byte) (protocol.DeliveryIdentity, uint64) {
		t.Helper()
		msg := nats.NewMsg(subject)
		msg.Header.Set("Nats-Msg-Id", id)
		msg.Data = body
		ack, err := js.PublishMsg(msg, nats.Context(ctx))
		if err != nil {
			t.Fatal(err)
		}
		return protocol.NewDeliveryIdentity(id, body), ack.Sequence
	}
	wait := func(check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatal("durable condition not reached before deadline")
			case <-time.After(25*time.Millisecond):
			}
		}
	}
	recorded := func(kind protocol.DeliveryKind, id protocol.DeliveryIdentity, class protocol.DeliveryClass, reason protocol.DeliveryReason) bool {
		t.Helper()
		row, err := memory.q.GetDeliveryFailure(ctx, dbgen.GetDeliveryFailureParams{
			Kind: string(kind), DeliveryID: id.ID, Fingerprint: id.Fingerprint,
		})
		if errors.Is(err, sql.ErrNoRows) {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		return row.Classification == string(class) && row.Reason == string(reason)
	}
	acked := func(stream, consumer string, sequence uint64) bool {
		info, err := js.ConsumerInfo(stream, consumer, nats.Context(ctx))
		if errors.Is(err, nats.ErrConsumerNotFound) {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		return info.AckFloor.Stream >= sequence
	}

	badCommand, commandSequence := publish("mnemo.commands", "malformed-command", []byte("not JSON PRIVATE-PAYLOAD"))
	badEvent, badSequence := publish("mnemo.events.project", "malformed-event", []byte("{"))
	wait(func() bool {
		return recorded(protocol.DeliveryCommand, badCommand, protocol.DeliveryPermanent, protocol.ReasonMalformedEnvelope) &&
			recorded(protocol.DeliveryEvent, badEvent, protocol.DeliveryPermanent, protocol.ReasonMalformedEnvelope) &&
			acked("MNEMO_COMMANDS", "mnemo-controller-commands", commandSequence) &&
			acked("MNEMO_EVENTS", "mnemo-controller", badSequence)
	})

	// Broker correlation and native identity consistency are independent
	// checks. Both must commit a permanent disposition before ACK.
	badNativeBody := []byte(`{"id":"wrong-native-key","type":"execution.started","project":"project","agent":"external-agent","native_id":"native","execution_key":"wrong-key","payload":{"directory":"/workspace"},"occurred_at":"2026-12-26T00:00:00Z"}`)
	badNative, badNativeSequence := publish("mnemo.events.project", "wrong-native-key", badNativeBody)
	wrongSubjectBody := []byte(`{"id":"wrong-subject","type":"execution.started","project":"project","execution_key":"execution","payload":{"directory":"/workspace"},"occurred_at":"2026-12-26T00:00:00Z"}`)
	wrongSubject, wrongSubjectSequence := publish("mnemo.events.other", "wrong-subject", wrongSubjectBody)
	wait(func() bool {
		return recorded(protocol.DeliveryEvent, badNative, protocol.DeliveryPermanent, protocol.ReasonIdentityMismatch) &&
			recorded(protocol.DeliveryEvent, wrongSubject, protocol.DeliveryPermanent, protocol.ReasonIdentityMismatch) &&
			acked("MNEMO_EVENTS", "mnemo-controller", badNativeSequence) &&
			acked("MNEMO_EVENTS", "mnemo-controller", wrongSubjectSequence)
	})

	body := []byte(`{"id":"before-start","type":"workspace.file_changed","project":"project","execution_key":"execution","payload":{"path":"file.go","action":"modified","detail":"\u003cprivate\u003eBROKER_SECRET\u003c/private\u003e"},"occurred_at":"2026-12-26T00:00:00Z"}`)
	pending, pendingSequence := publish("mnemo.events.project", "before-start", body)
	wait(func() bool {
		return recorded(protocol.DeliveryEvent, pending, protocol.DeliveryDependency, protocol.ReasonMissingExecution)
	})
	if acked("MNEMO_EVENTS", "mnemo-controller", pendingSequence) {
		t.Fatal("unresolved dependency was acknowledged")
	}
	if err := events.CheckUpgradeReady(ctx, cfg); err != nil {
		t.Fatalf("recorded pending dependency blocked upgrade preflight: %v", err)
	}
	if acked("MNEMO_EVENTS", "mnemo-controller", pendingSequence) {
		t.Fatal("upgrade preflight acknowledged a pending dependency")
	}

	// Explicitly register both projects before applying a durable merge.
	// The pending delivery was rolled back and cannot itself register the source.
	for _, project := range []string{"project", "destination"} {
		if err := memory.EnsureProject(ctx, project, project); err != nil {
			t.Fatal(err)
		}
	}
	request, err := protocol.NewRequest(protocol.OperationProjectMerge, "merge-pending-project", protocol.ProjectPairInput{From: "project", To: "destination"})
	if err != nil { t.Fatal(err) }
	payload, err := json.Marshal(request)
	if err != nil { t.Fatal(err) }
	command, err := json.Marshal(events.Command{ID: "merge-pending-delivery", Payload: payload})
	if err != nil { t.Fatal(err) }
	_, mergeSequence := publish("mnemo.commands", "merge-pending-delivery", command)
	wait(func() bool { return acked("MNEMO_COMMANDS", "mnemo-controller-commands", mergeSequence) })
	owner, err := memory.q.GetProjectOwner(ctx, "project")
	if err != nil || owner != "destination" {
		t.Fatalf("durable consolidation did not commit: %q (%v)", owner, err)
	}

	start, err := protocol.NewEvent(protocol.EventExecutionStarted, "project", "execution", map[string]string{"directory": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := events.Publish(ctx, cfg, start); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		return acked("MNEMO_EVENTS", "mnemo-controller", pendingSequence)
	})
	count, err := memory.q.CountSessionObservations(ctx, canonicalExecutionSessionID("execution"))
	if err != nil || count != 1 {
		t.Fatalf("out-of-order event effect = %d (%v)", count, err)
	}
	rows, err := observationsInSession(ctx, memory, canonicalExecutionSessionID("execution"))
	if err != nil || len(rows) != 1 {
		t.Fatalf("read recovered observation: %d (%v)", len(rows), err)
	}
	if rows[0].Project == nil || *rows[0].Project != "destination" {
		t.Fatalf("recovered event has incorrect owner: %+v", rows[0])
	}
	if strings.Contains(rows[0].Content, "BROKER_SECRET") || !strings.Contains(rows[0].Content, "[REDACTED]") ||
		rows[0].Provenance == nil || rows[0].Provenance.SourceKindID != SourceDurableEvent {
		t.Fatalf("recovered event bypassed capture or provenance: %+v", rows[0])
	}
	_, err = memory.q.GetDeliveryFailure(ctx, dbgen.GetDeliveryFailureParams{
		Kind: string(protocol.DeliveryEvent), DeliveryID: pending.ID, Fingerprint: pending.Fingerprint,
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("resolved dependency not cleared: %v", err)
	}
	// The retained envelope is unchanged; acknowledging a disposition does
	// not purge the original record or rewrite its private payload.
	retained, err := js.GetMsg("MNEMO_EVENTS", pendingSequence)
	if err != nil || string(retained.Data) != string(body) {
		t.Fatalf("retained delivery changed: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(retained.Data, &decoded); err != nil || string(decoded["id"]) != `"before-start"` {
		t.Fatalf("retained event identity changed: %v", err)
	}
}
