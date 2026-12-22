package events

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

type rpcContextTestStore struct {
	started     chan struct{}
	observedErr chan error
	hasDeadline chan bool
}

func (*rpcContextTestStore) InstallExtensionSchemas(context.Context, []protocol.ExtensionSchema) error {
	return nil
}

func (*rpcContextTestStore) ApplyDurableEvent(DurableEvent) error {
	return nil
}

func (*rpcContextTestStore) ApplyCommandContext(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.RawMessage(`null`), nil
}

func (s *rpcContextTestStore) ExecuteProtocolRequest(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	_, ok := ctx.Deadline()
	select {
	case s.hasDeadline <- ok:
	default:
	}
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case s.observedErr <- ctx.Err():
	default:
	}
	return nil, ctx.Err()
}

func TestCallFailsFastWhenContextAlreadyCanceled(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var resp protocol.Response
	err = Call(ctx, cfg, req, &resp)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Call with canceled context = %v, want context.Canceled", err)
	}
}

func TestCallPropagatesDeadlineToControllerStore(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	store := &rpcContextTestStore{
		started:     make(chan struct{}, 1),
		observedErr: make(chan error, 1),
		hasDeadline: make(chan bool, 1),
	}
	controller, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- controller.Run(runCtx) }()
	t.Cleanup(func() {
		stopRun()
		<-runDone
		controller.Close()
	})
	select {
	case <-controller.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("controller did not become ready")
	}

	req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	var resp protocol.Response
	err = Call(ctx, cfg, req, &resp)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Call error = %v, want context.DeadlineExceeded", err)
	}
	select {
	case ok := <-store.hasDeadline:
		if !ok {
			t.Fatal("controller store context did not carry request deadline")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("controller store was never invoked")
	}
	select {
	case storeErr := <-store.observedErr:
		if !errors.Is(storeErr, context.DeadlineExceeded) {
			t.Fatalf("controller store error = %v, want context.DeadlineExceeded", storeErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("controller store did not observe deadline expiration")
	}
}

func TestCallPropagatesCancellationToControllerStore(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	store := &rpcContextTestStore{
		started:     make(chan struct{}, 1),
		observedErr: make(chan error, 1),
		hasDeadline: make(chan bool, 1),
	}
	controller, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- controller.Run(runCtx) }()
	t.Cleanup(func() {
		stopRun()
		<-runDone
		controller.Close()
	})
	select {
	case <-controller.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("controller did not become ready")
	}

	req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	callDone := make(chan error, 1)
	go func() {
		var resp protocol.Response
		callDone <- Call(ctx, cfg, req, &resp)
	}()

	select {
	case <-store.started:
	case <-time.After(2 * time.Second):
		t.Fatal("controller store was never invoked")
	}

	cancel()

	select {
	case err := <-callDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Call error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Call did not return after cancel")
	}
	select {
	case storeErr := <-store.observedErr:
		if !errors.Is(storeErr, context.Canceled) {
			t.Fatalf("controller store error = %v, want context.Canceled", storeErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("controller store did not observe request cancellation")
	}
}
