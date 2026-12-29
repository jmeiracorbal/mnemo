package sessionreaper

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

type lifecycleStub struct {
	list  func(context.Context) ([]protocol.MCPInstance, error)
	close func(context.Context, string, protocol.SessionCloseInput) error
}

func (s lifecycleStub) ListOpenMCPInstances(ctx context.Context) ([]protocol.MCPInstance, error) {
	return s.list(ctx)
}

func (s lifecycleStub) CloseSession(ctx context.Context, id string, input protocol.SessionCloseInput) error {
	return s.close(ctx, id, input)
}

func TestReaperSweepsAtStartAndPeriodicallyUntilCancelled(t *testing.T) {
	sweeps := make(chan struct{}, 3)
	lifecycle := lifecycleStub{
		list: func(context.Context) ([]protocol.MCPInstance, error) {
			select {
			case sweeps <- struct{}{}:
			default:
			}
			return nil, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var log bytes.Buffer
	go func() {
		Reaper{Lifecycle: lifecycle, Alive: func(int) bool { return false }, Interval: 10 * time.Millisecond, Log: &log}.Run(ctx)
		close(done)
	}()
	deadline := time.After(2 * time.Second)
	for range 3 {
		select {
		case <-sweeps:
		case <-deadline:
			t.Fatal("periodic sweep was not executed")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reaper did not stop after cancellation")
	}
	if log.Len() != 0 {
		t.Fatalf("sweep without work logged %q", log.String())
	}
}

func TestReaperRequestsOnlyObservedExitedOwners(t *testing.T) {
	var log bytes.Buffer
	var calls []string
	token := strings.Repeat("a", 64)
	lifecycle := lifecycleStub{
		list: func(ctx context.Context) ([]protocol.MCPInstance, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("inventory query is unbounded")
			}
			return []protocol.MCPInstance{
				{InstanceID: "live", PID: 100, CloseRequestID: "live-request", ObservedTokens: []string{token}},
				{InstanceID: "dead", PID: 200, CloseRequestID: "dead-request", ObservedTokens: []string{token}},
				{InstanceID: "unknown", PID: 0, CloseRequestID: "unknown-request", ObservedTokens: []string{token}},
				{InstanceID: "other", PID: 300, CloseRequestID: "other-request", ObservedTokens: []string{token}},
			}, nil
		},
		close: func(ctx context.Context, id string, input protocol.SessionCloseInput) error {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("closure is unbounded")
			}
			calls = append(calls, id)
			if len(input.ObservedTokens) != 1 || input.ObservedTokens[0] != token {
				t.Fatalf("observed tokens changed: %+v", input)
			}
			switch id {
			case "dead-request":
				if input.InstanceID != "dead" || input.ExpectedPID == nil || *input.ExpectedPID != 200 {
					t.Fatalf("wrong observed owner: %+v", input)
				}
				return context.DeadlineExceeded
			case "other-request":
				if input.InstanceID != "other" || input.ExpectedPID == nil || *input.ExpectedPID != 300 {
					t.Fatalf("wrong observed owner: %+v", input)
				}
				return nil
			default:
				t.Fatalf("unexpected closure: %s %+v", id, input)
				return nil
			}
		},
	}
	reaper := Reaper{Lifecycle: lifecycle, Alive: func(pid int) bool { return pid == 100 }, Log: &log}
	reaper.sweep(context.Background())
	reaper.sweep(context.Background())
	if got := strings.Join(calls, ","); got != "dead-request,other-request,dead-request,other-request" {
		t.Fatalf("closure identities = %s", got)
	}
	if !strings.Contains(log.String(), "not confirmed") || !strings.Contains(log.String(), "confirmed cleanup for 1") {
		t.Fatalf("incorrect closure diagnostics: %q", log.String())
	}
}

func TestReaperReportsInventoryErrorsWithoutClosing(t *testing.T) {
	var log bytes.Buffer
	Reaper{
		Lifecycle: lifecycleStub{
			list: func(context.Context) ([]protocol.MCPInstance, error) { return nil, errors.New("inventory unavailable") },
			close: func(context.Context, string, protocol.SessionCloseInput) error {
				t.Fatal("closure after failed inventory")
				return nil
			},
		},
		Log: &log,
	}.sweep(context.Background())
	if !strings.Contains(log.String(), "inventory unavailable") {
		t.Fatalf("missing query diagnostic: %q", log.String())
	}
}
