package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/worker"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail/sendmailtest"
	"github.com/idpedro/gowtf/internal/modules/workflows"
	"github.com/idpedro/gowtf/internal/platform/mailpittest"
)

const welcomeMail = `{"from":"Loja <loja@exemplo.com>","to":"cliente@exemplo.com","subject":"Bem-vindo","text":"Obrigado pelo cadastro."}`

func mailer(addr string) *sendmail.Executor {
	return sendmail.NewExecutor(sendmail.Options{Addr: addr, Now: time.Now})
}

func setupSendMail(t *testing.T, e nodes.Executor) harness {
	t.Helper()
	r := registry(newEffect())
	r.RegisterEffect(sendmail.Spec, e)
	return setupNodes(t, r)
}

func (h harness) publishMail(t *testing.T, workspaceID, config string) (string, error) {
	t.Helper()
	v, err := h.workflows.Publish(t.Context(), workspaceID, workflows.Definition{
		Nodes: []workflows.Node{
			{ID: "signed_up", Type: "trigger", Config: json.RawMessage(`{"event":"com.acme.user.signed_up"}`)},
			{ID: "mail", Type: sendmail.Type, Config: json.RawMessage(config)},
			{ID: "done", Type: "end"},
		},
		Edges: []workflows.Edge{{From: "signed_up", To: "mail"}, {From: "mail", To: "done"}},
	})
	return v.ID, err
}

func (h harness) mustPublishMail(t *testing.T, workspaceID, config string) string {
	t.Helper()
	id, err := h.publishMail(t, workspaceID, config)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return id
}

