package sendmail_test

import (
	"encoding/json"
	"errors"
	"net/mail"
	"reflect"
	"strings"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail"
)

func TestParseAcceptsAFullConfig(t *testing.T) {
	got, err := sendmail.Spec.ParseConfig(json.RawMessage(`{
		"from": "Loja <loja@exemplo.com>",
		"to": "cliente@exemplo.com",
		"subject": "Pedido confirmado",
		"text": "Obrigado pela compra."
	}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := sendmail.Config{
		From:    &mail.Address{Name: "Loja", Address: "loja@exemplo.com"},
		To:      &mail.Address{Address: "cliente@exemplo.com"},
		Subject: "Pedido confirmado",
		Text:    "Obrigado pela compra.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v, want %+v", got, want)
	}
}

func TestParseAcceptsAMessageWithoutText(t *testing.T) {
	got, err := sendmail.Parse(json.RawMessage(`{"from":"loja@exemplo.com","to":"cliente@exemplo.com","subject":"Olá"}`))
	if err != nil || got.Text != "" {
		t.Errorf("Parse = %+v, %v; want an empty body accepted", got, err)
	}
}

func longAddress(n int) string {
	const domain = "@exemplo.com"
	return strings.Repeat("a", n-len(domain)) + domain
}

func TestParseAcceptsTheLongestSubjectAddressesAndText(t *testing.T) {
	subject := strings.Repeat("ã", sendmail.MaxSubjectRunes)
	from, to := longAddress(sendmail.MaxAddressBytes), longAddress(sendmail.MaxAddressBytes)
	text := strings.Repeat("ã", sendmail.MaxTextBytes/2)
	got, err := sendmail.Parse(json.RawMessage(`{"from":"` + from + `","to":"` + to + `","subject":"` + subject + `","text":"` + text + `"}`))
	if err != nil || got.Subject != subject || got.From.Address != from || got.To.Address != to || got.Text != text {
		t.Errorf("Parse = %+v, %v; want the limits accepted", got, err)
	}
}

func TestParseRejectsAnInvalidConfigPointingAtTheField(t *testing.T) {
	tests := []struct {
		name   string
		cfg    string
		field  string
		reason sendmail.ConfigReason
	}{
		{name: "missing from", cfg: `{"to":"c@exemplo.com","subject":"s"}`, field: "from", reason: sendmail.ConfigReasonRequired},
		{name: "missing to", cfg: `{"from":"l@exemplo.com","subject":"s"}`, field: "to", reason: sendmail.ConfigReasonRequired},
		{name: "blank to", cfg: `{"from":"l@exemplo.com","to":"  ","subject":"s"}`, field: "to", reason: sendmail.ConfigReasonRequired},
		{name: "malformed to", cfg: `{"from":"l@exemplo.com","to":"cliente.exemplo.com","subject":"s"}`, field: "to", reason: sendmail.ConfigReasonNotAnEmail},
		{name: "two recipients", cfg: `{"from":"l@exemplo.com","to":"a@exemplo.com, b@exemplo.com","subject":"s"}`, field: "to", reason: sendmail.ConfigReasonNotAnEmail},
		{name: "malformed from", cfg: `{"from":"loja","to":"c@exemplo.com","subject":"s"}`, field: "from", reason: sendmail.ConfigReasonNotAnEmail},
		{name: "missing subject", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","text":"t"}`, field: "subject", reason: sendmail.ConfigReasonRequired},
		{name: "blank subject", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":" \t "}`, field: "subject", reason: sendmail.ConfigReasonRequired},
		{name: "header injected in the subject", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":"Oi\r\nBcc: todos@exemplo.com"}`, field: "subject", reason: sendmail.ConfigReasonLineBreak},
		{name: "line feed in the subject", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":"Oi\nBcc: todos@exemplo.com"}`, field: "subject", reason: sendmail.ConfigReasonLineBreak},
		{name: "carriage return in to", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com\rBcc: todos@exemplo.com","subject":"s"}`, field: "to", reason: sendmail.ConfigReasonLineBreak},
		{name: "line feed in from", cfg: `{"from":"l@exemplo.com\nBcc: todos@exemplo.com","to":"c@exemplo.com","subject":"s"}`, field: "from", reason: sendmail.ConfigReasonLineBreak},
		{name: "NUL in to", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com\u0000","subject":"s"}`, field: "to", reason: sendmail.ConfigReasonNUL},
		{name: "NUL in the subject", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":"s\u0000"}`, field: "subject", reason: sendmail.ConfigReasonNUL},
		{name: "NUL in the text", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":"s","text":"a\u0000b"}`, field: "text", reason: sendmail.ConfigReasonNUL},
		{name: "subject too long", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":"` + strings.Repeat("ã", sendmail.MaxSubjectRunes+1) + `"}`, field: "subject", reason: sendmail.ConfigReasonTooLong},
		{name: "text too long", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":"s","text":"` + strings.Repeat("ã", sendmail.MaxTextBytes/2) + `a"}`, field: "text", reason: sendmail.ConfigReasonTooLong},
		{name: "to too long", cfg: `{"from":"l@exemplo.com","to":"` + longAddress(sendmail.MaxAddressBytes+1) + `","subject":"s"}`, field: "to", reason: sendmail.ConfigReasonTooLong},
		{name: "from too long", cfg: `{"from":"` + longAddress(sendmail.MaxAddressBytes+1) + `","to":"c@exemplo.com","subject":"s"}`, field: "from", reason: sendmail.ConfigReasonTooLong},
		{name: "subject as a number", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":42}`, field: "subject", reason: sendmail.ConfigReasonWrongType},
		{name: "unknown field", cfg: `{"from":"l@exemplo.com","to":"c@exemplo.com","subject":"s","html":"<p>"}`, field: "", reason: sendmail.ConfigReasonNotAnObject},
		{name: "not an object", cfg: `["c@exemplo.com"]`, field: "", reason: sendmail.ConfigReasonNotAnObject},
		{name: "no config", cfg: ``, field: "", reason: sendmail.ConfigReasonNotAnObject},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := sendmail.Spec.ParseConfig(json.RawMessage(tt.cfg))
			var ce *sendmail.ConfigError
			if !errors.As(err, &ce) || ce.Field != tt.field || ce.Reason != tt.reason {
				t.Errorf("err = %v, want a ConfigError on field %q with reason %q", err, tt.field, tt.reason)
			}
		})
	}
}

func TestConfigErrorNamesThePackageTheFieldTheReasonAndTheDetail(t *testing.T) {
	err := &sendmail.ConfigError{Field: "to", Reason: sendmail.ConfigReasonNotAnEmail, Detail: `"x"`}
	if got, want := err.Error(), `sendmail: to: is not an e-mail address: "x"`; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestTheSendMailNodeFailsInsteadOfResendingWhenItsEffectIsUncertain(t *testing.T) {
	if err := sendmail.Spec.Validate(); err != nil {
		t.Fatalf("spec: %v", err)
	}
	if sendmail.Spec.Kind != nodes.KindEffect || sendmail.Spec.OnUncertain != nodes.Fail {
		t.Errorf("spec = %+v, want an effect that fails when uncertain", sendmail.Spec)
	}
}
