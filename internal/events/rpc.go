package events

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	goevents "github.com/jmeiracorbal/go-events"
	goeventsnats "github.com/jmeiracorbal/go-events/adapters/nats"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

const (
	rpcSubject        = "mnemo.controller.rpc"
	rpcCancelSubject  = "mnemo.controller.rpc.cancel"
	rpcDeadlineHeader = "Mnemo-Deadline-Unix-Nano"
	rpcCancelIDHeader = "Mnemo-Cancel-ID"
)

func rpcConnectTimeout(ctx context.Context) (time.Duration, error) {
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
	if ctx == nil {
		ctx = context.Background()
	}
	if err := request.Validate(); err != nil { return err }
	spec, _ := request.Operation.Spec()
	if spec.Kind == protocol.KindEvent {
		return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "event.publish must use the durable event API"}
	}
	connectTimeout, err := rpcConnectTimeout(ctx)
	if err != nil {
		return fmt.Errorf("request Mnemo controller: %w", err)
	}
	nc, err := nats.Connect(cfg.URL(), nats.Timeout(connectTimeout))
	if err != nil { return fmt.Errorf("connect Mnemo controller: %w", err) }
	defer nc.Close()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("request Mnemo controller: %w", err)
	}
	body, err := json.Marshal(request)
	if err != nil { return fmt.Errorf("encode Mnemo request: %w", err) }
	if spec.Kind == protocol.KindCommand {
		return callDurableCommand(ctx, cfg, nc, request, output)
	}
	msg := &nats.Msg{Subject: rpcSubject, Data: body}
	var cancelID string
	if deadline, ok := ctx.Deadline(); ok {
		if msg.Header == nil {
			msg.Header = nats.Header{}
		}
		msg.Header.Set(rpcDeadlineHeader, strconv.FormatInt(deadline.UnixNano(), 10))
	}
	if ctx.Done() != nil {
		cancelID = uuid.NewString()
		if msg.Header == nil {
			msg.Header = nats.Header{}
		}
		msg.Header.Set(rpcCancelIDHeader, cancelID)
	}
	message, err := nc.RequestMsgWithContext(ctx, msg)
	if err != nil {
		if cancelID != "" && ctx.Err() != nil {
			_ = nc.Publish(rpcCancelSubject, []byte(cancelID))
			_ = nc.FlushTimeout(100 * time.Millisecond)
		}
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
	if err != nil { return err }
	inbox := nats.NewInbox()
	subscription, err := nc.SubscribeSync(inbox)
	if err != nil { return fmt.Errorf("subscribe command reply: %w", err) }
	defer func() { _ = subscription.Unsubscribe() }()
	command.Reply = inbox
	encoded, err := json.Marshal(command)
	if err != nil { return fmt.Errorf("encode durable command: %w", err) }
	adapter, err := goeventsnats.New(ctx, goeventsnats.Config{
		URL: cfg.URL(), Stream: commandStreamName,
	}, nats.Timeout(connectTimeout))
	if err != nil { return fmt.Errorf("open durable command transport: %w", err) }
	defer func() { _ = adapter.Close() }()
	if err := adapter.Publish(ctx, goevents.Event{
		ID: command.ID, Topic: commandSubject, Data: encoded,
	}); err != nil {
		return fmt.Errorf("publish durable command: %w", err)
	}
	message, err := subscription.NextMsgWithContext(ctx)
	if err != nil { return fmt.Errorf("await durable command: %w", err) }
	if err := json.Unmarshal(message.Data, output); err != nil {
		return fmt.Errorf("decode durable command response: %w", err)
	}
	return nil
}
