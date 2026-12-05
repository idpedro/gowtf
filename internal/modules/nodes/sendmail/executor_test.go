package sendmail_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail/sendmailtest"
	"github.com/idpedro/gowtf/internal/platform/mailpittest"
)

var sentAt = time.Date(2026, 12, 5, 10, 30, 0, 0, time.FixedZone("BRT", -3*60*60))

func clock() time.Time { return sentAt }

func executor(addr string) *sendmail.Executor {
	return sendmail.NewExecutor(sendmail.Options{Addr: addr, Now: clock})
}

func config(t *testing.T, raw string) sendmail.Config {
	t.Helper()
	c, err := sendmail.Parse(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	return c
}

const welcome = `{"from":"Loja <loja@exemplo.com>","to":"cliente@exemplo.com","subject":"Bem-vindo","text":"Oi"}`

func call(c sendmail.Config, key string) nodes.Call {
	return nodes.Call{Config: c, IdempotencyKey: key, Attempt: 1}
}

func isPermanent(err error) bool {
	var perm *nodes.PermanentError
	return errors.As(err, &perm)
}

func isUncertain(err error) bool {
	var uncertain *nodes.UncertainError
	return errors.As(err, &uncertain)
}

func messageID(key string) string {
	return sendmail.MessageID(key, "loja@exemplo.com")
}

// within fails the test if Execute does not return in time, instead of letting it hang the suite.
func within(t *testing.T, e *sendmail.Executor, ctx context.Context, c nodes.Call) (map[string]any, error) {
	t.Helper()
	type result struct {
		out map[string]any
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := e.Execute(ctx, c)
		done <- result{out, err}
	}()
	watchdog, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case r := <-done:
		return r.out, r.err
	case <-watchdog.Done():
		t.Fatal("Execute did not return")
		return nil, nil
	}
}

func received(t *testing.T, s sendmailtest.Session) *mail.Message {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(s.Message))
	if err != nil {
		t.Fatalf("read the message: %v\n%s", err, s.Message)
	}
	return msg
}

