package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	goevents "github.com/jmeiracorbal/go-events"
	goeventsnats "github.com/jmeiracorbal/go-events/adapters/nats"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

const (
	rpcSubject        = "mnemo.controller.rpc"
	rpcDeadlineHeader = "Mnemo-Deadline-Unix-Nano"
)

func rpcConnectTimeout(ctx context.Context) (time.Duration, error) {
	if ctx == nil {
		return 0, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	timeout := 2 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, context.DeadlineExceeded
		}
		if remaining < timeout {
			timeout = remaining
		}
	}
	return timeout, nil
}

// Call executes a versioned Mnemo request against the sole controller.
// Mutations use JetStream; queries use NATS request/reply. There is no
// controller action-string protocol and no compatibility path.
func Call(ctx context.Context, cfg Config, request protocol.Request, output *protocol.Response) error {
	if err := request.Validate(); err != nil {
		return err
	}
	spec, _ := request.Operation.Spec()
	if spec.Kind == protocol.KindEvent {
		return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "event.publish must use the durable event API"}
	}
	connectTimeout, err := rpcConnectTimeout(ctx)
	if err != nil {
		return fmt.Errorf("request Mnemo controller: %w", err)
	}
	nc, err := nats.Connect(cfg.URL(), nats.Timeout(connectTimeout))
	if err != nil {
		return fmt.Errorf("connect Mnemo controller: %w", err)
	}
	defer nc.Close()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("request Mnemo controller: %w", err)
	}
	if spec.Kind == protocol.KindCommand {
		return callDurableCommand(ctx, cfg, nc, request, output)
	}
	body, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode Mnemo request: %w", err)
	}
	msg := &nats.Msg{Subject: rpcSubject, Data: body}
	if deadline, ok := ctx.Deadline(); ok {
		if time.Until(deadline) <= 0 {
			return fmt.Errorf("request Mnemo controller: %w", context.DeadlineExceeded)
		}
		msg.Header = nats.Header{}
		msg.Header.Set(rpcDeadlineHeader, strconv.FormatInt(deadline.UnixNano(), 10))
	}
	message, err := nc.RequestMsgWithContext(ctx, msg)
	if err != nil {
		return fmt.Errorf("request Mnemo controller: %w", err)
	}
	if err := json.Unmarshal(message.Data, output); err != nil {
		return fmt.Errorf("decode Mnemo response: %w", err)
	}
	return nil
}

func callDurableCommand(ctx context.Context, cfg Config, nc *nats.Conn, request protocol.Request, output *protocol.Response) error {
	connectTimeout, err := rpcConnectTimeout(ctx)
	if err != nil {
		return fmt.Errorf("publish durable command: %w", err)
	}
	command, err := NewCommand(request)
	if err != nil {
		return err
	}
	inbox := nats.NewInbox()
	subscription, err := nc.SubscribeSync(inbox)
	if err != nil {
		return fmt.Errorf("subscribe command reply: %w", err)
	}
	defer func() { _ = subscription.Unsubscribe() }()
	// The durable publisher uses another connection. SUB is buffered on
	// this connection, so a publish acknowledgment alone cannot establish
	// that the broker has installed the reply subscription. Confirm it
	// before admitting any mutation, within the existing connection budget.
	readyCtx, cancelReady := context.WithTimeout(ctx, connectTimeout)
	err = nc.FlushWithContext(readyCtx)
	cancelReady()
	if err != nil {
		return fmt.Errorf("confirm durable command reply subscription: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	command.Reply = inbox
	encoded, err := json.Marshal(command)
	if err != nil {
		return fmt.Errorf("encode durable command: %w", err)
	}
	adapter, err := goeventsnats.New(ctx, goeventsnats.Config{
		URL: cfg.URL(), Stream: commandStreamName,
	}, nats.Timeout(connectTimeout))
	if err != nil {
		return fmt.Errorf("open durable command transport: %w", err)
	}
	defer func() { _ = adapter.Close() }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := adapter.Publish(ctx, goevents.Event{
		ID: command.ID, Topic: commandSubject, Data: encoded,
	}); err != nil {
		return fmt.Errorf("publish durable command: %w", err)
	}
	message, err := subscription.NextMsgWithContext(ctx)
	if err != nil {
		return fmt.Errorf("await durable command: %w", err)
	}
	if err := json.Unmarshal(message.Data, output); err != nil {
		return fmt.Errorf("decode durable command response: %w", err)
	}
	return nil
}
