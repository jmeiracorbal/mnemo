package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	goevents "github.com/jmeiracorbal/go-events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

// Simulate a connection whose outbound inbox subscription is still buffered.
// The separate JetStream publisher is unaffected. No command may be admitted
// while broker confirmation of the reply subscription is unavailable.
type delayedInboxDialer struct {
	seen chan struct{}
}

func (d delayedInboxDialer) Dial(network, address string) (net.Conn, error) {
	c, err := net.DialTimeout(network, address, time.Second)
	if err != nil {
		return nil, err
	}
	return &delayedInboxConn{Conn: c, seen: d.seen}, nil
}

type delayedInboxConn struct {
	net.Conn
	mu      sync.Mutex
	delayed bool
	seen    chan struct{}
}

func (c *delayedInboxConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.delayed && bytes.Contains(p, []byte("SUB _INBOX.")) {
		c.delayed = true
		close(c.seen)
	}
	if c.delayed {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

func TestDurableCommandDoesNotPublishBeforeReplySubscriptionConfirmation(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, &transportTestStore{applied: make(chan protocol.Event, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()

	for _, tc := range []struct {
		name   string
		cancel bool
		want   error
	}{
		{name: "deadline", want: context.DeadlineExceeded},
		{name: "canceled", cancel: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := controller.js.StreamInfo(commandStreamName)
			if err != nil {
				t.Fatal(err)
			}
			seen := make(chan struct{})
			nc, err := nats.Connect(cfg.URL(), nats.NoReconnect(), nats.SetCustomDialer(delayedInboxDialer{seen: seen}))
			if err != nil {
				t.Fatal(err)
			}
			defer nc.Close()
			request, err := protocol.NewRequest(protocol.OperationSessionClose, "unconfirmed-inbox-"+tc.name, protocol.SessionCloseInput{InstanceID: "session"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if tc.cancel {
				cancelDone := make(chan struct{})
				defer func() { <-cancelDone }()
				go func() {
					defer close(cancelDone)
					select {
					case <-seen:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			var response protocol.Response
			err = callDurableCommand(ctx, cfg, nc, request, &response)
			select {
			case <-seen:
			default:
				t.Fatal("test did not delay the reply subscription")
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("unconfirmed subscription returned %v, want %v", err, tc.want)
			}
			after, err := controller.js.StreamInfo(commandStreamName)
			if err != nil {
				t.Fatal(err)
			}
			if after.State.LastSeq != before.State.LastSeq || after.State.Msgs != before.State.Msgs {
				t.Fatalf("mutation published without a confirmed reply subscription: before=%+v after=%+v", before.State, after.State)
			}
		})
	}
}

type concurrentCommandStore struct {
	transportTestStore
	mu              sync.Mutex
	appliedRequests map[string]int
}

func (s *concurrentCommandStore) ApplyCommand(_ context.Context, _ protocol.DeliveryIdentity, raw json.RawMessage) (json.RawMessage, error) {
	var request protocol.Request
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.appliedRequests[request.RequestID]++
	s.mu.Unlock()
	return json.Marshal(protocol.Response{Version: protocol.Version, RequestID: request.RequestID, Payload: json.RawMessage(`{}`)})
}

func TestConcurrentDurableCommandsReceiveTheirOwnReplies(t *testing.T) {
	store := &concurrentCommandStore{
		transportTestStore: transportTestStore{applied: make(chan protocol.Event, 1)},
		appliedRequests:    make(map[string]int),
	}
	cfg, _, _ := startContextTestController(t, store)
	const count = 32
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan error, count)
	for i := 0; i < count; i++ {
		go func(i int) {
			<-start
			id := fmt.Sprintf("concurrent-reply-%d", i)
			request, err := protocol.NewRequest(protocol.OperationSessionClose, id, protocol.SessionCloseInput{InstanceID: id})
			if err != nil {
				results <- err
				return
			}
			var response protocol.Response
			if err := Call(ctx, cfg, request, &response); err != nil {
				results <- err
				return
			}
			if response.Error != nil || response.Version != protocol.Version || response.RequestID != id {
				results <- fmt.Errorf("response mismatch for %s: %+v", id, response)
				return
			}
			results <- nil
		}(i)
	}
	close(start)
	for i := 0; i < count; i++ {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if got := len(store.appliedRequests); got != count {
		t.Fatalf("distinct commands applied %d, want %d", got, count)
	}
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("concurrent-reply-%d", i)
		if got := store.appliedRequests[id]; got != 1 {
			t.Errorf("command %s applied %d times, want 1", id, got)
		}
	}
}

func TestControllerReplyPublicationIsConfirmed(t *testing.T) {
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, &transportTestStore{applied: make(chan protocol.Event, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	nc, err := nats.Connect(cfg.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	inbox := nats.NewInbox()
	sub, err := nc.SubscribeSync(inbox)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	if err := nc.FlushWithContext(ctx); err != nil {
		t.Fatal(err)
	}
	want := []byte("verified reply")
	if err := controller.sendReply(ctx, inbox, want); err != nil {
		t.Fatal(err)
	}
	message, err := sub.NextMsgWithContext(ctx)
	if err != nil || !bytes.Equal(message.Data, want) {
		t.Fatalf("reply not received: %v", err)
	}
	controller.nc.Close()
	if err := controller.sendReply(ctx, inbox, want); err == nil {
		t.Fatal("closed reply transport reported success")
	}
}

func TestCommittedCommandDoesNotRedeliverOnReplyFailure(t *testing.T) {
	store := &concurrentCommandStore{
		transportTestStore: transportTestStore{applied: make(chan protocol.Event, 1)},
		appliedRequests: make(map[string]int),
	}
	cfg := Config{Port: transportTestFreePort(t), DataDir: filepath.Join(t.TempDir(), "events")}
	controller, err := NewController(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := protocol.NewRequest(protocol.OperationSessionClose, "reply-unavailable", protocol.SessionCloseInput{InstanceID: "session"})
	if err != nil {
		t.Fatal(err)
	}
	command, err := NewCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	command.Reply = nats.NewInbox()
	encoded, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	controller.nc.Close()
	if err := controller.handleCommand(ctx, goevents.Event{ID: command.ID, Topic: commandSubject, Data: encoded}); err != nil {
		t.Fatalf("committed command requested redelivery because reply failed: %v", err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.appliedRequests[request.RequestID] != 1 {
		t.Fatal("command not applied exactly once")
	}
}
