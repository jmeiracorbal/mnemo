package events

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

type rpcContextTestStore struct {
	queryStarted   chan struct{}
	queryHasDeadl  chan bool
	queryObserved  chan error
	cmdStarted     chan struct{}
	cmdRelease     chan struct{}
	cmdCompleted   chan error
}

func (*rpcContextTestStore) InstallExtensionSchemas(context.Context, []protocol.ExtensionSchema) error {
	return nil
}

func (*rpcContextTestStore) RecordRejectedDelivery(context.Context, protocol.DeliveryKind, protocol.DeliveryIdentity, protocol.DeliveryReason) (json.RawMessage, error) {
	return nil, nil
}

func (*rpcContextTestStore) ApplyDurableEvent(context.Context, protocol.DeliveryIdentity, protocol.Event) error {
	return nil
}

func (s *rpcContextTestStore) ApplyCommand(ctx context.Context, _ protocol.DeliveryIdentity, _ json.RawMessage) (json.RawMessage, error) {
	select {
	case s.cmdStarted <- struct{}{}:
	default:
	}
	select {
	case <-s.cmdRelease:
	case <-ctx.Done():
		select {
		case s.cmdCompleted <- ctx.Err():
		default:
		}
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		select {
		case s.cmdCompleted <- err:
		default:
		}
		return nil, err
	}
	select {
	case s.cmdCompleted <- nil:
	default:
	}
	return json.Marshal(protocol.Response{
		Version:   protocol.Version,
		RequestID: "req-durable",
		Payload:   json.RawMessage(`{}`),
	})
}

func (s *rpcContextTestStore) ExecuteProtocolRequest(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	_, ok := ctx.Deadline()
	select {
	case s.queryHasDeadl <- ok:
	default:
	}
	select {
	case s.queryStarted <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case s.queryObserved <- ctx.Err():
	default:
	}
	return nil, ctx.Err()
}

func startContextTestController(t *testing.T, store ControllerStore) (Config, context.CancelFunc, <-chan error) {
	t.Helper()
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- controller.Run(runCtx) }()
	t.Cleanup(func() {
		stopRun()
		if runErr := <-runDone; runErr != nil {
			t.Errorf("controller Run error = %v", runErr)
		}
		controller.Close()
	})
	select {
	case <-controller.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("controller did not become ready")
	}
	return cfg, stopRun, runDone
}

