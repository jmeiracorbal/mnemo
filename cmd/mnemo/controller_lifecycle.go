package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/procstate"
	"github.com/jmeiracorbal/mnemo/v2/internal/sessionreaper"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
)

const configurationPollInterval = 500 * time.Millisecond
const controllerLifecycleTimeout = 60 * time.Second

var _ sessionreaper.SessionLifecycle = (*client.Client)(nil)

// runController owns every generation of the installation controller. Native
// managers own the process; a configuration restart closes and reconstructs
// the controller, SQLite and JetStream in that process. No hot reload occurs.
func runController() error {
	if err := recoverControllerStartup(); err != nil { return err }
	cfg, err := store.DefaultConfig()
	if err != nil { return err }
	cfg.AllowUpgradeMaintenance = true
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runControllerLifecycle(ctx, cfg)
}

func runControllerLifecycle(ctx context.Context, storeConfig store.Config) error {
	cfg, err := events.LoadConfig(storeConfig.DataDir)
	if err != nil { return err }
	for ctx.Err() == nil {
		next, restart, err := runControllerGeneration(ctx, storeConfig, cfg)
		if err != nil { return err }
		if !restart { return nil }
		cfg = next
	}
	return nil
}

func runControllerGeneration(parent context.Context, storeConfig store.Config, cfg events.Config) (next events.Config, restart bool, result error) {
	memory, err := store.New(storeConfig)
	if err != nil { return next, false, err }
	controller, err := events.NewController(cfg, memory)
	if err != nil { return next, false, errors.Join(err, memory.Close()) }

	ctx, cancel := context.WithCancel(parent)
	done := make(chan error, 1)
	go func() { done <- controller.Run(ctx) }()
	var reaped chan struct{}
	defer func() {
		cancel()
		if reaped != nil { <-reaped }
		if done != nil { result = errors.Join(result, <-done) }
		controller.Close()
		result = errors.Join(result, memory.Close())
		state := controller.State()
		if result != nil {
			state.Phase = events.PhaseFailed
			state.Error = result.Error()
		} else if !restart {
			state.Phase = events.PhaseStopped
		}
		result = errors.Join(result, controller.SetState(state))
	}()

	select {
	case <-controller.Ready():
	case err := <-done:
		done = nil
		return next, false, err
	case <-parent.Done():
		return next, false, nil
	}

	api, err := client.New(storeConfig.DataDir)
	if err != nil { return next, false, err }
	reaped = make(chan struct{})
	go func() {
		defer close(reaped)
		sessionreaper.Reaper{
			Lifecycle: api,
			Alive: procstate.Alive,
			Interval: orphanedSessionSweepInterval,
			Log: os.Stderr,
		}.Run(ctx)
	}()

	ticker := time.NewTicker(configurationPollInterval)
	defer ticker.Stop()
	var stableFingerprint string
	for {
		select {
		case err := <-done:
			done = nil
			return next, false, err
		case <-parent.Done():
			state := controller.State()
			state.Phase = events.PhaseStopping
			return next, false, controller.SetState(state)
		case request := <-controller.LifecycleRequests():
			if request.Action == events.ActionStop {
				state := controller.State()
				state.Phase = events.PhaseStopping
				err := controller.SetState(state)
				request.Result <- err
				<-request.Responded
				if err != nil { return next, false, err }
				return next, false, nil
			}
			candidate, err := checkControllerConfiguration(ctx, memory, cfg)
			state := controller.State()
			if err == nil {
				state.Phase = events.PhaseRestarting
				state.DesiredFingerprint = candidate.Fingerprint()
				state.Error = ""
				if state.DesiredFingerprint != state.AppliedFingerprint {
					state.Configuration = events.ConfigurationChanged
				}
				err = controller.SetState(state)
			}
			request.Result <- err
			<-request.Responded
			if err == nil { return candidate, true, nil }
		case <-ticker.C:
		}

		state := controller.State()
		complete, pendingEvents, pendingCommands, err := controller.RecoveryProgress()
		if err != nil { return next, false, err }
		state.PendingEvents, state.PendingCommands = pendingEvents, pendingCommands
		state.Phase = events.PhaseRecovering
		if complete { state.Phase = events.PhaseRunning }
		candidate, err := events.LoadConfig(storeConfig.DataDir)
		switch {
		case err != nil:
			state.Configuration = events.ConfigurationInvalid
			state.DesiredFingerprint = ""
			state.Error = err.Error()
			stableFingerprint = ""
		case candidate.Fingerprint() == state.AppliedFingerprint:
			state.Configuration = events.ConfigurationSynced
			state.DesiredFingerprint = state.AppliedFingerprint
			state.Error = ""
			stableFingerprint = ""
		default:
			hash := candidate.Fingerprint()
			state.DesiredFingerprint = hash
			state.Configuration = events.ConfigurationChanged
			state.Error = ""
			if events.UpgradeMaintenance(cfg) {
				state.Configuration = events.ConfigurationDeferred
				state.Error = "release maintenance is active"
				stableFingerprint = ""
			} else if err := validateControllerConfiguration(ctx, memory, cfg, candidate); err != nil {
				state.Configuration = events.ConfigurationInvalid
				state.Error = err.Error()
				stableFingerprint = ""
			} else if hash == stableFingerprint {
				state.Phase = events.PhaseRestarting
				if err := controller.SetState(state); err != nil { return next, false, err }
				return candidate, true, nil
			} else {
				// Require two observations of the same normalized configuration.
				stableFingerprint = hash
			}
		}
		if err := controller.SetState(state); err != nil { return next, false, err }
	}
}

func checkControllerConfiguration(ctx context.Context, memory *store.Store, active events.Config) (events.Config, error) {
	root := memory.DataDir()
	candidate, err := events.LoadConfig(root)
	if err != nil { return candidate, err }
	return candidate, validateControllerConfiguration(ctx, memory, active, candidate)
}

func validateControllerConfiguration(ctx context.Context, memory *store.Store, active, candidate events.Config) error {
	if events.UpgradeMaintenance(active) { return fmt.Errorf("release maintenance is active") }
	if err := memory.ValidateExtensionSchemas(ctx, candidate.Extensions); err != nil { return err }
	if candidate.Port != active.Port {
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", candidate.Port))
		if err != nil { return fmt.Errorf("configured controller port is unavailable: %w", err) }
		if err := listener.Close(); err != nil { return err }
	}
	return nil
}

func waitControllerGeneration(ctx context.Context, root, previous string) (events.ControllerState, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var state events.ControllerState
	var last error
	for {
		current, err := events.ReadControllerState(root)
		if err == nil {
			state = current
			if state.Generation != previous && state.Phase == events.PhaseRunning && state.Live() {
				cfg := state.ConnectionConfig(root)
				if err := events.CheckHealth(ctx, cfg); err == nil { return state, nil } else { last = err }
			}
			if state.Generation != previous && state.Phase == events.PhaseFailed {
				return state, fmt.Errorf("controller failed: %s", state.Error)
			}
		} else { last = err }
		select {
		case <-ctx.Done():
			return state, fmt.Errorf("controller did not finish starting/recovering (phase %s, error %v): %w", state.Phase, last, ctx.Err())
		case <-ticker.C:
		}
	}
}
