// Package sessionreaper detects exited local MCP processes and requests
// transport-owned session closure through the controller's message contract.
package sessionreaper

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// SessionReader exposes the controller's read-only transport inventory.
type SessionReader interface {
	ListOpenMCPInstances(context.Context) ([]protocol.MCPInstance, error)
}

// SessionCloser exposes the existing durable session.close command.
type SessionCloser interface {
	CloseSession(context.Context, string, protocol.SessionCloseInput) error
}

// SessionLifecycle is the capability needed by the orphan-session detector.
type SessionLifecycle interface {
	SessionReader
	SessionCloser
}

const requestTimeout = 15 * time.Second

// Reaper sweeps orphaned MCP sessions at start and then every Interval.
type Reaper struct {
	Lifecycle SessionLifecycle
	Alive     func(pid int) bool
	Interval  time.Duration
	Log       io.Writer
}

// Run sweeps until ctx is cancelled.
func (r Reaper) Run(ctx context.Context) {
	ticker := time.NewTicker(r.Interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		r.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r Reaper) sweep(ctx context.Context) {
	queryCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	instances, err := r.Lifecycle.ListOpenMCPInstances(queryCtx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			_, _ = fmt.Fprintf(r.Log, "mnemo controller: list open MCP instances: %v\n", err)
		}
		return
	}

	confirmed := 0
	for _, instance := range instances {
		if ctx.Err() != nil {
			return
		}
		if instance.PID <= 0 {
			continue // No usable process identity; exit is not established.
		}
		input := protocol.SessionCloseInput{
			InstanceID: instance.InstanceID, ExpectedPID: &instance.PID,
			ObservedTokens: instance.ObservedTokens,
		}
		if err := input.Validate(); err != nil || strings.TrimSpace(instance.CloseRequestID) == "" {
			_, _ = fmt.Fprintln(r.Log, "mnemo controller: invalid MCP instance inventory")
			continue
		}
		if r.Alive(instance.PID) {
			continue
		}

		commandCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		err := r.Lifecycle.CloseSession(commandCtx, instance.CloseRequestID, input)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				_, _ = fmt.Fprintf(r.Log, "mnemo controller: orphan cleanup not confirmed: %v\n", err)
			}
			continue
		}
		confirmed++
	}
	if confirmed > 0 {
		_, _ = fmt.Fprintf(r.Log, "mnemo controller: confirmed cleanup for %d exited MCP instances\n", confirmed)
	}
}
