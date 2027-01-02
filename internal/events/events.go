package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	goevents "github.com/jmeiracorbal/go-events"
	goeventsnats "github.com/jmeiracorbal/go-events/adapters/nats"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/pelletier/go-toml/v2"
)

const (
	configFilename      = "config.toml"
	streamName          = "MNEMO_EVENTS"
	consumerName        = "mnemo-controller"
	commandStreamName   = "MNEMO_COMMANDS"
	commandConsumerName = "mnemo-controller-commands"
	commandSubject      = "mnemo.commands"
)

// ControllerStore is the persistence boundary. All arguments describe Mnemo
// domain work, not broker messages, subjects or acknowledgments.
type ControllerStore interface {
	InstallExtensionSchemas(context.Context, []protocol.ExtensionSchema) error
	ApplyDurableEvent(context.Context, protocol.DeliveryIdentity, protocol.Event) error
	ApplyCommand(context.Context, protocol.DeliveryIdentity, json.RawMessage) (json.RawMessage, error)
	RecordRejectedDelivery(context.Context, protocol.DeliveryKind, protocol.DeliveryIdentity, protocol.DeliveryReason) (json.RawMessage, error)
	ExecuteProtocolRequest(ctx context.Context, payload json.RawMessage) (json.RawMessage, error)
}

// eventEnvelope is the existing durable wire encoding. Preserve its field
// names for retained deliveries; protocol.Event is the sole domain contract.
type eventEnvelope struct {
	ID           string          `json:"id"`
	Type         string          `json:"type"`
	Project      string          `json:"project"`
	ExecutionKey string          `json:"execution_key,omitempty"`
	Agent        string          `json:"agent,omitempty"`
	NativeID     string          `json:"native_id,omitempty"`
	Payload      json.RawMessage `json:"payload"`
	OccurredAt   time.Time       `json:"occurred_at"`
}

type tomlGlobalConfig struct {
	Events struct {
		Port int `toml:"port"`
	} `toml:"events"`
	Extensions map[string][]tomlExtensionSchema `toml:"extensions"`
}

type tomlExtensionSchema struct {
	Version int64 `toml:"version"`
	Fields map[string]protocol.ExtensionField `toml:"fields"`
}

// Config is global because mnemo's SQLite store is global; one controller owns
// every project's durable stream.
type Config struct {
	Port    int
	DataDir string
	Extensions []protocol.ExtensionSchema
}

// EnsureConfig creates the global controller configuration exactly once.
func EnsureConfig(dataDir string) (string, error) {
	if !filepath.IsAbs(dataDir) {
		return "", fmt.Errorf("event data directory must be absolute")
	}
	path := filepath.Join(dataDir, configFilename)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte("[events]\nport = 4222\n"), 0600); err != nil {
		return "", err
	}
	return path, nil
}

