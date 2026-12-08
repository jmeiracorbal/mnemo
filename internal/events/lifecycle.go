package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/procstate"
	"github.com/nats-io/nats.go"
)

const ControllerStateFilename = "controller.state.json"
const lifecycleSubject = "mnemo.controller.lifecycle"

const (
	PhaseRecovering = "recovering"
	PhaseRunning = "running"
	PhaseRestarting = "restarting"
	PhaseStopping = "stopping"
	PhaseStopped = "stopped"
	PhaseFailed = "failed"
	ConfigurationSynced = "synced"
	ConfigurationChanged = "changed"
	ConfigurationInvalid = "invalid"
	ConfigurationDeferred = "deferred"
	ActionRestart = "restart"
	ActionStop = "stop"
)

// ControllerState is runtime metadata, not a second configuration source.
// The fingerprint and port describe the controller generation actually started.
type ControllerState struct {
	Generation string `json:"generation"`
	PID int `json:"pid"`
	Port int `json:"port"`
	Phase string `json:"phase"`
	Configuration string `json:"configuration"`
	AppliedFingerprint string `json:"applied_fingerprint"`
	DesiredFingerprint string `json:"desired_fingerprint,omitempty"`
	PendingEvents uint64 `json:"pending_events"`
	PendingCommands uint64 `json:"pending_commands"`
	Error string `json:"error,omitempty"`
}