func TestCallTransportContextHandling(t *testing.T) {
	t.Run("fails fast on nil or already canceled context", func(t *testing.T) {
		cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
		req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
		if err != nil {
			t.Fatal(err)
		}

		var resp protocol.Response
		if err := Call(nil, cfg, req, &resp); err == nil { //nolint:staticcheck // intentionally testing nil context rejection
			t.Fatal("Call with nil context succeeded, want error")
		}

		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if err := Call(canceled, cfg, req, &resp); !errors.Is(err, context.Canceled) {
			t.Fatalf("Call with canceled context = %v, want context.Canceled", err)
		}
	})

	t.Run("propagates query deadline to controller store", func(t *testing.T) {
		store := &rpcContextTestStore{
			queryStarted:  make(chan struct{}, 1),
			queryHasDeadl: make(chan bool, 1),
			queryObserved: make(chan error, 1),
		}
		cfg, _, _ := startContextTestController(t, store)

		req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()

		var resp protocol.Response
		err = Call(ctx, cfg, req, &resp)
		if err == nil && resp.Error != nil {
			err = resp.Error
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Call error = %v, want context.DeadlineExceeded", err)
		}
		select {
		case ok := <-store.queryHasDeadl:
			if !ok {
				t.Fatal("controller store context did not carry transport deadline")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("controller store was never invoked")
		}
		select {
		case storeErr := <-store.queryObserved:
			if !errors.Is(storeErr, context.DeadlineExceeded) {
				t.Fatalf("controller store error = %v, want context.DeadlineExceeded", storeErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("controller store did not observe deadline expiration")
		}
	})

	t.Run("controller shutdown cancels in-flight query under controller-owned context", func(t *testing.T) {
		store := &rpcContextTestStore{
			queryStarted:  make(chan struct{}, 1),
			queryHasDeadl: make(chan bool, 1),
			queryObserved: make(chan error, 1),
		}
		cfg, stopRun, _ := startContextTestController(t, store)

		req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		type callResult struct {
			resp protocol.Response
			err  error
		}
		callDone := make(chan callResult, 1)
		go func() {
			var resp protocol.Response
			err := Call(context.Background(), cfg, req, &resp)
			callDone <- callResult{resp: resp, err: err}
		}()

		select {
		case <-store.queryStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("controller store was never invoked")
		}

		stopRun()

		select {
		case storeErr := <-store.queryObserved:
			if !errors.Is(storeErr, context.Canceled) {
				t.Fatalf("controller store error = %v, want context.Canceled", storeErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("controller store did not observe controller shutdown")
		}
		select {
		case res := <-callDone:
			if res.err == nil && !errors.Is(res.resp.Error, context.Canceled) {
				t.Fatalf("controller shutdown returned an unexpected protocol result: %+v", res.resp)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Call did not return after controller shutdown")
		}
	})

	t.Run("accepted durable command completes independently of caller cancellation", func(t *testing.T) {
		store := &rpcContextTestStore{
			cmdStarted:   make(chan struct{}, 1),
			cmdRelease:   make(chan struct{}),
			cmdCompleted: make(chan error, 1),
		}
		cfg, _, _ := startContextTestController(t, store)

		req, err := protocol.NewRequest(protocol.OperationSessionClose, "req-durable", protocol.SessionCloseInput{
			InstanceID: "inst-durable",
		})
		if err != nil {
			t.Fatal(err)
		}

		callerCtx, cancelCaller := context.WithCancel(context.Background())
		callDone := make(chan error, 1)
		go func() {
			var resp protocol.Response
			callDone <- Call(callerCtx, cfg, req, &resp)
		}()

		select {
		case <-store.cmdStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("durable command never reached controller store")
		}

		cancelCaller()
		select {
		case err := <-callDone:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Call error = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Call did not return after caller cancellation")
		}

		close(store.cmdRelease)
		select {
		case cmdErr := <-store.cmdCompleted:
			if cmdErr != nil {
				t.Fatalf("durable command failed after caller cancel: %v", cmdErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("durable command did not finish under controller context")
		}
	})
}

func TestMalformedQueryDeadlineIsRejectedBeforeDispatch(t *testing.T) {
	store := &rpcContextTestStore{queryStarted: make(chan struct{}, 1)}
	cfg, _, _ := startContextTestController(t, store)
	nc, err := nats.Connect(cfg.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, values := range [][]string{{""}, {"not-a-deadline"}, {"9223372036854775808"}, {"1", "2"}} {
		msg := nats.NewMsg(rpcSubject)
		msg.Data = body
		for _, value := range values {
			msg.Header.Add(rpcDeadlineHeader, value)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		response, err := nc.RequestMsgWithContext(ctx, msg)
		cancel()
		if err != nil {
			t.Fatalf("malformed deadline was not rejected: %v", err)
		}
		var decoded protocol.Response
		if err := json.Unmarshal(response.Data, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.Error == nil || decoded.Error.Code != protocol.CodeInvalidRequest {
			t.Fatalf("unexpected deadline response: %s", response.Data)
		}
		select {
		case <-store.queryStarted:
			t.Fatal("malformed deadline reached the store")
		default:
		}
	}
}

// A raw query with an already expired deadline has no client-side timer
// competing with the controller. It must return the explicit protocol code.
func TestExpiredQueryDeadlineProtocolError(t *testing.T) {
	store := &rpcContextTestStore{queryStarted: make(chan struct{}, 1)}
	cfg, _, _ := startContextTestController(t, store)
	nc, err := nats.Connect(cfg.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	req, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	msg := nats.NewMsg(rpcSubject)
	msg.Data = body
	msg.Header.Set(rpcDeadlineHeader, strconv.FormatInt(time.Now().Add(-time.Second).UnixNano(), 10))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	response, err := nc.RequestMsgWithContext(ctx, msg)
	if err != nil {
		t.Fatal(err)
	}
	var decoded protocol.Response
	if err := json.Unmarshal(response.Data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(decoded.Error, context.DeadlineExceeded) {
		t.Fatalf("unexpected expired query response: %s", response.Data)
	}
	select {
	case <-store.queryStarted:
		t.Fatal("expired deadline reached the store")
	default:
	}
}