func LoadConfig(dataDir string) (Config, error) {
	if !filepath.IsAbs(dataDir) {
		return Config{}, fmt.Errorf("event data directory must be absolute")
	}
	content, err := os.ReadFile(filepath.Join(dataDir, configFilename))
	if err != nil {
		return Config{}, fmt.Errorf("read global config.toml: %w", err)
	}
	var file tomlGlobalConfig
	decoder := toml.NewDecoder(strings.NewReader(string(content)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return Config{}, fmt.Errorf("parse global config.toml: %w", err)
	}
	if file.Events.Port < 1 || file.Events.Port > 65535 {
		return Config{}, fmt.Errorf("config.toml [events].port must be between 1 and 65535")
	}
	cfg := Config{Port: file.Events.Port, DataDir: filepath.Join(dataDir, "events")}
	names := make([]string, 0, len(file.Extensions))
	for name := range file.Extensions {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		definitions := file.Extensions[name]
		if len(definitions) == 0 {
			return Config{}, fmt.Errorf("config.toml extensions.%s: at least one version is required", name)
		}
		sort.Slice(definitions, func(i, j int) bool {
			return definitions[i].Version < definitions[j].Version
		})
		for i, definition := range definitions {
			schema := protocol.ExtensionSchema{Namespace: name, Version: definition.Version, Fields: definition.Fields}
			if err := schema.Validate(); err != nil {
				return Config{}, fmt.Errorf("config.toml extensions.%s: %w", name, err)
			}
			if i > 0 && definitions[i-1].Version == definition.Version {
				return Config{}, fmt.Errorf("config.toml extensions.%s: duplicate version %d", name, definition.Version)
			}
			cfg.Extensions = append(cfg.Extensions, schema)
		}
	}
	return cfg, nil
}

func (c Config) URL() string                          { return fmt.Sprintf("nats://127.0.0.1:%d", c.Port) }
func (c Config) subject() string                      { return "mnemo.events.>" }
func (c Config) publishSubject(project string) string { return "mnemo.events." + project }

// Publish durably appends an event. A missing controller is an explicit error:
// it is never converted into an in-memory or SQLite fallback.
func Publish(ctx context.Context, cfg Config, event protocol.Event) error {
	if err := event.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(eventEnvelope{
		ID: event.ID, Type: event.Type, Project: event.ProjectID, ExecutionKey: event.ExecutionKey,
		Agent: event.AgentID, NativeID: event.NativeID, Payload: event.Payload, OccurredAt: event.OccurredAt,
	})
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	adapter, err := goeventsnats.New(ctx, goeventsnats.Config{
		URL: cfg.URL(), Stream: streamName,
	}, nats.Timeout(2*time.Second))
	if err != nil {
		return fmt.Errorf("connect event controller: %w", err)
	}
	defer func() { _ = adapter.Close() }()
	if err := adapter.Publish(ctx, goevents.Event{
		ID: event.ID, Topic: cfg.publishSubject(event.ProjectID), Data: body,
	}); err != nil {
		return fmt.Errorf("publish event: %w", err)
	}
	return nil
}

// Controller embeds a local NATS JetStream server and is the sole component
// that invokes ControllerStore.ApplyDurableEvent.
type Controller struct {
	cfg    Config
	store  ControllerStore
	server *natsserver.Server
	nc     *nats.Conn
	js     nats.JetStreamContext
	gate sync.RWMutex
	closed bool
	ready chan struct{}
	requests chan LifecycleRequest
	runtimeState ControllerState
	recoveryTargets map[string]uint64
}

func NewController(cfg Config, memory ControllerStore) (*Controller, error) {
	if !filepath.IsAbs(cfg.DataDir) || filepath.Base(filepath.Clean(cfg.DataDir)) != "events" {
		return nil, fmt.Errorf("controller requires the absolute installation events directory")
	}
	if memory == nil {
		return nil, fmt.Errorf("event controller store is required")
	}
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return nil, fmt.Errorf("create JetStream storage: %w", err)
	}
	srv, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: cfg.Port, JetStream: true, StoreDir: cfg.DataDir, NoLog: true, NoSigs: true})
	if err != nil {
		return nil, fmt.Errorf("create embedded NATS server: %w", err)
	}
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		srv.Shutdown()
		return nil, fmt.Errorf("embedded NATS server did not become ready")
	}
	nc, err := nats.Connect(cfg.URL(), nats.Timeout(2*time.Second))
	if err != nil {
		srv.Shutdown()
		return nil, fmt.Errorf("connect embedded NATS server: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		srv.Shutdown()
		return nil, fmt.Errorf("open embedded JetStream: %w", err)
	}
	controller := &Controller{cfg: cfg, store: memory, server: srv, nc: nc, js: js, ready: make(chan struct{}), requests: make(chan LifecycleRequest, 1)}
	if err := controller.ensureStream(); err != nil {
		controller.Close()
		return nil, err
	}
	// The controller has acquired the listener but has not started processing
	// events or RPCs. Apply the installation configuration as one transaction.
	// A new controller generation is the only place to install schemas.
	if err := memory.InstallExtensionSchemas(context.Background(), cfg.Extensions); err != nil {
		controller.Close()
		return nil, fmt.Errorf("register configured extension schemas: %w", err)
	}
	if err := controller.initializeLifecycle(); err != nil {
		controller.Close()
		return nil, err
	}
	return controller, nil
}

func (c *Controller) ensureStream() error {
	_, err := c.js.AddStream(&nats.StreamConfig{Name: streamName, Subjects: []string{c.cfg.subject()}, Storage: nats.FileStorage, Retention: nats.LimitsPolicy})
	if err != nil && !errors.Is(err, nats.ErrStreamNameAlreadyInUse) {
		return fmt.Errorf("create event stream: %w", err)
	}
	_, err = c.js.AddStream(&nats.StreamConfig{Name: commandStreamName, Subjects: []string{commandSubject}, Storage: nats.FileStorage, Retention: nats.LimitsPolicy})
	if err != nil && !errors.Is(err, nats.ErrStreamNameAlreadyInUse) {
		return fmt.Errorf("create command stream: %w", err)
	}
	return nil
}