func (h harness) mailJob(t *testing.T, runID string) jobRow {
	t.Helper()
	var j jobRow
	err := h.db.QueryRow(t.Context(), "SELECT status, attempt, last_error FROM jobs WHERE run_id = $1 AND node_id = 'mail'", runID).Scan(&j.status, &j.attempt, &j.lastError)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func messageIDOf(runID string) string {
	return sendmail.MessageID(runID+":mail", "loja@exemplo.com")
}

type diesAfterSending struct {
	send  nodes.Executor
	sent  chan error
	calls atomic.Int32
}

func newDiesAfterSending(send nodes.Executor) *diesAfterSending {
	return &diesAfterSending{send: send, sent: make(chan error, 1)}
}

func (d *diesAfterSending) Execute(ctx context.Context, call nodes.Call) (map[string]any, error) {
	out, err := d.send.Execute(ctx, call)
	if d.calls.Add(1) > 1 {
		return out, err
	}
	d.sent <- err
	<-ctx.Done()
	return nil, ctx.Err()
}

func (d *diesAfterSending) waitSent(t *testing.T) {
	t.Helper()
	select {
	case err := <-d.sent:
		if err != nil {
			t.Fatalf("the first worker did not send: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first worker did not try to send")
	}
}

func (h harness) sentAndDied(t *testing.T, dies *diesAfterSending) string {
	t.Helper()
	version := h.mustPublishMail(t, "ws-a", welcomeMail)

	h.dyingWorker(t, "first", 1)
	id := h.start(t, "ws-a", version, `{}`)
	dies.waitSent(t)
	h.expireLeases(t)
	h.worker(t, "second", time.Minute)

	r := h.finished(t, "ws-a", id)
	if step := r.State.Steps["mail"]; r.State.Status != kernel.RunFailed || step.Error == nil || step.Error.Message != worker.UncertainEffect {
		t.Fatalf("run = %+v, want failed as an uncertain effect", r.State)
	}
	return id
}

func TestASendMailStepDeliversTheMessageAndCompletesTheRun(t *testing.T) {
	m := mailpittest.New(t)
	h := setupSendMail(t, mailer(m.SMTPAddr))
	version := h.mustPublishMail(t, "ws-a", welcomeMail)
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	want := messageIDOf(id)
	if out := r.State.Steps["mail"].Output; !sameJSON(t, out, `{"message_id":"`+want+`"}`) {
		t.Errorf("mail output = %s, want the message id %s", out, want)
	}
	got := m.Arrived(t, want, 1)
	if len(got) != 1 || got[0].Subject != "Bem-vindo" || len(got[0].To) != 1 || got[0].To[0].Address != "cliente@exemplo.com" {
		t.Errorf("mailpit has %+v, want the one message to cliente@exemplo.com", got)
	}
}

func TestAWorkerThatDiesAfterSendingDoesNotSendTheMailAgain(t *testing.T) {
	m := mailpittest.New(t)
	dies := newDiesAfterSending(mailer(m.SMTPAddr))
	h := setupSendMail(t, dies)
	id := h.sentAndDied(t, dies)

	if n := dies.calls.Load(); n != 1 {
		t.Errorf("send_mail executed %d times, want only by the worker that died", n)
	}
	if got := m.Exactly(t, messageIDOf(id), 1); len(got) != 1 {
		t.Errorf("mailpit has %d messages for the run, want exactly 1", len(got))
	}
	if j := h.mailJob(t, id); j.status != "dead" || j.lastError == nil || *j.lastError != worker.UncertainEffect {
		t.Errorf("mail job = %+v, want dead with the uncertain effect, waiting for a person", j)
	}
	if n := h.count(t, "SELECT count(*) FROM step_attempts WHERE run_id = $1 AND node_id = 'mail' AND outcome = 'uncertain'", id); n != 1 {
		t.Errorf("uncertain attempts = %d, want the dead worker's", n)
	}
}

func TestARedriveSendsTheUncertainMailAgainWithTheSameMessageID(t *testing.T) {
	m := mailpittest.New(t)
	dies := newDiesAfterSending(mailer(m.SMTPAddr))
	h := setupSendMail(t, dies)
	id := h.sentAndDied(t, dies)

	if node, err := h.operator.Redrive(t.Context(), "ws-a", id); err != nil || node != "mail" {
		t.Fatalf("redrive = %q, %v; want mail", node, err)
	}
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed after the redrive", r.State)
	}
	if n := dies.calls.Load(); n != 2 {
		t.Errorf("send_mail executed %d times, want the dead worker's and the redrive's", n)
	}
	if got := m.Exactly(t, messageIDOf(id), 2); len(got) != 2 {
		t.Errorf("mailpit has %d messages for the run, want 2: the resend is the risk the operator took", len(got))
	}
}

func TestASendMailStepIsRetriedWhileTheServerDefersIt(t *testing.T) {
	s := sendmailtest.NewServer(t,
		sendmailtest.Script{Greeting: "421 too busy"},
		sendmailtest.Script{Rcpt: "451 try again later"},
		sendmailtest.Script{},
	)
	h := setupSendMail(t, mailer(s.Addr))
	version := h.mustPublishMail(t, "ws-a", welcomeMail)
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed after the retries", r.State)
	}
	if j := h.mailJob(t, id); j.status != "done" || j.attempt != 3 {
		t.Errorf("mail job = %+v, want done on attempt 3", j)
	}
	if n := len(s.Delivered()); n != 1 {
		t.Errorf("delivered = %d, want 1", n)
	}
}

func TestASendMailStepGivesUpAfterTheAttemptsWhenTheServerIsDown(t *testing.T) {
	s := sendmailtest.NewServer(t, sendmailtest.Script{Greeting: sendmailtest.Drop})
	h := setupSendMail(t, mailer(s.Addr))
	version := h.mustPublishMail(t, "ws-a", welcomeMail)
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	attempts := h.engine.workerOpts.Retry.MaxAttempts
	if want := fmt.Sprintf(`node "mail" failed: gave up after %d attempts: `, attempts); r.State.Status != kernel.RunFailed || !strings.HasPrefix(r.State.Failure, want) {
		t.Errorf("run = %+v, want failed after the attempts", r.State)
	}
	if j := h.mailJob(t, id); j.status != "dead" || j.attempt != attempts {
		t.Errorf("mail job = %+v, want dead on attempt %d", j, attempts)
	}
	if n := len(s.Sessions()); n != attempts {
		t.Errorf("connections = %d, want one per attempt (%d)", n, attempts)
	}
}

