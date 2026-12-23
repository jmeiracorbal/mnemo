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
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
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
	rpcEarlyCancelTTL   = 5 * time.Minute
	rpcEarlyCancelLimit = 1024

	EventExecutionStarted     = "execution.started"
	EventExecutionClosed      = "execution.closed"
	EventSessionCompacted     = "session.compacted"
	EventAgentToolResult      = "agent.tool_result"
	EventWorkspaceFileChanged = "workspace.file_changed"
	EventGitCommitCreated     = "git.commit_created"
	EventHealthProbe          = "controller.health_probe"
)

// DurableEvent is the controller input persisted by the event broker. EventID
// is globally unique and is the idempotency key; no delivery is acknowledged
// until ApplyDurableEvent commits it with its effect.
type DurableEvent struct {
	ID           string
	Type         string
	Project      string
	ExecutionKey string
	Payload      json.RawMessage
}

// ControllerStore is the internal persistence boundary of the Mnemo controller.
// Public callers interact only through the versioned protocol and never own SQLite.
type ControllerStore interface {
	InstallExtensionSchemas(context.Context, []protocol.ExtensionSchema) error
	ApplyDurableEvent(DurableEvent) error
	ApplyCommandContext(ctx context.Context, id string, payload json.RawMessage) (json.RawMessage, error)
	ExecuteProtocolRequest(ctx context.Context, payload json.RawMessage) (json.RawMessage, error)
}

// Event is the wire contract shared by every agent adapter.
type Event struct {
	ID           string       `json:"id"`
	Type         string       `json:"type"`
	Project      string       `json:"project"`
	ExecutionKey string       `json:"execution_key,omitempty"`
	Agent        agents.Agent `json:"agent,omitempty"`
	NativeID     string       `json:"native_id,omitempty"`
	Payload      json.RawMessage `json:"payload"`
	OccurredAt   time.Time    `json:"occurred_at"`
}

func NewEvent(eventType, project, executionKey string, payload any) (Event, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Event{}, fmt.Errorf("encode event payload: %w", err)
	}
	event := Event{ID: uuid.NewString(), Type: eventType, Project: project, ExecutionKey: executionKey, Payload: encoded, OccurredAt: time.Now().UTC()}
	return event, event.Validate()
}

func (e Event) Validate() error {
	if strings.TrimSpace(e.ID) == "" || strings.TrimSpace(e.Type) == "" {
		return fmt.Errorf("event id and type are required")
	}
	if strings.TrimSpace(e.Project) == "" {
		return fmt.Errorf("event project is required")
	}
	if strings.TrimSpace(e.ExecutionKey) == "" && (strings.TrimSpace(string(e.Agent)) == "" || strings.TrimSpace(e.NativeID) == "") {
		return fmt.Errorf("event execution key or agent and native id are required")
	}
	if !json.Valid(e.Payload) {
		return fmt.Errorf("event payload must be valid JSON")
	}
	if e.OccurredAt.IsZero() {
		return fmt.Errorf("event occurred_at is required")
	}
	return nil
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
func Publish(ctx context.Context, cfg Config, event Event) error {
	if err := event.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(event)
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
		ID: event.ID, Topic: cfg.publishSubject(event.Project), Data: body,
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
	rpcCancelsMu    sync.Mutex
	rpcCancels      map[string]context.CancelFunc
	rpcEarlyCancels map[string]time.Time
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
	controller := &Controller{cfg: cfg, store: memory, server: srv, nc: nc, js: js, rpcCancels: make(map[string]context.CancelFunc), rpcEarlyCancels: make(map[string]time.Time), ready: make(chan struct{}), requests: make(chan LifecycleRequest, 1)}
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
		for seq := from; seq <= stream.State.LastSeq; seq++ {
			message, err := c.js.GetMsg(durable.stream, seq)
			if errors.Is(err, nats.ErrMsgNotFound) {
				continue
			}
			if err != nil {
				return fmt.Errorf("inspect pending message in %s: %w", durable.stream, err)
			}
			if message.Header.Get("Nats-Msg-Id") == "" {
				return fmt.Errorf("invalid durable transport identity: stream %s contains unacknowledged messages without Nats-Msg-Id", durable.stream)
			}
		}
	}
	return nil
}

