package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/spf13/cobra"
)

func controllerStatusCommand() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use: "status",
		Short: "Inspect the live controller and configuration state",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runControllerStatus(cmd.OutOrStdout(), jsonOutput) },
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print structured controller status")
	return cmd
}

func runControllerStatus(out io.Writer, jsonOutput bool) error {
	cfg, err := store.DefaultConfig()
	if err != nil { return err }
	state, err := events.ReadControllerState(cfg.DataDir)
	if os.IsNotExist(err) {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil { return homeErr }
		if err := confirmManagedControllerStopped(home); err != nil { return err }
		if jsonOutput { return json.NewEncoder(out).Encode(map[string]string{"phase": events.PhaseStopped}) }
		_, err = fmt.Fprintln(out, "Controller: stopped")
		return err
	}
	if err != nil { return err }
	if !state.Live() && state.Phase != events.PhaseStopped && state.Phase != events.PhaseFailed {
		state.Phase = events.PhaseFailed
		state.Error = "controller process is no longer running"
	}
	if state.Phase == events.PhaseRunning || state.Phase == events.PhaseRecovering {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := events.CheckHealth(ctx, state.ConnectionConfig(cfg.DataDir)); err != nil {
			state.Phase = events.PhaseFailed
			state.Error = err.Error()
		}
	}
	if jsonOutput { return json.NewEncoder(out).Encode(state) }
	_, err = fmt.Fprintf(out, "Controller:     %s\nConfiguration:  %s\nGeneration:     %s\nPort:           %d\nPending events: %d\nPending commands: %d\n", state.Phase, state.Configuration, state.Generation, state.Port, state.PendingEvents, state.PendingCommands)
	if err != nil { return err }
	if state.Error != "" { _, err = fmt.Fprintf(out, "Detail:         %s\n", state.Error) }
	return err
}

func runControllerStart(out io.Writer) error {
	cfg, err := store.DefaultConfig()
	if err != nil { return err }
	if _, err := events.LoadConfig(cfg.DataDir); err != nil { return err }
	home, err := os.UserHomeDir()
	if err != nil { return err }
	previous := ""
	state, err := events.ReadControllerState(cfg.DataDir)
	if err == nil {
		if state.Live() && state.Phase == events.PhaseRunning {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := events.CheckHealth(ctx, state.ConnectionConfig(cfg.DataDir)); err != nil { return err }
			_, err = fmt.Fprintln(out, "Controller is already running.")
			return err
		}
		if state.Live() { return fmt.Errorf("controller is %s", state.Phase) }
		previous = state.Generation
	} else if !os.IsNotExist(err) { return err }
	if err := startControllerService(home); err != nil { return err }
	ctx, cancel := context.WithTimeout(context.Background(), controllerLifecycleTimeout)
	defer cancel()
	if _, err := waitControllerGeneration(ctx, cfg.DataDir, previous); err != nil { return err }
	_, err = fmt.Fprintln(out, "Controller started successfully.")
	return err
}

func runControllerRestart(out io.Writer) error {
	cfg, err := store.DefaultConfig()
	if err != nil { return err }
	state, err := events.ReadControllerState(cfg.DataDir)
	if err != nil { return err }
	if state.Phase != events.PhaseRunning && state.Phase != events.PhaseRecovering {
		return fmt.Errorf("controller is %s; restart requires a running controller", state.Phase)
	}
	ctx, cancel := context.WithTimeout(context.Background(), controllerLifecycleTimeout)
	defer cancel()
	if err := events.RequestLifecycle(ctx, cfg.DataDir, state, events.ActionRestart); err != nil { return err }
	if _, err := waitControllerGeneration(ctx, cfg.DataDir, state.Generation); err != nil { return err }
	_, err = fmt.Fprintln(out, "Controller restarted successfully; pending durable work recovered.")
	return err
}