func TestARefusedMailFailsTheRunWithoutARetry(t *testing.T) {
	s := sendmailtest.NewServer(t, sendmailtest.Script{Rcpt: "550 5.1.1 no such user"})
	h := setupSendMail(t, mailer(s.Addr))
	version := h.mustPublishMail(t, "ws-a", welcomeMail)
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, "550") {
		t.Errorf("run = %+v, want failed with the refusal", r.State)
	}
	if j := h.mailJob(t, id); j.status != "done" || j.attempt != 1 {
		t.Errorf("mail job = %+v, want done on its only attempt", j)
	}
	if n := len(s.Sessions()); n != 1 {
		t.Errorf("connections = %d, want 1", n)
	}
}

func TestAMailTheServerMayHaveTakenIsNotSentAgainUntilARedrive(t *testing.T) {
	s := sendmailtest.NewServer(t, sendmailtest.Script{End: sendmailtest.Drop}, sendmailtest.Script{})
	h := setupSendMail(t, mailer(s.Addr))
	version := h.mustPublishMail(t, "ws-a", welcomeMail)
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	if want := `node "mail" failed: ` + worker.UncertainEffect; r.State.Status != kernel.RunFailed || r.State.Failure != want {
		t.Errorf("run = %+v, want failed with %q", r.State, want)
	}
	if j := h.mailJob(t, id); j.status != "dead" || j.attempt != 1 || j.lastError == nil || *j.lastError != worker.UncertainEffect {
		t.Errorf("mail job = %+v, want dead on its only attempt with the uncertain effect", j)
	}
	if n := len(s.Delivered()); n != 1 {
		t.Errorf("the server received the message %d times, want once", n)
	}
	if n := h.count(t, "SELECT count(*) FROM step_attempts WHERE run_id = $1 AND node_id = 'mail' AND outcome = 'uncertain'", id); n != 1 {
		t.Errorf("uncertain attempts = %d, want 1", n)
	}

	if node, err := h.operator.Redrive(t.Context(), "ws-a", id); err != nil || node != "mail" {
		t.Fatalf("redrive = %q, %v; want mail", node, err)
	}
	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed after the redrive", r.State)
	}
	got := s.Delivered()
	if len(got) != 2 {
		t.Fatalf("the server received the message %d times, want twice: the resend is the risk the operator took", len(got))
	}
	for _, sess := range got {
		msg, err := mail.ReadMessage(strings.NewReader(sess.Message))
		if want := "<" + messageIDOf(id) + ">"; err != nil || msg.Header.Get("Message-Id") != want {
			t.Errorf("delivered Message-ID = %v, %v; want %s on both", msg, err, want)
		}
	}
}

func TestPublishingRejectsAnInvalidSendMailConfigPointingAtTheField(t *testing.T) {
	h := setupSendMail(t, mailer("127.0.0.1:1"))
	tests := []struct {
		name, config, field string
	}{
		{"malformed recipient", `{"from":"loja@exemplo.com","to":"cliente.exemplo.com","subject":"Oi"}`, "to"},
		{"malformed sender", `{"from":"loja","to":"cliente@exemplo.com","subject":"Oi"}`, "from"},
		{"missing subject", `{"from":"loja@exemplo.com","to":"cliente@exemplo.com","text":"Oi"}`, "subject"},
		{"header injected in the subject", `{"from":"loja@exemplo.com","to":"cliente@exemplo.com","subject":"Oi\r\nBcc: todos@exemplo.com"}`, "subject"},
		{"subject too long", `{"from":"loja@exemplo.com","to":"cliente@exemplo.com","subject":"` + strings.Repeat("ã", sendmail.MaxSubjectRunes+1) + `"}`, "subject"},
		{"text too long", `{"from":"loja@exemplo.com","to":"cliente@exemplo.com","subject":"Oi","text":"` + strings.Repeat("a", sendmail.MaxTextBytes+1) + `"}`, "text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := h.publishMail(t, "ws-a", tt.config)

			var compileErr *workflows.CompileError
			if !errors.As(err, &compileErr) || len(compileErr.Problems) != 1 {
				t.Fatalf("err = %v, want a CompileError with one problem", err)
			}
			if p := compileErr.Problems[0]; p.Node != "mail" || !strings.Contains(p.Message, "sendmail: "+tt.field+":") {
				t.Errorf("problem = %+v, want it on node mail pointing at %s", p, tt.field)
			}
		})
	}
}
