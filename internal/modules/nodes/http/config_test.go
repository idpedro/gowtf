package http_test

import (
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	httpnode "github.com/idpedro/gowtf/internal/modules/nodes/http"
)

func TestParseAcceptsAFullConfig(t *testing.T) {
	got, err := httpnode.Spec.ParseConfig(json.RawMessage(`{
		"method": "post",
		"url": "https://erp.example.com/orders?source=gowtf",
		"headers": {"Authorization": "Bearer t0ken", "X-Tenant": "acme"},
		"body": {"order": 42},
		"timeout": "5s"
	}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := httpnode.Config{
		Method:  "POST",
		URL:     &url.URL{Scheme: "https", Host: "erp.example.com", Path: "/orders", RawQuery: "source=gowtf"},
		Headers: map[string]string{"Authorization": "Bearer t0ken", "X-Tenant": "acme"},
		Body:    json.RawMessage(`{"order": 42}`),
		Timeout: 5 * time.Second,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v, want %+v", got, want)
	}
}

func TestParseFillsTheDefaults(t *testing.T) {
	got, err := httpnode.Parse(json.RawMessage(`{"method":"GET","url":"http://erp.example.com","body":null}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Timeout != httpnode.DefaultTimeout || got.Body != nil || got.Headers != nil {
		t.Errorf("config = %+v, want the default timeout, no body and no headers", got)
	}
}

func TestParseAcceptsATabInAHeaderValue(t *testing.T) {
	got, err := httpnode.Parse(json.RawMessage(`{"method":"GET","url":"http://erp.example.com","headers":{"X-Note":"a\tb"}}`))
	if err != nil || got.Headers["X-Note"] != "a\tb" {
		t.Errorf("Parse = %+v, %v; want the tab accepted", got, err)
	}
}

func TestParseAcceptsTheTimeoutCeiling(t *testing.T) {
	got, err := httpnode.Parse(json.RawMessage(`{"method":"GET","url":"http://erp.example.com","timeout":"30s"}`))
	if err != nil || got.Timeout != httpnode.MaxTimeout {
		t.Errorf("Parse = %+v, %v; want the %s ceiling accepted", got, err, httpnode.MaxTimeout)
	}
}

func TestParseRejectsAnInvalidConfigPointingAtTheField(t *testing.T) {
	tests := []struct {
		name   string
		cfg    string
		field  string
		reason httpnode.ConfigReason
	}{
		{name: "unknown method", cfg: `{"method":"FETCH","url":"https://erp.example.com"}`, field: "method", reason: httpnode.ConfigReasonUnknownMethod},
		{name: "missing method", cfg: `{"url":"https://erp.example.com"}`, field: "method", reason: httpnode.ConfigReasonUnknownMethod},
		{name: "missing url", cfg: `{"method":"GET"}`, field: "url", reason: httpnode.ConfigReasonRequired},
		{name: "relative url", cfg: `{"method":"GET","url":"/orders"}`, field: "url", reason: httpnode.ConfigReasonNotHTTPURL},
		{name: "url without a host", cfg: `{"method":"GET","url":"https:///orders"}`, field: "url", reason: httpnode.ConfigReasonNotHTTPURL},
		{name: "url with another scheme", cfg: `{"method":"GET","url":"file:///etc/passwd"}`, field: "url", reason: httpnode.ConfigReasonNotHTTPURL},
		{name: "url that does not parse", cfg: `{"method":"GET","url":"http://erp.example.com/%zz"}`, field: "url", reason: httpnode.ConfigReasonNotHTTPURL},
		{name: "timeout above the ceiling", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":"31s"}`, field: "timeout", reason: httpnode.ConfigReasonTimeoutAboveTheLimit},
		{name: "timeout that is not positive", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":"0s"}`, field: "timeout", reason: httpnode.ConfigReasonTimeoutNotPositive},
		{name: "timeout that is not a duration", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":"soon"}`, field: "timeout", reason: httpnode.ConfigReasonTimeoutNotADuration},
		{name: "timeout as a number", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":10}`, field: "timeout", reason: httpnode.ConfigReasonWrongType},
		{name: "header with an invalid name", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X Tenant":"acme"}}`, field: "headers", reason: httpnode.ConfigReasonHeaderName},
		{name: "header with a line break", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"acme\r\nHost: evil"}}`, field: "headers.X-Tenant", reason: httpnode.ConfigReasonHeaderControl},
		{name: "header with a control character", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"ac\u0001me"}}`, field: "headers.X-Tenant", reason: httpnode.ConfigReasonHeaderControl},
		{name: "header with a DEL character", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"acme\u007f"}}`, field: "headers.X-Tenant", reason: httpnode.ConfigReasonHeaderControl},
		{name: "header with a NUL character", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"acme\u0000"}}`, field: "headers.X-Tenant", reason: httpnode.ConfigReasonHeaderControl},
		{name: "header repeated in another case", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-A":"1","x-a":"2"}}`, field: "headers.x-a", reason: httpnode.ConfigReasonHeaderRepeated},
		{name: "header that the engine sets", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"idempotency-key":"mine"}}`, field: "headers.idempotency-key", reason: httpnode.ConfigReasonHeaderSetByEngine},
		{name: "header that the transport sets", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"accept-encoding":"gzip"}}`, field: "headers.accept-encoding", reason: httpnode.ConfigReasonHeaderSetByTransport},
		{name: "unknown field", cfg: `{"method":"GET","url":"https://erp.example.com","tmeout":"5s"}`, field: "", reason: httpnode.ConfigReasonNotAnObject},
		{name: "not an object", cfg: `["GET"]`, field: "", reason: httpnode.ConfigReasonNotAnObject},
		{name: "no config", cfg: ``, field: "", reason: httpnode.ConfigReasonNotAnObject},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := httpnode.Spec.ParseConfig(json.RawMessage(tt.cfg))
			var ce *httpnode.ConfigError
			if !errors.As(err, &ce) || ce.Field != tt.field || ce.Reason != tt.reason {
				t.Errorf("err = %v, want a ConfigError on field %q with reason %q", err, tt.field, tt.reason)
			}
		})
	}
}

func TestConfigErrorNamesThePackageTheFieldTheReasonAndTheDetail(t *testing.T) {
	tests := []struct {
		err    httpnode.ConfigError
		prefix string
	}{
		{httpnode.ConfigError{Field: "timeout", Reason: httpnode.ConfigReasonTimeoutAboveTheLimit, Detail: "1m0s, max 30s"}, "http: timeout: "},
		{httpnode.ConfigError{Field: "url", Reason: httpnode.ConfigReasonRequired}, "http: url: "},
		{httpnode.ConfigError{Reason: httpnode.ConfigReasonNotAnObject, Detail: "EOF"}, "http: "},
	}
	for _, tt := range tests {
		got := tt.err.Error()
		if !strings.HasPrefix(got, tt.prefix) || !strings.Contains(got, string(tt.err.Reason)) || !strings.Contains(got, tt.err.Detail) {
			t.Errorf("Error() = %q, want it to start with %q and carry the reason and the detail", got, tt.prefix)
		}
	}
}

func TestTheHTTPNodeIsResentWhenItsEffectIsUncertain(t *testing.T) {
	if httpnode.Spec.OnUncertain != nodes.Resend {
		t.Fatalf("OnUncertain = %q, want %q", httpnode.Spec.OnUncertain, nodes.Resend)
	}
	if err := httpnode.Spec.Validate(); err != nil {
		t.Fatal(err)
	}
}
