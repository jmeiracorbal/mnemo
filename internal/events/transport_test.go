package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

type transportTestStore struct {
	applied chan protocol.Event
}

func (*transportTestStore) InstallExtensionSchemas(context.Context, []protocol.ExtensionSchema) error {
	return nil
}

func (s *transportTestStore) ApplyDurableEvent(_ context.Context, _ protocol.DeliveryIdentity, event protocol.Event) error {
	s.applied <- event
	return nil
}

func (*transportTestStore) RecordRejectedDelivery(context.Context, protocol.DeliveryKind, protocol.DeliveryIdentity, protocol.DeliveryReason) (json.RawMessage, error) {
	return nil, nil
}

func (*transportTestStore) ApplyCommand(context.Context, protocol.DeliveryIdentity, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`null`), nil
}

func (*transportTestStore) ExecuteProtocolRequest(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{"version":"mnemo/1","payload":{"ready":true}}`), nil
}

func TestPublishedEventRetainsWireShapeAndAddsTransportIdentity(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	store := &transportTestStore{applied: make(chan protocol.Event, 2)}
	controller, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	event := protocol.Event{
		ID: "wire-event", Type: protocol.EventExecutionStarted, ProjectID: "test-project",
		AgentID: "codex", NativeID: "native-id", OccurredAt: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		Payload: json.RawMessage(`{"directory":"/project"}`),
	}
	if err := Publish(context.Background(), cfg, event); err != nil {
		t.Fatal(err)
	}
	message, err := controller.js.GetLastMsg(streamName, cfg.publishSubject(event.ProjectID))
	if err != nil {
		t.Fatal(err)
	}
	if message.Header.Get("Nats-Msg-Id") != event.ID {
		t.Fatalf("transport ID = %q; expected %q", message.Header.Get("Nats-Msg-Id"), event.ID)
	}
	const original = `{"id":"wire-event","type":"execution.started","project":"test-project","agent":"codex","native_id":"native-id","payload":{"directory":"/project"},"occurred_at":"2026-11-12T00:00:00Z"}`
	if string(message.Data) != original {
		t.Fatalf("event wire encoding changed: %s; expected %s", message.Data, original)
	}
}

func TestPendingMessagesWithoutTransportIdentityAreRejected(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	store := &transportTestStore{applied: make(chan protocol.Event, 2)}
	controller, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	if _, err := controller.js.PullSubscribe(cfg.subject(), consumerName, nats.BindStream(streamName)); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.js.Publish(cfg.publishSubject("previous"), []byte(`{"id":"legacy-event"}`)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := controller.Run(ctx); err == nil || !strings.Contains(err.Error(), "invalid durable transport identity") {
		t.Fatalf("expected explicit transport identity failure, got %v", err)
	}
}

func TestAcknowledgedHistorySurvivesRestartWithoutReplay(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	store := &transportTestStore{applied: make(chan protocol.Event, 2)}
	old, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := old.js.PullSubscribe(cfg.subject(), consumerName, nats.BindStream(streamName))
	if err != nil {
		t.Fatal(err)
	}
	legacyData := []byte(`{"id":"old-event","type":"execution.started","project":"previous","execution_key":"old","payload":{},"occurred_at":"2026-11-13T00:00:00Z"}`)
	published, err := old.js.Publish(cfg.publishSubject("previous"), legacyData)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := sub.Fetch(1, nats.MaxWait(2*time.Second))
	if err != nil || len(messages) != 1 {
		t.Fatalf("fetch legacy delivery: %v", err)
	}
	if err := messages[0].AckSync(); err != nil {
		t.Fatal(err)
	}
	old.Close()
	updated, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	defer updated.Close()
	stored, err := updated.js.GetMsg(streamName, published.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	if string(stored.Data) != string(legacyData) || stored.Header.Get("Nats-Msg-Id") != "" {
		t.Fatal("original durable payload was modified")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- updated.Run(ctx) }()
	event, err := protocol.NewEvent(protocol.EventExecutionStarted, "new-project", "new-execution", map[string]string{"name":"new"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Publish(context.Background(), cfg, event); err != nil {
		t.Fatal(err)
	}
	select {
	case applied := <-store.applied:
		if applied.ID != event.ID || applied.ProjectID != event.ProjectID {
			t.Fatalf("unexpected replayed event: %+v", applied)
		}
	case <-time.After(5*time.Second):
		t.Fatal("new event not delivered after restart")
	}
	// Processing the store effect is not yet an acknowledgment. Wait for both
	// durable consumers to be ready and the new event to be acknowledged before
	// canceling the controller context.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		eventConsumer, eventErr := updated.js.ConsumerInfo(streamName, consumerName)
		_, commandErr := updated.js.ConsumerInfo(commandStreamName, commandConsumerName)
		if eventErr == nil && commandErr == nil && eventConsumer.NumAckPending == 0 &&
			eventConsumer.AckFloor.Stream > published.Sequence {
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	shutdownErr := <-done
	t.Fatalf("updated controller did not acknowledge delivery and initialize command consumer (shutdown: %v)", shutdownErr)
}

func transportTestFreePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestUpgradeReadinessPreservesPendingAndUnacknowledgedDeliveries(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, &transportTestStore{applied: make(chan protocol.Event, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	eventSub, err := controller.js.PullSubscribe(cfg.subject(), consumerName, nats.BindStream(streamName))
	if err != nil {
		t.Fatal(err)
	}
	commandSub, err := controller.js.PullSubscribe(commandSubject, commandConsumerName, nats.BindStream(commandStreamName))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, item := range []struct {
		stream   string
		consumer string
		subject  string
		sub      *nats.Subscription
	}{
		{streamName, consumerName, cfg.publishSubject("old-project"), eventSub},
		{commandStreamName, commandConsumerName, commandSubject, commandSub},
	} {
		message := nats.NewMsg(item.subject)
		message.Data = []byte(`{"id":"persisted-before-upgrade"}`)
		message.Header.Set("Nats-Msg-Id", "persisted-before-upgrade")
		published, err := controller.js.PublishMsg(message)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckUpgradeReady(ctx, cfg); err != nil {
			t.Fatalf("pending %s must survive preflight: %v", item.stream, err)
		}
		messages, err := item.sub.Fetch(1, nats.MaxWait(2*time.Second))
		if err != nil || len(messages) != 1 {
			t.Fatalf("fetch %s: %v", item.stream, err)
		}
		before, err := controller.js.ConsumerInfo(item.stream, item.consumer)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckUpgradeReady(ctx, cfg); err != nil {
			t.Fatalf("unacknowledged %s must survive preflight: %v", item.stream, err)
		}
		after, err := controller.js.ConsumerInfo(item.stream, item.consumer)
		if err != nil || before.AckFloor.Stream != after.AckFloor.Stream || after.NumAckPending != 1 {
			t.Fatalf("preflight changed durable state: before=%+v after=%+v err=%v", before, after, err)
		}
		stored, err := controller.js.GetMsg(item.stream, published.Sequence)
		if err != nil {
			t.Fatal(err)
		}
		if string(stored.Data) != string(message.Data) || stored.Header.Get("Nats-Msg-Id") != message.Header.Get("Nats-Msg-Id") {
			t.Fatalf("preflight changed %s message", item.stream)
		}
	}
}

func TestUpgradeReadinessRejectsPendingMessagesWithoutTransportIdentity(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, &transportTestStore{applied: make(chan protocol.Event, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	if _, err := controller.js.PullSubscribe(cfg.subject(), consumerName, nats.BindStream(streamName)); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.js.Publish(cfg.publishSubject("old-project"), []byte(`{"id":"missing-transport-id"}`)); err != nil {
		t.Fatal(err)
	}
	if err := CheckUpgradeReady(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "Nats-Msg-Id") {
		t.Fatalf("unsafe delivery identity must block upgrade: %v", err)
	}
}

func TestUpgradeReadinessRejectsHistoryWithoutConsumer(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, &transportTestStore{applied: make(chan protocol.Event, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	if _, err := controller.js.Publish(cfg.publishSubject("old-project"), []byte(`{"id":"orphan"}`)); err != nil {
		t.Fatal(err)
	}
	if err := CheckUpgradeReady(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "durable consumer is absent") {
		t.Fatalf("expected missing durable with historical messages to block upgrade: %v", err)
	}
}

func TestTransportErrorReporterPropagatesFatalErrorsOnly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failures := make(chan error, 1)
	report := transportErrorReporter(ctx, failures)
	retryable := fmt.Errorf("handle event: %w", errRetryableDelivery)
	report(retryable)
	select {
	case err := <-failures:
		t.Fatalf("retryable handler failure was fatal: %v", err)
	default:
	}
	fatal := errors.New("durable acknowledgment failed")
	report(fatal)
	select {
	case err := <-failures:
		if !errors.Is(err, fatal) {
			t.Fatalf("reported error = %v, want %v", err, fatal)
		}
	default:
		t.Fatal("fatal transport failure was suppressed")
	}
	cancel()
	report(errors.New("shutdown canceled acknowledgment"))
	select {
	case err := <-failures:
		t.Fatalf("graceful shutdown caused fatal error: %v", err)
	default:
	}
}

func TestVerifyUpgradeProvesDurableCommandAndEventAcknowledgment(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, &transportTestStore{applied: make(chan protocol.Event, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- controller.Run(ctx) }()
	if err := VerifyUpgrade(ctx, cfg); err != nil {
		t.Fatalf("automated upgrade validation failed: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("controller stopped with error: %v", err)
	}
}

func TestVerifyUpgradeRejectsStoppedController(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := VerifyUpgrade(ctx, cfg); err == nil {
		t.Fatal("verification succeeded without a controller")
	}
}


func TestUpgradeMaintenanceDefersUserEventsUntilReleaseCommit(t *testing.T) {
	dataDir := t.TempDir()
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(dataDir, "events")}
	marker := filepath.Join(dataDir, "upgrade.maintenance")
	if err := os.WriteFile(marker, []byte("release transaction"), 0600); err != nil {
		t.Fatal(err)
	}
	store := &transportTestStore{applied: make(chan protocol.Event, 1)}
	controller, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	event, err := protocol.NewEvent(protocol.EventExecutionStarted, "project-maintenance", "execution", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if err := Publish(ctx, cfg, event); err != nil {
		t.Fatal(err)
	}
	go func() { done <- controller.Run(ctx) }()
	if err := VerifyUpgrade(ctx, cfg); err != nil {
		t.Fatalf("verification must work with a fenced event ahead of any probe: %v", err)
	}
	select {
	case <-store.applied:
		t.Fatal("Mnemo committed a user event during SQLite recovery")
	case <-time.After(400*time.Millisecond):
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	select {
	case applied := <-store.applied:
		if applied.ID != event.ID {
			t.Fatalf("unexpected event %s", applied.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("durable event was not replayed after recovery window")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
