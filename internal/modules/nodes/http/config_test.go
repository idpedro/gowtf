package http_test

import (
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"testing"
	"time"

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
		name  string
		cfg   string
		field string
	}{
		{name: "unknown method", cfg: `{"method":"FETCH","url":"https://erp.example.com"}`, field: "method"},
		{name: "missing method", cfg: `{"url":"https://erp.example.com"}`, field: "method"},
		{name: "missing url", cfg: `{"method":"GET"}`, field: "url"},
		{name: "relative url", cfg: `{"method":"GET","url":"/orders"}`, field: "url"},
		{name: "url without a host", cfg: `{"method":"GET","url":"https:///orders"}`, field: "url"},
		{name: "url with another scheme", cfg: `{"method":"GET","url":"file:///etc/passwd"}`, field: "url"},
		{name: "url that does not parse", cfg: `{"method":"GET","url":"http://erp.example.com/%zz"}`, field: "url"},
		{name: "timeout above the ceiling", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":"31s"}`, field: "timeout"},
		{name: "timeout that is not positive", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":"0s"}`, field: "timeout"},
		{name: "timeout that is not a duration", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":"soon"}`, field: "timeout"},
		{name: "timeout as a number", cfg: `{"method":"GET","url":"https://erp.example.com","timeout":10}`, field: "timeout"},
		{name: "header with an invalid name", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X Tenant":"acme"}}`, field: "headers"},
		{name: "header with a line break", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"acme\r\nHost: evil"}}`, field: "headers.X-Tenant"},
		{name: "header with a control character", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"ac\u0001me"}}`, field: "headers.X-Tenant"},
		{name: "header with a DEL character", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"acme\u007f"}}`, field: "headers.X-Tenant"},
		{name: "header with a NUL character", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-Tenant":"acme\u0000"}}`, field: "headers.X-Tenant"},
		{name: "header repeated in another case", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"X-A":"1","x-a":"2"}}`, field: "headers.x-a"},
		{name: "header that the engine sets", cfg: `{"method":"GET","url":"https://erp.example.com","headers":{"idempotency-key":"mine"}}`, field: "headers.idempotency-key"},
		{name: "unknown field", cfg: `{"method":"GET","url":"https://erp.example.com","tmeout":"5s"}`, field: ""},
		{name: "not an object", cfg: `["GET"]`, field: ""},
		{name: "no config", cfg: ``, field: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := httpnode.Spec.ParseConfig(json.RawMessage(tt.cfg))
			var ce *httpnode.ConfigError
			if !errors.As(err, &ce) || ce.Field != tt.field {
				t.Errorf("err = %v, want a ConfigError on field %q", err, tt.field)
			}
		})
	}
}
