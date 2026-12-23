package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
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

type earlyCancelTestStore struct {
	mu           sync.Mutex
	executedIDs  []string
	blockID      string
	firstStarted chan struct{}
	releaseFirst chan struct{}
}

func (*earlyCancelTestStore) InstallExtensionSchemas(context.Context, []protocol.ExtensionSchema) error {
	return nil
}

func (*earlyCancelTestStore) ApplyDurableEvent(DurableEvent) error {
	return nil
}

func (*earlyCancelTestStore) ApplyCommandContext(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.RawMessage(`null`), nil
}

func (s *earlyCancelTestStore) ExecuteProtocolRequest(ctx context.Context, payload json.RawMessage) (json.RawMessage, error) {
	var req protocol.Request
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.executedIDs = append(s.executedIDs, req.RequestID)
	shouldBlock := req.RequestID == s.blockID
	s.mu.Unlock()
	if shouldBlock {
		select {
		case s.firstStarted <- struct{}{}:
		default:
		}
		select {
		case <-s.releaseFirst:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return json.Marshal(protocol.Response{Version: protocol.Version})
}

func TestCallPropagatesEarlyCancellationBeforeRegistration(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	req1, err := protocol.NewRequest(protocol.OperationStatsGet, "req-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req2, err := protocol.NewRequest(protocol.OperationStatsGet, "req-2", nil)
	if err != nil {
		t.Fatal(err)
	}
	req3, err := protocol.NewRequest(protocol.OperationStatsGet, "req-3", nil)
	if err != nil {
		t.Fatal(err)
	}

	store := &earlyCancelTestStore{
		blockID:      req1.RequestID,
		firstStarted: make(chan struct{}, 1),
		releaseFirst: make(chan struct{}),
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

	observerNC, err := nats.Connect(cfg.URL(), nats.Timeout(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observerNC.Close)
	req2Observed := make(chan struct{}, 1)
	if _, err := observerNC.Subscribe(rpcSubject, func(msg *nats.Msg) {
		var observed protocol.Request
		if json.Unmarshal(msg.Data, &observed) == nil && observed.RequestID == req2.RequestID {
			select {
			case req2Observed <- struct{}{}:
			default:
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := observerNC.Flush(); err != nil {
		t.Fatal(err)
	}

	call1Done := make(chan error, 1)
	go func() {
		var resp protocol.Response
		call1Done <- Call(context.Background(), cfg, req1, &resp)
	}()
	select {
	case <-store.firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first request never reached controller store")
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	call2Done := make(chan error, 1)
	go func() {
		var resp protocol.Response
		call2Done <- Call(ctx2, cfg, req2, &resp)
	}()
	select {
	case <-req2Observed:
	case <-time.After(2 * time.Second):
		t.Fatal("second request was never published to RPC subject")
	}

	cancel2()
	select {
	case err := <-call2Done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Call 2 error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Call 2 did not return after cancel")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		controller.rpcCancelsMu.Lock()
		recorded := len(controller.rpcEarlyCancels)
		controller.rpcCancelsMu.Unlock()
		if recorded == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected early cancel to be recorded before registration, got %d", recorded)
		}
		time.Sleep(5 * time.Millisecond)
	}

	close(store.releaseFirst)
	select {
	case err := <-call1Done:
		if err != nil {
			t.Fatalf("Call 1 error = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Call 1 did not finish after release")
	}

	var resp3 protocol.Response
	if err := Call(context.Background(), cfg, req3, &resp3); err != nil {
		t.Fatalf("Call 3 error = %v, want nil", err)
	}

	store.mu.Lock()
	gotIDs := append([]string(nil), store.executedIDs...)
	store.mu.Unlock()
	if len(gotIDs) != 2 || gotIDs[0] != req1.RequestID || gotIDs[1] != req3.RequestID {
		t.Fatalf("executed request IDs = %v, want [%s %s]", gotIDs, req1.RequestID, req3.RequestID)
	}

	controller.rpcCancelsMu.Lock()
	earlyRemaining := len(controller.rpcEarlyCancels)
	activeRemaining := len(controller.rpcCancels)
	controller.rpcCancelsMu.Unlock()
	if earlyRemaining != 0 || activeRemaining != 0 {
		t.Fatalf("remaining cancel entries early=%d active=%d, want 0/0", earlyRemaining, activeRemaining)
	}
}

func TestControllerEarlyRPCCancelConsumesRecordedID(t *testing.T) {
	controller := &Controller{}
	controller.handleRPCCancel(&nats.Msg{Data: []byte("cancel-early-1")})

	reqCtx, cleanup := controller.rpcRequestContext(context.Background(), &nats.Msg{
		Header: nats.Header{rpcCancelIDHeader: []string{"cancel-early-1"}},
	})
	defer cleanup()

	if !errors.Is(reqCtx.Err(), context.Canceled) {
		t.Fatalf("rpcRequestContext Err = %v, want context.Canceled", reqCtx.Err())
	}

	controller.rpcCancelsMu.Lock()
	earlyRemaining := len(controller.rpcEarlyCancels)
	activeRemaining := len(controller.rpcCancels)
	controller.rpcCancelsMu.Unlock()
	if earlyRemaining != 0 || activeRemaining != 0 {
		t.Fatalf("remaining cancel entries early=%d active=%d, want 0/0", earlyRemaining, activeRemaining)
	}
}

func TestControllerEarlyRPCCancelExpirationAndLimit(t *testing.T) {
	controller := &Controller{}
	base := time.Unix(1_700_000_000, 0)

	controller.rpcCancelsMu.Lock()
	controller.recordEarlyRPCCancelLocked("expired", base)
	controller.recordEarlyRPCCancelLocked("fresh", base.Add(rpcEarlyCancelTTL-time.Second))
	controller.recordEarlyRPCCancelLocked("trigger-prune", base.Add(rpcEarlyCancelTTL))
	_, expiredStillPresent := controller.rpcEarlyCancels["expired"]
	_, freshStillPresent := controller.rpcEarlyCancels["fresh"]
	controller.rpcCancelsMu.Unlock()

	if expiredStillPresent {
		t.Fatal("expired early cancel ID was not pruned")
	}
	if !freshStillPresent {
		t.Fatal("fresh early cancel ID was unexpectedly pruned")
	}

	controller = &Controller{}
	controller.rpcCancelsMu.Lock()
	for i := range rpcEarlyCancelLimit + 1 {
		controller.recordEarlyRPCCancelLocked(fmt.Sprintf("cancel-%d", i), base.Add(time.Duration(i)*time.Millisecond))
	}
	count := len(controller.rpcEarlyCancels)
	_, oldestStillPresent := controller.rpcEarlyCancels["cancel-0"]
	_, newestPresent := controller.rpcEarlyCancels[fmt.Sprintf("cancel-%d", rpcEarlyCancelLimit)]
	controller.rpcCancelsMu.Unlock()

	if count != rpcEarlyCancelLimit {
		t.Fatalf("early cancel map len = %d, want %d", count, rpcEarlyCancelLimit)
	}
	if oldestStillPresent {
		t.Fatal("oldest early cancel ID was not evicted at capacity limit")
	}
	if !newestPresent {
		t.Fatal("newest early cancel ID was not retained")
	}
}
