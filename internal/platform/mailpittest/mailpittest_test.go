package mailpittest

import (
	"fmt"
	"net/smtp"
	"testing"
	"time"
)

type verdict struct {
	testing.TB
	skipped, failed bool
}

func (v *verdict) Helper()      {}
func (v *verdict) Skip(...any)  { v.skipped = true }
func (v *verdict) Fatal(...any) { v.failed = true }

func env(vars map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
}

func TestNewSkipsOutsideCIAndFailsInCIWithoutMailpit(t *testing.T) {
	configured := map[string]string{"MAILPIT_URL": "http://127.0.0.1:8025", "NODES_SMTP_ADDR": "127.0.0.1:1025"}
	tests := []struct {
		name            string
		vars            map[string]string
		skipped, failed bool
	}{
		{name: "configured", vars: configured},
		{name: "configured in CI", vars: map[string]string{"MAILPIT_URL": configured["MAILPIT_URL"], "NODES_SMTP_ADDR": configured["NODES_SMTP_ADDR"], "CI": "true"}},
		{name: "missing locally", vars: map[string]string{}, skipped: true},
		{name: "half missing locally", vars: map[string]string{"MAILPIT_URL": configured["MAILPIT_URL"]}, skipped: true},
		{name: "missing in CI", vars: map[string]string{"CI": "true"}, failed: true},
		{name: "half missing in CI", vars: map[string]string{"NODES_SMTP_ADDR": configured["NODES_SMTP_ADDR"], "CI": "true"}, failed: true},
		{name: "missing with CI set but empty", vars: map[string]string{"CI": ""}, failed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &verdict{}

			m := newFromEnv(v, env(tt.vars))

			if v.skipped != tt.skipped || v.failed != tt.failed {
				t.Errorf("skipped = %v, failed = %v; want %v, %v", v.skipped, v.failed, tt.skipped, tt.failed)
			}
			if ok := !tt.skipped && !tt.failed; ok && (m.URL != configured["MAILPIT_URL"] || m.SMTPAddr != configured["NODES_SMTP_ADDR"]) {
				t.Errorf("Mailpit = %+v, want the configured addresses", m)
			}
		})
	}
}

func send(t *testing.T, m Mailpit, messageID string) {
	t.Helper()
	msg := "From: a@exemplo.com\r\nTo: b@exemplo.com\r\nSubject: exactly\r\nMessage-ID: <" + messageID + ">\r\n\r\nbody\r\n"
	if err := smtp.SendMail(m.SMTPAddr, nil, "a@exemplo.com", []string{"b@exemplo.com"}, []byte(msg)); err != nil {
		t.Errorf("send %s: %v", messageID, err)
	}
}

func TestExactlyCountsADuplicateThatArrivesAfterTheFirstMessage(t *testing.T) {
	m := New(t)
	id := fmt.Sprintf("exactly-%d@mailpittest", time.Now().UnixNano())
	send(t, m, id)
	late := make(chan struct{})
	go func() {
		defer close(late)
		time.Sleep(quiet / 4)
		send(t, m, id)
	}()
	t.Cleanup(func() { <-late })

	if got := m.Exactly(t, id, 1); len(got) != 2 {
		t.Errorf("Exactly found %d messages, want the late duplicate counted", len(got))
	}
}

func TestExactlyReturnsTheMessagesWhenNoMoreArrive(t *testing.T) {
	m := New(t)
	id := fmt.Sprintf("exactly-%d@mailpittest", time.Now().UnixNano())
	send(t, m, id)

	if got := m.Exactly(t, id, 1); len(got) != 1 || got[0].MessageID != id {
		t.Errorf("Exactly = %+v, want the one message", got)
	}
}