// validatePendingTransportIdentities enforces the durable transport identity
// contract before processing pending deliveries. It never rewrites or acknowledges messages.
func (c *Controller) validatePendingTransportIdentities() error {
	for _, durable := range []struct {
		stream string
		consumer string
	}{
		{streamName, consumerName},
		{commandStreamName, commandConsumerName},
	} {
		stream, err := c.js.StreamInfo(durable.stream)
		if err != nil {
			return fmt.Errorf("inspect stream %s: %w", durable.stream, err)
		}
		if stream.State.Msgs == 0 {
			continue
		}
		consumer, err := c.js.ConsumerInfo(durable.stream, durable.consumer)
		from := stream.State.FirstSeq
		if errors.Is(err, nats.ErrConsumerNotFound) {
			// A first-time installation may have published valid, header-identified
			// events before the consumer was created. Inspect rather than reject them.
		} else if err != nil {
			return fmt.Errorf("inspect durable %s: %w", durable.consumer, err)
		} else {
			// JetStream may report zero pending immediately after a publish
			// even when the stream already contains an unacknowledged record.
			// Scan from the durable acknowledgment floor, not its eventual
			// pending counter, before handing messages to go-events.
			from = consumer.AckFloor.Stream + 1
		}
		if err := validateTransportIdentities(context.Background(), c.js, durable.stream, from, stream.State.LastSeq); err != nil {
			return err
		}
	}
	return nil
}

// validateTransportIdentities inspects retained deliveries without changing them.
func validateTransportIdentities(ctx context.Context, js nats.JetStreamContext, stream string, from, last uint64) error {
	for seq := from; seq <= last; seq++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		message, err := js.GetMsg(stream, seq, nats.Context(ctx))
		if errors.Is(err, nats.ErrMsgNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect pending message in %s: %w", stream, err)
		}
		if message.Header.Get("Nats-Msg-Id") == "" {
			return fmt.Errorf("invalid durable transport identity: stream %s contains unacknowledged messages without Nats-Msg-Id", stream)
		}
	}
	return nil
}

func (c *Controller) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("controller context is required")
	}
	if err := c.validatePendingTransportIdentities(); err != nil {
		return err
	}
	transportErrors := make(chan error, 1)
	onTransportError := transportErrorReporter(ctx, transportErrors)
	eventBus, err := goeventsnats.New(ctx, goeventsnats.Config{
		URL: c.cfg.URL(), Stream: streamName, Consumer: consumerName,
		AckWait: 30*time.Second, RetryDelay: time.Second, OnError: onTransportError,
	}, nats.Timeout(2*time.Second))
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("open event transport: %w", err)
	}
	defer func() { _ = eventBus.Close() }()
	commandBus, err := goeventsnats.New(ctx, goeventsnats.Config{
		URL: c.cfg.URL(), Stream: commandStreamName, Consumer: commandConsumerName,
		AckWait: 30*time.Second, RetryDelay: time.Second, OnError: onTransportError,
	}, nats.Timeout(2*time.Second))
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("open command transport: %w", err)
	}
	defer func() { _ = commandBus.Close() }()
	eventSub, err := eventBus.Subscribe(ctx, c.cfg.subject(), c.handleEvent)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("subscribe event stream: %w", err)
	}
	defer func() { _ = eventSub.Close() }()
	commandSub, err := commandBus.Subscribe(ctx, commandSubject, c.handleCommand)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("subscribe command stream: %w", err)
	}
	defer func() { _ = commandSub.Close() }()
	generation := c.runtimeState.Generation
	if _, err := c.nc.Subscribe(lifecycleSubject, func(msg *nats.Msg) { c.handleLifecycleRequest(ctx, generation, msg) }); err != nil {
		return fmt.Errorf("subscribe controller lifecycle: %w", err)
	}
	// Public health is available only after both durable subscriptions and
	// lifecycle handling are installed, even while backlog recovery is fenced.
	if _, err := c.nc.Subscribe(rpcSubject, func(msg *nats.Msg) { c.handleRPC(ctx, msg) }); err != nil {
		return fmt.Errorf("subscribe controller RPC: %w", err)
	}
	if err := c.nc.Flush(); err != nil { return err }
	close(c.ready)
	select {
	case err := <-transportErrors:
		return fmt.Errorf("durable transport failure: %w", err)
	case <-ctx.Done():
		return nil
	}
}