func TestASentMessageCarriesItsHeadersAndBody(t *testing.T) {
	s := sendmailtest.NewServer(t)
	c := config(t, `{"from":"Loja <loja@exemplo.com>","to":"Cliente <cliente@exemplo.com>","subject":"Olá, seu pedido 42 saiu","text":"Linha 1\n.escondida\n.\nfim"}`)

	out, err := executor(s.Addr).Execute(t.Context(), call(c, "run-1:mail"))

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	id := messageID("run-1:mail")
	if out["message_id"] != id {
		t.Errorf("output = %v, want message_id %q", out, id)
	}
	got := s.Delivered()
	if len(got) != 1 {
		t.Fatalf("delivered = %+v, want 1 message", got)
	}
	if !strings.Contains(got[0].From, "<loja@exemplo.com>") || !strings.Contains(got[0].To, "<cliente@exemplo.com>") {
		t.Errorf("envelope = MAIL %q, RCPT %q; want the bare addresses", got[0].From, got[0].To)
	}
	msg := received(t, got[0])
	raw := msg.Header.Get("Subject")
	subject, err := new(mime.WordDecoder).DecodeHeader(raw)
	if !strings.HasPrefix(raw, "=?utf-8?q?") || err != nil || subject != "Olá, seu pedido 42 saiu" {
		t.Errorf("Subject = %q, decoded %q, %v; want it Q-encoded and decoded back", raw, subject, err)
	}
	for name, want := range map[string]string{
		"From":                      `"Loja" <loja@exemplo.com>`,
		"To":                        `"Cliente" <cliente@exemplo.com>`,
		"Message-Id":                "<" + id + ">",
		"Mime-Version":              "1.0",
		"Content-Type":              "text/plain; charset=utf-8",
		"Content-Transfer-Encoding": "quoted-printable",
	} {
		if got := msg.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if date, err := msg.Header.Date(); err != nil || !date.Equal(sentAt) {
		t.Errorf("Date = %v, %v; want %v", date, err, sentAt)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil || string(body) != "Linha 1\n.escondida\n.\nfim\n" {
		t.Errorf("body = %q, %v; want the text with its leading dots", body, err)
	}
}

func TestAnASCIISubjectIsNotEncoded(t *testing.T) {
	s := sendmailtest.NewServer(t)

	if _, err := executor(s.Addr).Execute(t.Context(), call(config(t, welcome), "run-1:mail")); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := received(t, s.Delivered()[0]).Header.Get("Subject"); got != "Bem-vindo" {
		t.Errorf("Subject = %q, want it as written", got)
	}
}

func TestEveryAttemptSendsTheSameMessageID(t *testing.T) {
	s := sendmailtest.NewServer(t)
	e := executor(s.Addr)
	c := config(t, welcome)

	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := e.Execute(t.Context(), nodes.Call{Config: c, IdempotencyKey: "run-1:mail", Attempt: attempt}); err != nil {
			t.Fatalf("attempt %d: %v", attempt, err)
		}
	}
	if _, err := e.Execute(t.Context(), call(c, "run-2:mail")); err != nil {
		t.Fatalf("another run: %v", err)
	}

	got := s.Delivered()
	ids := []string{received(t, got[0]).Header.Get("Message-Id"), received(t, got[1]).Header.Get("Message-Id"), received(t, got[2]).Header.Get("Message-Id")}
	if ids[0] != "<"+messageID("run-1:mail")+">" || ids[1] != ids[0] {
		t.Errorf("Message-IDs of two attempts = %q, %q; want the same one, from the idempotency key", ids[0], ids[1])
	}
	if ids[2] == ids[0] {
		t.Errorf("another run sent %q too, want its own Message-ID", ids[2])
	}
}

func TestTheMessageIDIsAValidAddressSpec(t *testing.T) {
	id := messageID("0193a3c4-7f6e-7c1a-9b2e-123456789abc:notify manager")
	if _, err := mail.ParseAddress("<" + id + ">"); err != nil {
		t.Errorf("MessageID = %q, not a valid id-left@id-right: %v", id, err)
	}
}

func TestTheMessageIDTakesTheDomainOfTheSender(t *testing.T) {
	tests := []struct{ from, domain string }{
		{"loja@exemplo.com", "exemplo.com"},
		{"avisos@mail.loja.com.br", "mail.loja.com.br"},
		{`"a@b"@exemplo.com`, "exemplo.com"},
	}
	for _, tt := range tests {
		id := sendmail.MessageID("run-1:mail", tt.from)
		left, right, _ := strings.Cut(id, "@")
		if right != tt.domain || left != strings.TrimSuffix(messageID("run-1:mail"), "@exemplo.com") {
			t.Errorf("MessageID(run-1:mail, %q) = %q, want the key's hash at %s", tt.from, id, tt.domain)
		}
	}
}

func TestARefusalIsPermanent(t *testing.T) {
	tests := []struct {
		name   string
		script sendmailtest.Script
	}{
		{"greeting", sendmailtest.Script{Greeting: "554 no service"}},
		{"sender", sendmailtest.Script{Mail: "550 sender rejected"}},
		{"recipient that does not exist", sendmailtest.Script{Rcpt: "550 5.1.1 no such user"}},
		{"data", sendmailtest.Script{Data: "554 transaction failed"}},
		{"message", sendmailtest.Script{End: "552 message too large"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sendmailtest.NewServer(t, tt.script)

			_, err := within(t, executor(s.Addr), t.Context(), call(config(t, welcome), "run-1:mail"))

			if !isPermanent(err) || errors.Is(err, sendmail.ErrUncertainDelivery) {
				t.Errorf("err = %v, want a permanent refusal", err)
			}
		})
	}
}

func TestATemporaryFailureBeforeTheServerHasTheMessageIsTransient(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()

	tests := []struct {
		name   string
		script sendmailtest.Script
		addr   string
	}{
		{name: "connection refused", addr: closed},
		{name: "greeting deferred", script: sendmailtest.Script{Greeting: "421 too busy"}},
		{name: "sender deferred", script: sendmailtest.Script{Mail: "451 try later"}},
		{name: "recipient deferred", script: sendmailtest.Script{Rcpt: "450 mailbox busy"}},
		{name: "data deferred", script: sendmailtest.Script{Data: "451 local error"}},
		{name: "message deferred", script: sendmailtest.Script{End: "452 insufficient storage"}},
		{name: "connection dropped at the greeting", script: sendmailtest.Script{Greeting: sendmailtest.Drop}},
		{name: "connection dropped before the message", script: sendmailtest.Script{Rcpt: sendmailtest.Drop}},
		{name: "connection dropped before the data", script: sendmailtest.Script{Data: sendmailtest.Drop}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := tt.addr
			if addr == "" {
				addr = sendmailtest.NewServer(t, tt.script).Addr
			}

			_, err := within(t, executor(addr), t.Context(), call(config(t, welcome), "run-1:mail"))

			if err == nil || isPermanent(err) {
				t.Errorf("err = %v, want a transient error", err)
			}
		})
	}
}

