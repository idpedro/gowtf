package sendmail

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"time"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

const DefaultTimeout = 30 * time.Second

var (
	ErrUncertainDelivery = errors.New("sendmail: delivery uncertain: the server may have accepted the message")
	ErrNoClock           = errors.New("sendmail: Options.Now is required")
)

type Options struct {
	Addr    string
	Now     func() time.Time
	Timeout time.Duration
}

type Executor struct {
	addr    string
	now     func() time.Time
	timeout time.Duration
	dialer  net.Dialer
}

func NewExecutor(o Options) *Executor {
	if o.Now == nil {
		panic(ErrNoClock)
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	return &Executor{addr: o.Addr, now: o.Now, timeout: o.Timeout}
}

func (e *Executor) Execute(ctx context.Context, call nodes.Call) (map[string]any, error) {
	c, ok := call.Config.(Config)
	if !ok {
		return nil, nodes.Permanent(fmt.Errorf("sendmail: config is %T, want a parsed sendmail.Config", call.Config))
	}
	id := MessageID(call.IdempotencyKey)
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	if err := e.send(ctx, c, message(c, id, e.now())); err != nil {
		return nil, err
	}
	return map[string]any{"message_id": id}, nil
}

func (e *Executor) send(ctx context.Context, c Config, msg []byte) error {
	conn, err := e.dialer.DialContext(ctx, "tcp", e.addr)
	if err != nil {
		return fmt.Errorf("sendmail: connect to %s: %w", e.addr, err)
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	host, _, _ := net.SplitHostPort(e.addr)
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return beforeTheMessage(ctx, "greeting", err)
	}
	if err := client.Mail(c.From.Address); err != nil {
		return beforeTheMessage(ctx, "MAIL FROM", err)
	}
	if err := client.Rcpt(c.To.Address); err != nil {
		return beforeTheMessage(ctx, "RCPT TO", err)
	}
	w, err := client.Data()
	if err != nil {
		return beforeTheMessage(ctx, "DATA", err)
	}
	if _, err := w.Write(msg); err != nil {
		return beforeTheMessage(ctx, "write the message", err)
	}
	if err := w.Close(); err != nil {
		return afterTheMessage(ctx, err)
	}
	_ = client.Quit()
	return nil
}

func beforeTheMessage(ctx context.Context, stage string, err error) error {
	err = fmt.Errorf("sendmail: %s: %w", stage, withCause(ctx, err))
	if code := replyCode(err); code >= 500 {
		return nodes.Permanent(err)
	}
	return err
}

// afterTheMessage classifies an error that came after the final dot of DATA was sent:
// only an explicit 4xx or 5xx reply says the server did not take the message.
func afterTheMessage(ctx context.Context, err error) error {
	switch code := replyCode(err); {
	case code >= 500:
		return nodes.Permanent(fmt.Errorf("sendmail: the server refused the message: %w", err))
	case code >= 400:
		return fmt.Errorf("sendmail: the server deferred the message: %w", err)
	}
	return nodes.Permanent(fmt.Errorf("%w: %w", ErrUncertainDelivery, withCause(ctx, err)))
}

func replyCode(err error) int {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return reply.Code
	}
	return 0
}

func withCause(ctx context.Context, err error) error {
	if ctx.Err() == nil {
		return err
	}
	return fmt.Errorf("%w (%w)", ctx.Err(), err)
}