var errRetryableDelivery = errors.New("retryable delivery failure")

// transportErrorReporter preserves handler redelivery but makes failures in
// JetStream itself observable to the controller's lifecycle.
func transportErrorReporter(ctx context.Context, failures chan<- error) func(error) {
	return func(err error) {
		if ctx.Err() != nil || errors.Is(err, errRetryableDelivery) {
			return
		}
		select {
		case failures <- err:
		default:
		}
	}
}

// A failed persistence transaction cannot authorize an ACK. Diagnostics for
// successfully recorded dependencies are read from Store; when persistence
// itself is unavailable, emit a safe operational error without payload data.
func retryDelivery(err error) error {
	if err == nil {
		return nil
	}
	var recorded *protocol.DeliveryFault
	if !errors.As(err, &recorded) {
		_, _ = fmt.Fprintln(os.Stderr, "mnemo controller: durable delivery outcome could not be committed; delivery remains pending")
	}
	return fmt.Errorf("%w: %w", errRetryableDelivery, err)
}

// Reject malformed envelopes through the same durable outcome path used by
// the Store. A command reply, when available, comes from the committed record.
func (c *Controller) rejectDelivery(ctx context.Context, kind protocol.DeliveryKind, identity protocol.DeliveryIdentity, reason protocol.DeliveryReason, reply string) error {
	raw, err := c.store.RecordRejectedDelivery(ctx, kind, identity, reason)
	if err != nil {
		return retryDelivery(err)
	}
	if kind == protocol.DeliveryCommand {
		c.replyTo(ctx, reply, raw, 2*time.Second)
	}
	return nil
}

func (c *Controller) handleEvent(ctx context.Context, delivery goevents.Event) error {
	c.gate.RLock()
	defer c.gate.RUnlock()
	if c.closed {
		return errRetryableDelivery
	}
	deliveryIdentity := protocol.NewDeliveryIdentity(delivery.ID, delivery.Data)
	var wire eventEnvelope
	decodeErr := json.Unmarshal(delivery.Data, &wire)
	if UpgradeMaintenance(c.cfg) && (decodeErr != nil || wire.Type != protocol.EventHealthProbe) {
		return fmt.Errorf("%w: database recovery window is active", errRetryableDelivery)
	}
	if decodeErr != nil {
		return c.rejectDelivery(ctx, protocol.DeliveryEvent, deliveryIdentity, protocol.ReasonMalformedEnvelope, "")
	}
	event := protocol.Event{
		ID: wire.ID, Type: wire.Type, ProjectID: wire.Project, ExecutionKey: wire.ExecutionKey,
		AgentID: wire.Agent, NativeID: wire.NativeID, Payload: wire.Payload, OccurredAt: wire.OccurredAt,
	}
	// Only the broker-specific correlation belongs to this boundary.
	if event.ID != delivery.ID || delivery.Topic != c.cfg.publishSubject(event.ProjectID) {
		return c.rejectDelivery(ctx, protocol.DeliveryEvent, deliveryIdentity, protocol.ReasonIdentityMismatch, "")
	}
	if event.Type == protocol.EventHealthProbe {
		// The probe never reaches Store, so validate its identity using the
		// same contract before authorizing an acknowledgment.
		if _, fault := event.ResolveExecutionKey(); fault != nil {
			return c.rejectDelivery(ctx, protocol.DeliveryEvent, deliveryIdentity, fault.Reason, "")
		}
		return nil
	}
	return retryDelivery(c.store.ApplyDurableEvent(ctx, deliveryIdentity, event))
}