func TestAnErrorAfterTheServerMayHaveTheMessageIsAnUncertainDelivery(t *testing.T) {
	tests := []struct {
		name   string
		script sendmailtest.Script
	}{
		{"connection dropped after the final dot", sendmailtest.Script{End: sendmailtest.Drop}},
		{"no reply to the final dot", sendmailtest.Script{End: sendmailtest.Silent}},
		{"a reply that is not a verdict", sendmailtest.Script{End: "354 still listening"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sendmailtest.NewServer(t, tt.script)
			e := sendmail.NewExecutor(sendmail.Options{Addr: s.Addr, Now: clock, Timeout: 200 * time.Millisecond})

			_, err := within(t, e, t.Context(), call(config(t, welcome), "run-1:mail"))

			if !isUncertain(err) || isPermanent(err) || !errors.Is(err, sendmail.ErrUncertainDelivery) {
				t.Errorf("err = %v, want an uncertain delivery, neither permanent nor transient", err)
			}
			if n := len(s.Delivered()); n != 1 {
				t.Errorf("the server received %d messages, want 1", n)
			}
		})
	}
}

func TestASilentServerDoesNotHoldTheWorker(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		ctx     func(t *testing.T) context.Context
	}{
		{name: "the node's timeout", timeout: 100 * time.Millisecond, ctx: func(t *testing.T) context.Context { return t.Context() }},
		{name: "the context's deadline", ctx: func(t *testing.T) context.Context {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			t.Cleanup(cancel)
			return ctx
		}},
		{name: "the context cancelled", ctx: func(t *testing.T) context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			wait, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
			t.Cleanup(stop)
			context.AfterFunc(wait, cancel)
			return ctx
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sendmailtest.NewServer(t, sendmailtest.Script{Greeting: sendmailtest.Silent})
			e := sendmail.NewExecutor(sendmail.Options{Addr: s.Addr, Now: clock, Timeout: tt.timeout})

			_, err := within(t, e, tt.ctx(t), call(config(t, welcome), "run-1:mail"))

			if err == nil || isPermanent(err) {
				t.Errorf("err = %v, want a transient error: nothing was sent", err)
			}
		})
	}
}

func TestAReplyQueuedBeforeTheEndOfTheMessageMakesTheDeliveryUncertain(t *testing.T) {
	s := sendmailtest.NewServer(t, sendmailtest.Script{Data: "354 go ahead\r\n451 stale"}, sendmailtest.Script{})

	_, err := within(t, executor(s.Addr), t.Context(), call(config(t, welcome), "run-1:mail"))

	if !isUncertain(err) || isPermanent(err) || !errors.Is(err, sendmail.ErrUncertainDelivery) {
		t.Errorf("err = %v, want an uncertain delivery: the 451 cannot be told apart from a reply to the final dot", err)
	}
	if n := len(s.Sessions()); n != 1 {
		t.Errorf("connections = %d, want 1", n)
	}
}

func TestAFailedQuitAfterTheServerTookTheMessageIsASuccess(t *testing.T) {
	tests := []struct {
		name string
		quit sendmailtest.Reply
	}{
		{"connection dropped", sendmailtest.Drop},
		{"no reply", sendmailtest.Silent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sendmailtest.NewServer(t, sendmailtest.Script{Quit: tt.quit})
			e := sendmail.NewExecutor(sendmail.Options{Addr: s.Addr, Now: clock, Timeout: 30 * time.Second})

			out, err := within(t, e, t.Context(), call(config(t, welcome), "run-1:mail"))

			if err != nil || out["message_id"] != messageID("run-1:mail") {
				t.Errorf("Execute = %v, %v; want the message id", out, err)
			}
		})
	}
}

func TestTheClientIntroducesItselfWithTheConfiguredHostname(t *testing.T) {
	tests := []struct{ hostname, want string }{
		{"worker-7.exemplo.com", "worker-7.exemplo.com"},
		{"", "localhost"},
	}
	for _, tt := range tests {
		s := sendmailtest.NewServer(t)
		e := sendmail.NewExecutor(sendmail.Options{Addr: s.Addr, Hostname: tt.hostname, Now: clock})

		if _, err := within(t, e, t.Context(), call(config(t, welcome), "run-1:mail")); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if got := s.Sessions()[0].Hello; got != tt.want {
			t.Errorf("hostname %q: EHLO %q, want %q", tt.hostname, got, tt.want)
		}
	}
}