// Fingerprint ignores TOML formatting and map ordering.
func (c Config) Fingerprint() string {
	// All extension fields are typed scalar values and map keys are sorted by
	// encoding/json. LoadConfig already orders namespaces.
	body, err := json.Marshal(struct {
		Port int
		Extensions any
	}{c.Port, c.Extensions})
	if err != nil {
		panic(err) // Config contains only JSON-serializable typed fields.
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func ReadControllerState(root string) (ControllerState, error) {
	var state ControllerState
	if !filepath.IsAbs(root) { return state, fmt.Errorf("controller data directory must be absolute") }
	body, err := os.ReadFile(filepath.Join(root, ControllerStateFilename))
	if err != nil { return state, err }
	if err := json.Unmarshal(body, &state); err != nil { return state, fmt.Errorf("read controller state: %w", err) }
	if state.Generation == "" || state.PID <= 0 || state.Port < 1 || state.Port > 65535 {
		return state, fmt.Errorf("invalid controller state")
	}
	return state, nil
}

func (s ControllerState) Live() bool {
	return procstate.Alive(s.PID) && s.Phase != PhaseStopped && s.Phase != PhaseFailed
}

func (s ControllerState) ConnectionConfig(root string) Config {
	return Config{Port: s.Port, DataDir: filepath.Join(root, "events")}
}

// LoadActiveConfig is the only client endpoint discovery path. A changed or
// invalid TOML does not redirect clients away from the live generation.
func LoadActiveConfig(root string) (Config, error) {
	state, err := ReadControllerState(root)
	if err != nil { return Config{}, fmt.Errorf("controller is unavailable: %w", err) }
	if !state.Live() || (state.Phase != PhaseRunning && state.Phase != PhaseRecovering) {
		return Config{}, fmt.Errorf("controller is unavailable (phase %s)", state.Phase)
	}
	return state.ConnectionConfig(root), nil
}

func writeControllerState(root string, state ControllerState) error {
	body, err := json.MarshalIndent(state, "", "  ")
	if err != nil { return err }
	path := filepath.Join(root, ControllerStateFilename)
	temp, err := os.CreateTemp(root, ".controller-state-*")
	if err != nil { return err }
	defer func() { _ = os.Remove(temp.Name()) }()
	if _, err := temp.Write(append(body, '\n')); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil { return err }
	return os.Rename(temp.Name(), path)
}

func (c *Controller) initializeLifecycle() error {
	if c.cfg.rootDir == "" { return nil } // Explicit transport fixtures own no installation state.
	c.recoveryTargets = make(map[string]uint64, 2)
	for _, name := range []string{streamName, commandStreamName} {
		info, err := c.js.StreamInfo(name)
		if err != nil { return err }
		c.recoveryTargets[name] = info.State.LastSeq
	}
	state := ControllerState{
		Generation: uuid.NewString(),
		PID: os.Getpid(),
		Port: c.cfg.Port,
		Phase: PhaseRecovering,
		Configuration: ConfigurationSynced,
		AppliedFingerprint: c.cfg.Fingerprint(),
		DesiredFingerprint: c.cfg.Fingerprint(),
	}
	if err := writeControllerState(c.cfg.rootDir, state); err != nil { return err }
	c.runtimeState = state
	return nil
}

// State and SetState are owned by the installation lifecycle goroutine.
// The immutable generation is also used to reject stale administrative requests.
func (c *Controller) State() ControllerState { return c.runtimeState }

func (c *Controller) SetState(state ControllerState) error {
	if state == c.runtimeState { return nil }
	if err := writeControllerState(c.cfg.rootDir, state); err != nil { return err }
	c.runtimeState = state
	return nil
}

func (c *Controller) Ready() <-chan struct{} { return c.ready }
func (c *Controller) LifecycleRequests() <-chan LifecycleRequest { return c.requests }

// RecoveryProgress reports the work present at generation startup separately
// from new arrivals. It never resets an acknowledgment floor or consumer.
func (c *Controller) RecoveryProgress() (bool, uint64, uint64, error) {
	complete := true
	var counts [2]uint64
	for i, item := range []struct{ stream, consumer string }{
		{streamName, consumerName},
		{commandStreamName, commandConsumerName},
	} {
		info, err := c.js.ConsumerInfo(item.stream, item.consumer)
		if err != nil { return false, 0, 0, err }
		if info.AckFloor.Stream < c.recoveryTargets[item.stream] { complete = false }
		counts[i] = info.NumPending + uint64(info.NumAckPending)
	}
	return complete, counts[0], counts[1], nil
}

type LifecycleRequest struct {
	Action string
	Result chan error
	Responded chan struct{}
}

type lifecycleMessage struct {
	Generation string `json:"generation"`
	Action string `json:"action"`
}

func (c *Controller) handleLifecycleRequest(ctx context.Context, generation string, msg *nats.Msg) {
	var input lifecycleMessage
	// Generation is captured before accepting administrative requests.
	if err := json.Unmarshal(msg.Data, &input); err != nil ||
		(input.Action != ActionRestart && input.Action != ActionStop) ||
		input.Generation != generation {
		_ = msg.Respond([]byte("invalid or stale lifecycle request"))
		return
	}
	request := LifecycleRequest{Action: input.Action, Result: make(chan error, 1), Responded: make(chan struct{})}
	defer close(request.Responded)
	select {
	case c.requests <- request:
	default:
		_ = msg.Respond([]byte("controller lifecycle request already pending"))
		return
	}
	select {
	case err := <-request.Result:
		response := ""
		if err != nil { response = err.Error() }
		_ = msg.Respond([]byte(response))
		_ = c.nc.FlushTimeout(time.Second)
	case <-ctx.Done():
		_ = msg.Respond([]byte("controller is stopping"))
	}
}

// RequestLifecycle uses a private, installation-local control subject, not a
// public memory operation. The caller must verify the resulting generation.
func RequestLifecycle(ctx context.Context, root string, state ControllerState, action string) error {
	if !state.Live() { return fmt.Errorf("controller is not running") }
	nc, err := nats.Connect(state.ConnectionConfig(root).URL(), nats.Timeout(2*time.Second))
	if err != nil { return err }
	defer nc.Close()
	body, err := json.Marshal(lifecycleMessage{Generation: state.Generation, Action: action})
	if err != nil { return err }
	msg, err := nc.RequestWithContext(ctx, lifecycleSubject, body)
	if err != nil { return err }
	if len(msg.Data) != 0 { return fmt.Errorf("controller lifecycle: %s", msg.Data) }
	return nil
}