func (c *Controller) handleCommand(ctx context.Context, delivery goevents.Event) error {
	c.gate.RLock()
	defer c.gate.RUnlock()
	if c.closed {
		return errRetryableDelivery
	}
	if UpgradeMaintenance(c.cfg) {
		return fmt.Errorf("%w: database recovery window is active", errRetryableDelivery)
	}
	deliveryIdentity := protocol.NewDeliveryIdentity(delivery.ID, delivery.Data)
	var command Command
	if err := json.Unmarshal(delivery.Data, &command); err != nil {
		return c.rejectDelivery(ctx, protocol.DeliveryCommand, deliveryIdentity, protocol.ReasonMalformedEnvelope, "")
	}
	reason := protocol.DeliveryReason("")
	if err := command.Validate(); err != nil {
		reason = protocol.ReasonMalformedEnvelope
	} else if command.ID != delivery.ID {
		reason = protocol.ReasonIdentityMismatch
	}
	if reason != "" {
		return c.rejectDelivery(ctx, protocol.DeliveryCommand, deliveryIdentity, reason, command.Reply)
	}
	raw, err := c.store.ApplyCommand(ctx, deliveryIdentity, command.Payload)
	if err != nil {
		return retryDelivery(err)
	}
	c.replyTo(ctx, command.Reply, raw, 2*time.Second)
	return nil
}

// A missing deadline is valid; a supplied malformed or repeated value is not.
func rpcRequestContext(parent context.Context, message *nats.Msg) (context.Context, context.CancelFunc, error) {
	var values []string
	present := false
	for name, headerValues := range message.Header {
		if strings.EqualFold(name, rpcDeadlineHeader) {
			present = true
			values = append(values, headerValues...)
		}
	}
	if !present {
		ctx, cancel := context.WithCancel(parent)
		return ctx, cancel, nil
	}
	if len(values) != 1 {
		return nil, nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "invalid query deadline header"}
	}
	nanos, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil {
		return nil, nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "invalid query deadline header"}
	}
	ctx, cancel := context.WithDeadline(parent, time.Unix(0, nanos))
	return ctx, cancel, nil
}

func (c *Controller) handleRPC(parent context.Context, message *nats.Msg) {
	c.gate.RLock()
	defer c.gate.RUnlock()
	if c.closed { return }
	var request protocol.Request
	if err := json.Unmarshal(message.Data, &request); err != nil {
		c.replyProtocolError(parent, message.Reply, protocol.CodeInvalidRequest, "invalid Mnemo request envelope")
		return
	}
	if err := request.Validate(); err != nil {
		c.replyProtocolError(parent, message.Reply, protocol.CodeInvalidRequest, err.Error())
		return
	}
	spec, ok := request.Operation.Spec()
	if !ok || spec.Kind != protocol.KindQuery {
		c.replyProtocolError(parent, message.Reply, protocol.CodeInvalidRequest, "only queries are permitted on the direct request channel")
		return
	}
	if request.Operation != protocol.OperationHealth && UpgradeMaintenance(c.cfg) {
		c.replyProtocolError(parent, message.Reply, protocol.CodeUnavailable, "Mnemo upgrade in progress")
		return
	}
	reqCtx, cancel, err := rpcRequestContext(parent, message)
	if err != nil {
		c.replyProtocolError(parent, message.Reply, protocol.CodeInvalidRequest, err.Error())
		return
	}
	defer cancel()
	if err := reqCtx.Err(); err != nil {
		c.replyQueryError(parent, message.Reply, err)
		return
	}
	payload, err := c.store.ExecuteProtocolRequest(reqCtx, message.Data)
	if contextErr := reqCtx.Err(); contextErr != nil {
		err = contextErr
	}
	if err != nil {
		c.replyQueryError(parent, message.Reply, err)
		return
	}
	c.replyTo(parent, message.Reply, payload, 2*time.Second)
}

func (c *Controller) replyQueryError(ctx context.Context, subject string, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		c.replyProtocolError(ctx, subject, protocol.CodeDeadlineExceeded, context.DeadlineExceeded.Error())
	case errors.Is(err, context.Canceled):
		c.replyProtocolError(ctx, subject, protocol.CodeCanceled, context.Canceled.Error())
	default:
		c.replyProtocolError(ctx, subject, protocol.CodeInternal, err.Error())
	}
}

func (c *Controller) replyProtocolError(ctx context.Context, subject string, code protocol.ErrorCode, message string) {
	data, err := json.Marshal(protocol.Response{
		Version: protocol.Version, Error: &protocol.Error{Code: code, Message: message},
	})
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "mnemo controller: protocol response encoding failed")
		return
	}
	c.replyTo(ctx, subject, data, 2*time.Second)
}