func TestNoHeaderLineOfTheLongestMessageIsTooLong(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n-len("@exemplo.com")) + "@exemplo.com" }
	tests := []struct {
		name              string
		from, to, subject string
		limit             int
	}{
		{
			name:    "names and subject folded",
			from:    "Loja de Calçados Confortáveis e Duráveis da Família Gonçalves <loja@exemplo.com>",
			to:      "Cliente Muito Querido da Silva Pereira Gonçalves Albuquerque <cliente@exemplo.com>",
			subject: strings.Repeat("ação ", sendmail.MaxSubjectRunes/5),
			limit:   78,
		},
		{
			name:    "every field at its limit",
			from:    long(sendmail.MaxAddressBytes),
			to:      long(sendmail.MaxAddressBytes),
			subject: strings.Repeat("😀", sendmail.MaxSubjectRunes),
			limit:   998,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sendmailtest.NewServer(t)
			subject := tt.subject
			raw, err := json.Marshal(map[string]string{"from": tt.from, "to": tt.to, "subject": subject, "text": "Oi"})
			if err != nil {
				t.Fatal(err)
			}
			c := config(t, string(raw))

			if _, err := within(t, executor(s.Addr), t.Context(), call(c, "run-1:mail")); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			msg := s.Delivered()[0].Message
			head, _, _ := strings.Cut(msg, "\n\n")
			for line := range strings.SplitSeq(head, "\n") {
				if len(line) > tt.limit {
					t.Errorf("header line of %d bytes, want at most %d: %q", len(line), tt.limit, line)
				}
			}
			got, err := new(mime.WordDecoder).DecodeHeader(received(t, s.Delivered()[0]).Header.Get("Subject"))
			if err != nil || got != subject {
				t.Errorf("Subject decoded = %q, %v; want %q", got, err, subject)
			}
		})
	}
}

func TestExecuteRejectsAnUnparsedConfig(t *testing.T) {
	_, err := executor("127.0.0.1:1").Execute(t.Context(), nodes.Call{Config: map[string]any{"to": "c@exemplo.com"}, IdempotencyKey: "run-1:mail", Attempt: 1})
	if !isPermanent(err) {
		t.Errorf("err = %v, want a permanent error", err)
	}
}

func TestNewExecutorRequiresAClock(t *testing.T) {
	defer func() {
		err, _ := recover().(error)
		if !errors.Is(err, sendmail.ErrNoClock) {
			t.Errorf("recovered %v, want ErrNoClock", err)
		}
	}()
	sendmail.NewExecutor(sendmail.Options{Addr: "127.0.0.1:1"})
}

func TestTheMessageArrivesInMailpitWithItsHeaders(t *testing.T) {
	m := mailpittest.New(t)
	key := rand.Text() + ":mail"
	c := config(t, `{"from":"Loja <loja@exemplo.com>","to":"cliente@exemplo.com","subject":"Olá, pedido 42","text":"Obrigado"}`)

	out, err := within(t, sendmail.NewExecutor(sendmail.Options{Addr: m.SMTPAddr, Now: clock}), t.Context(), call(c, key))

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	got := m.Arrived(t, messageID(key), 1)
	if len(got) != 1 || out["message_id"] != got[0].MessageID {
		t.Fatalf("mailpit has %+v, want one message with the id %v", got, out["message_id"])
	}
	if got[0].Subject != "Olá, pedido 42" || got[0].From.Address != "loja@exemplo.com" || len(got[0].To) != 1 || got[0].To[0].Address != "cliente@exemplo.com" {
		t.Errorf("message = %+v, want the subject, sender and recipient of the config", got[0])
	}
}

func TestALongNonASCIISubjectArrivesInMailpitIntact(t *testing.T) {
	m := mailpittest.New(t)
	key := rand.Text() + ":mail"
	subject := strings.Repeat("Confirmação ", sendmail.MaxSubjectRunes/12) + "ok"
	raw, err := json.Marshal(map[string]string{"from": "Loja <loja@exemplo.com>", "to": "cliente@exemplo.com", "subject": subject})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := within(t, sendmail.NewExecutor(sendmail.Options{Addr: m.SMTPAddr, Now: clock}), t.Context(), call(config(t, string(raw)), key)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	got := m.Arrived(t, messageID(key), 1)
	if len(got) != 1 || got[0].Subject != subject {
		t.Errorf("mailpit has %+v, want one message with the subject %q", got, subject)
	}
}