func (c *Controller) Run(ctx context.Context) error {
	if err := c.validatePendingTransportIdentities(); err != nil {
		return err
	}
	if _, err := c.nc.Subscribe(rpcSubject, func(msg *nats.Msg) { c.handleRPC(ctx, msg) }); err != nil {
		return fmt.Errorf("subscribe controller RPC: %w", err)
	}
	if _, err := c.nc.Subscribe(rpcCancelSubject, c.handleRPCCancel); err != nil {
		return fmt.Errorf("subscribe controller RPC cancellation: %w", err)
	}
	if err := c.nc.Flush(); err != nil {
		return fmt.Errorf("flush controller RPC subscription: %w", err)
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
	eventSub, err := eventBus.Subscribe(ctx, c.cfg.subject(), func(ctx context.Context, event goevents.Event) error {
		if err := c.handleEvent(ctx, event); err != nil {
			return fmt.Errorf("%w: %v", errRetryableDelivery, err)
		}
		return nil
	})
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

func (c *Controller) handleEvent(_ context.Context, delivery goevents.Event) error {
	c.gate.RLock()
	defer c.gate.RUnlock()
	if c.closed { return errRetryableDelivery }
	var event Event
	if err := json.Unmarshal(delivery.Data, &event); err != nil {
		return fmt.Errorf("decode durable event: %w", err)
	}
	// Keep real deliveries durable and unacknowledged until the installer
	// commits or rolls back its database snapshot. Health probes are safe.
	if event.Type != EventHealthProbe && UpgradeMaintenance(c.cfg) {
		return fmt.Errorf("%w: database recovery window is active", errRetryableDelivery)
	}
	if err := event.Validate(); err != nil {
		return err
	}
	if event.ID != delivery.ID {
		return fmt.Errorf("event ID %q differs from transport ID %q", event.ID, delivery.ID)
	}
	if event.ExecutionKey == "" {
		identity, err := agents.NewIdentity(event.Agent, event.Project, event.NativeID)
		if err != nil {
			return err
		}
		event.ExecutionKey = identity.Execution
	}
	if event.Type == EventHealthProbe {
		return nil // The event consumer and broker ACK are verified without a user memory write.
	}
	return c.store.ApplyDurableEvent(DurableEvent{
		ID: event.ID, Type: event.Type, Project: event.Project,
		ExecutionKey: event.ExecutionKey, Payload: event.Payload,
	})
}

func (c *Controller) handleCommand(ctx context.Context, delivery goevents.Event) error {
	c.gate.RLock()
	defer c.gate.RUnlock()
	if c.closed { return errRetryableDelivery }
	var command Command
	if err := json.Unmarshal(delivery.Data, &command); err != nil {
		return nil // malformed durable envelope cannot be retried usefully
	}
	if UpgradeMaintenance(c.cfg) {
		return fmt.Errorf("%w: database recovery window is active", errRetryableDelivery)
	}
	if err := command.Validate(); err != nil || command.ID != delivery.ID {
		c.replyProtocolError(command.Reply, protocol.CodeInvalidRequest, "invalid Mnemo durable command")
		return nil
	}
	raw, err := c.store.ApplyCommandContext(ctx, command.ID, command.Payload)
	if err != nil {
		// A failed transaction has no recorded outcome. Keep the delivery durable.
		return fmt.Errorf("%w: %v", errRetryableDelivery, err)
	}
	c.replyTo(command.Reply, raw)
	return nil
}

func (c *Controller) handleRPCCancel(message *nats.Msg) {
	if message == nil {
		return
	}
	cancelID := strings.TrimSpace(string(message.Data))
	if cancelID == "" {
		return
	}
	now := time.Now()
	c.rpcCancelsMu.Lock()
	cancel := c.rpcCancels[cancelID]
	if cancel == nil {
		c.recordEarlyRPCCancelLocked(cancelID, now)
	}
	c.rpcCancelsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *Controller) recordEarlyRPCCancelLocked(cancelID string, now time.Time) {
	if c.rpcEarlyCancels == nil {
		c.rpcEarlyCancels = make(map[string]time.Time)
	}
	cutoff := now.Add(-rpcEarlyCancelTTL)
	for id, recordedAt := range c.rpcEarlyCancels {
		if !recordedAt.After(cutoff) {
			delete(c.rpcEarlyCancels, id)
		}
	}
	if _, exists := c.rpcEarlyCancels[cancelID]; !exists && len(c.rpcEarlyCancels) >= rpcEarlyCancelLimit {
		var oldestID string
		var oldestTime time.Time
		for id, recordedAt := range c.rpcEarlyCancels {
			if oldestID == "" || recordedAt.Before(oldestTime) {
				oldestID = id
				oldestTime = recordedAt
			}
		}
		if oldestID != "" {
			delete(c.rpcEarlyCancels, oldestID)
		}
	}
	c.rpcEarlyCancels[cancelID] = now
}

func (c *Controller) rpcRequestContext(parent context.Context, message *nats.Msg) (context.Context, func()) {
	if parent == nil {
		parent = context.Background()
	}
	var reqCtx context.Context
	var cancel context.CancelFunc
	if message != nil && message.Header != nil {
		if raw := strings.TrimSpace(message.Header.Get(rpcDeadlineHeader)); raw != "" {
			if nanos, err := strconv.ParseInt(raw, 10, 64); err == nil {
				reqCtx, cancel = context.WithDeadline(parent, time.Unix(0, nanos))
			}
		}
	}
	if reqCtx == nil {
		reqCtx, cancel = context.WithCancel(parent)
	}
	var cancelID string
	if message != nil && message.Header != nil {
		cancelID = strings.TrimSpace(message.Header.Get(rpcCancelIDHeader))
	}
	if cancelID != "" {
		c.rpcCancelsMu.Lock()
		if _, canceled := c.rpcEarlyCancels[cancelID]; canceled {
			delete(c.rpcEarlyCancels, cancelID)
			c.rpcCancelsMu.Unlock()
			cancel()
			return reqCtx, cancel
		}
		if c.rpcCancels == nil {
			c.rpcCancels = make(map[string]context.CancelFunc)
		}
		c.rpcCancels[cancelID] = cancel
		c.rpcCancelsMu.Unlock()
	}
	return reqCtx, func() {
		if cancelID != "" {
			c.rpcCancelsMu.Lock()
			delete(c.rpcCancels, cancelID)
			c.rpcCancelsMu.Unlock()
		}
		cancel()
	}
}

func (c *Controller) handleRPC(parent context.Context, message *nats.Msg) {
	c.gate.RLock()
	defer c.gate.RUnlock()
	if c.closed { return }
	var request protocol.Request
	if err := json.Unmarshal(message.Data, &request); err != nil {
		c.replyProtocolError(message.Reply, protocol.CodeInvalidRequest, "invalid Mnemo request envelope")
		return
	}
	if err := request.Validate(); err != nil {
		c.replyProtocolError(message.Reply, protocol.CodeInvalidRequest, err.Error())
		return
	}
	spec, ok := request.Operation.Spec()
	if !ok || spec.Kind != protocol.KindQuery {
		c.replyProtocolError(message.Reply, protocol.CodeInvalidRequest, "only queries are permitted on the direct request channel")
		return
	}
	if request.Operation != protocol.OperationHealth && UpgradeMaintenance(c.cfg) {
		c.replyProtocolError(message.Reply, protocol.CodeUnavailable, "Mnemo upgrade in progress")
		return
	}
	reqCtx, cleanup := c.rpcRequestContext(parent, message)
	defer cleanup()
	if err := reqCtx.Err(); err != nil {
		c.replyProtocolError(message.Reply, protocol.CodeInternal, err.Error())
		return
	}
	payload, err := c.store.ExecuteProtocolRequest(reqCtx, message.Data)
	if err != nil {
		c.replyProtocolError(message.Reply, protocol.CodeInternal, err.Error())
		return
	}
	c.replyTo(message.Reply, payload)
}

func (c *Controller) replyProtocolError(subject string, code protocol.ErrorCode, message string) {
	data, _ := json.Marshal(protocol.Response{
		Version: protocol.Version, Error: &protocol.Error{Code: code, Message: message},
	})
	c.replyTo(subject, data)
}

func (c *Controller) replyTo(subject string, payload json.RawMessage) {
	if subject == "" { return }
	_ = c.nc.Publish(subject, payload)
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


// WaitUpgradeReady gives in-flight saves time to finish before an upgrade.
// Both durable consumers must remain drained for the full quiet period.
// A timeout leaves the old controller running; no messages are discarded.
func WaitUpgradeReady(ctx context.Context, cfg Config, quietPeriod time.Duration) error {
	if quietPeriod <= 0 {
		return fmt.Errorf("upgrade quiet period must be positive")
	}
	const pollInterval = 200 * time.Millisecond
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	var quietSince time.Time
	var lastPending error
	for {
		if err := ctx.Err(); err != nil {
			if lastPending != nil {
				return fmt.Errorf("upgrade blocked: pending saves did not finish within the grace period: %v: %w", lastPending, err)
			}
			return fmt.Errorf("upgrade grace period ended: %w", err)
		}
		err := CheckUpgradeReady(ctx, cfg)
		switch {
		case err == nil:
			lastPending = nil
			if quietSince.IsZero() {
				quietSince = time.Now()
			}
			if time.Since(quietSince) >= quietPeriod {
				return nil
			}
		case errors.Is(err, errUpgradePending):
			quietSince = time.Time{}
			lastPending = err
		default:
			return err
		}
		select {
		case <-ctx.Done():
			if lastPending != nil {
				return fmt.Errorf("upgrade blocked: pending saves did not finish within the grace period: %v: %w", lastPending, ctx.Err())
			}
			return fmt.Errorf("upgrade grace period ended: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

var errUpgradePending = errors.New("pending durable deliveries")

// CheckUpgradeReady inspects the running, pre-upgrade controller without
// altering stream, consumer, or message state. The installer calls it before
// replacing the binary. Both event and command streams must be fully drained.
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
		// JetStream's NumPending can lag immediately after a publish. The
		// consumer covers the entire stream, so every sequence past the ACK
		// floor is still in flight even if its pending counters read zero.
		// Never upgrade while an unacknowledged message could be dropped.
		behindAckFloor := stream.State.LastSeq > consumer.AckFloor.Stream
		if consumer.NumPending != 0 || consumer.NumAckPending != 0 || behindAckFloor {
			return fmt.Errorf("upgrade blocked: %w: durable %s has %d pending and %d awaiting acknowledgment (last sequence %d, ACK floor %d)",
				errUpgradePending, durable.consumer, consumer.NumPending, consumer.NumAckPending,
				stream.State.LastSeq, consumer.AckFloor.Stream)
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


// VerifyUpgrade proves that the controller can execute a durable mnemo/1
// command, read SQLite and acknowledge a real JetStream event. This is run by
// the installer automatically after the service restart, not by the user.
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

	probe, err := NewEvent(EventHealthProbe, "_mnemo_upgrade_probe", "upgrade", struct{}{})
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
	message, err := js.GetLastMsg(streamName, cfg.publishSubject(probe.Project), nats.Context(ctx))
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