// sendReply confirms that the broker processed the publication on this
// connection, within the existing connection budget. It does not assert
// that the caller is still subscribed or received the response.
func (c *Controller) sendReply(ctx context.Context, subject string, payload []byte) error {
	if subject == "" {
		return fmt.Errorf("reply subject is missing")
	}
	budget, err := rpcConnectTimeout(ctx)
	if err != nil {
		return err
	}
	replyCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if err := c.nc.Publish(subject, payload); err != nil {
		return fmt.Errorf("publish controller reply: %w", err)
	}
	if err := c.nc.FlushWithContext(replyCtx); err != nil {
		return fmt.Errorf("confirm controller reply publication: %w", err)
	}
	return nil
}

// Reply delivery is independent of the committed command outcome. Report
// transport failures without payloads, and never NAK a committed mutation
// merely because its ephemeral response could not be confirmed.
func (c *Controller) replyTo(ctx context.Context, subject string, payload []byte, budget time.Duration) {
	// The operation has already completed (possibly with cancellation).
	// Its final response must not inherit that canceled work context.
	// This bounded delivery context cannot perform or repeat the operation.
	replyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()
	if err := c.sendReply(replyCtx, subject, payload); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "mnemo controller: reply publication not confirmed; caller must reconcile any uncertain command")
	}
}

func (c *Controller) Close() {
	// The adapter stops subscriptions without joining an executing handler.
	// Fence and join every store access before the owner can close SQLite.
	c.gate.Lock()
	if c.closed { c.gate.Unlock(); return }
	c.closed = true
	c.gate.Unlock()
	if c.nc != nil {
		c.nc.Close()
	}
	if c.server != nil {
		c.server.Shutdown()
		c.server.WaitForShutdown()
	}
}

// LocalAddress is exposed for diagnostics and tests only.
func (c *Controller) LocalAddress() net.Addr { return c.server.Addr() }


// CheckUpgradeReady inspects the running, pre-upgrade controller without
// altering stream, consumer, or message state. The installer calls it before
// replacing the binary. Pending deliveries are not active writers: they
// remain in JetStream across the fenced stop, snapshot and restart.
func CheckUpgradeReady(ctx context.Context, cfg Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	nc, err := nats.Connect(cfg.URL(), nats.Timeout(2*time.Second))
	if err != nil {
		return fmt.Errorf("connect existing controller before upgrade: %w", err)
	}
	defer nc.Close()
	js, err := nc.JetStream(nats.Context(ctx))
	if err != nil {
		return fmt.Errorf("open existing JetStream before upgrade: %w", err)
	}
	for _, durable := range []struct {
		stream string
		consumer string
		subject string
	}{
		{streamName, consumerName, cfg.subject()},
		{commandStreamName, commandConsumerName, commandSubject},
	} {
		stream, err := js.StreamInfo(durable.stream, nats.Context(ctx))
		if err != nil {
			return fmt.Errorf("inspect existing stream %s: %w", durable.stream, err)
		}
		if stream.Config.Storage != nats.FileStorage || stream.Config.Retention != nats.LimitsPolicy ||
			len(stream.Config.Subjects) != 1 || stream.Config.Subjects[0] != durable.subject {
			return fmt.Errorf("upgrade blocked: stream %s has an incompatible durable configuration", durable.stream)
		}
		consumer, err := js.ConsumerInfo(durable.stream, durable.consumer, nats.Context(ctx))
		if errors.Is(err, nats.ErrConsumerNotFound) {
			if stream.State.Msgs != 0 {
				return fmt.Errorf("upgrade blocked: %s contains %d messages but its durable consumer is absent", durable.stream, stream.State.Msgs)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect existing durable %s: %w", durable.consumer, err)
		}
		if consumer.Config.FilterSubject != durable.subject || consumer.Config.AckPolicy != nats.AckExplicitPolicy || consumer.Config.DeliverSubject != "" {
			return fmt.Errorf("upgrade blocked: durable %s has an incompatible configuration", durable.consumer)
		}
		// Validate the retained range from the ACK floor, not the eventually
		// consistent pending counters. Do not ACK, purge or reset the consumer.
		if err := validateTransportIdentities(ctx, js, durable.stream, consumer.AckFloor.Stream+1, stream.State.LastSeq); err != nil {
			return err
		}
	}
	return nil
}

// CheckHealth verifies that the singleton controller configured for this
// installation is reachable. MCP processes must call this; they never create it.
func CheckHealth(ctx context.Context, cfg Config) error {
	nc, err := nats.Connect(cfg.URL(), nats.Timeout(time.Second))
	if err != nil {
		return fmt.Errorf("connect global event controller: %w", err)
	}
	defer nc.Close()
	if _, err := nc.JetStream(nats.Context(ctx)); err != nil {
		return fmt.Errorf("open global event controller: %w", err)
	}
	return nil
}


// VerifyUpgrade checks the restarted controller. During a release transaction
// its read-only health endpoint proves SQLite readiness and subscription
// startup; retained deliveries are checked without acknowledging user work.
// Outside maintenance (fresh installation), also exercise a real durable
// command and event.
func VerifyUpgrade(ctx context.Context, cfg Config) error {
	// During upgrade maintenance only read-only protocol health is safe. At
	// normal startup also verify the durable command stream using a no-op
	// close on a unique, nonexistent controller session.
	var request protocol.Request
	var err error
	if UpgradeMaintenance(cfg) {
		request, err = protocol.NewRequest(protocol.OperationHealth, "", nil)
	} else {
		request, err = protocol.NewRequest(protocol.OperationSessionClose, uuid.NewString(), protocol.SessionCloseInput{
			InstanceID: "_mnemo_upgrade_probe_" + uuid.NewString(),
		})
	}
	if err != nil { return err }
	var response protocol.Response
	// JetStream starts before the controller's query subscription is ready.
	// Under maintenance, only the safe read-only probe is permitted, so
	// explicitly wait for that subscription instead of bypassing it.
	for {
		err = Call(ctx, cfg, request, &response)
		if err == nil { break }
		if !errors.Is(err, nats.ErrNoResponders) {
			return fmt.Errorf("SQLite and Mnemo protocol probe: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("controller never subscribed to Mnemo queries: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	if response.Error != nil {
		return fmt.Errorf("controller did not confirm SQLite readiness: %w", response.Error)
	}
	if UpgradeMaintenance(cfg) {
		var health protocol.HealthOutput
		if err := json.Unmarshal(response.Payload, &health); err != nil || !health.Ready {
			return fmt.Errorf("controller did not confirm read-only health")
		}
		// The ACK floor cannot advance past intentionally fenced user events.
		// Health is exposed after subscription setup; inspecting the durables
		// is sufficient here without publishing another probe into the queue.
		return CheckUpgradeReady(ctx, cfg)
	}

	probe, err := protocol.NewEvent(protocol.EventHealthProbe, "_mnemo_upgrade_probe", "upgrade", struct{}{})
	if err != nil {
		return err
	}
	if err := Publish(ctx, cfg, probe); err != nil {
		return fmt.Errorf("publish event probe: %w", err)
	}
	nc, err := nats.Connect(cfg.URL(), nats.Timeout(2*time.Second))
	if err != nil {
		return fmt.Errorf("connect for event acknowledgment: %w", err)
	}
	defer nc.Close()
	js, err := nc.JetStream(nats.Context(ctx))
	if err != nil {
		return fmt.Errorf("inspect event acknowledgment: %w", err)
	}
	message, err := js.GetLastMsg(streamName, cfg.publishSubject(probe.ProjectID), nats.Context(ctx))
	if err != nil {
		return fmt.Errorf("read published probe: %w", err)
	}
	if message.Header.Get("Nats-Msg-Id") != probe.ID {
		return fmt.Errorf("event probe identity changed before acknowledgment")
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		consumer, err := js.ConsumerInfo(streamName, consumerName, nats.Context(ctx))
		if err == nil && consumer.AckFloor.Stream >= message.Sequence {
			return nil
		}
		// The controller registers the query subscription before the durable
		// event consumer; wait only for that startup transition.
		if err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
			return fmt.Errorf("inspect event consumer: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("event probe was not acknowledged: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}


// UpgradeMaintenance prevents new user writes while a release transaction
// might restore SQLite. Durable deliveries are NAKed, never acknowledged or
// dropped, and read-only installer health probes remain available.
func UpgradeMaintenance(cfg Config) bool {
	path := filepath.Join(filepath.Dir(cfg.DataDir), "upgrade.maintenance")
	_, err := os.Stat(path)
	return err == nil || !os.IsNotExist(err)
}
