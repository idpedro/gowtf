package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

const Type = "http"

const (
	DefaultTimeout = 10 * time.Second
	MaxTimeout     = 30 * time.Second
)

var methods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}

const (
	idempotencyHeader    = "Idempotency-Key"
	acceptEncodingHeader = "Accept-Encoding"
)

var Spec = nodes.Spec{
	Type:        Type,
	Kind:        nodes.KindEffect,
	OnUncertain: nodes.Resend,
	ParseConfig: func(raw json.RawMessage) (any, error) { return Parse(raw) },
}

type Config struct {
	Method  string
	URL     *url.URL
	Headers map[string]string
	Body    json.RawMessage
	Timeout time.Duration
}

type ConfigReason string

const (
	ConfigReasonNotAnObject          ConfigReason = "want an object with method and url"
	ConfigReasonWrongType            ConfigReason = "has the wrong JSON type"
	ConfigReasonUnknownMethod        ConfigReason = "is not a supported method"
	ConfigReasonRequired             ConfigReason = "is required"
	ConfigReasonNotHTTPURL           ConfigReason = "is not an absolute http or https URL"
	ConfigReasonHeaderName           ConfigReason = "is not a valid header name"
	ConfigReasonHeaderRepeated       ConfigReason = "repeats a header, header names are case-insensitive"
	ConfigReasonHeaderSetByEngine    ConfigReason = "is set by the engine on every call"
	ConfigReasonHeaderSetByTransport ConfigReason = "is set by the transport, which decompresses the response"
	ConfigReasonHeaderControl        ConfigReason = "has a control character other than a tab"
	ConfigReasonTimeoutNotADuration  ConfigReason = "is not a duration such as \"10s\""
	ConfigReasonTimeoutNotPositive   ConfigReason = "must be positive"
	ConfigReasonTimeoutAboveTheLimit ConfigReason = "is above the limit"
)

type ConfigError struct {
	Field  string
	Reason ConfigReason
	Detail string
}

func (e *ConfigError) Error() string {
	msg := "http: "
	if e.Field != "" {
		msg += e.Field + ": "
	}
	msg += string(e.Reason)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

type rawConfig struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
	Timeout string            `json:"timeout"`
}

func Parse(raw json.RawMessage) (Config, error) {
	r, err := decode(raw)
	if err != nil {
		return Config{}, err
	}
	c := Config{Method: strings.ToUpper(r.Method), Headers: r.Headers, Timeout: DefaultTimeout}

	if !slices.Contains(methods, c.Method) {
		return Config{}, &ConfigError{Field: "method", Reason: ConfigReasonUnknownMethod, Detail: fmt.Sprintf("%q, want one of %s", r.Method, strings.Join(methods, ", "))}
	}
	if c.URL, err = parseURL(r.URL); err != nil {
		return Config{}, err
	}
	if err := checkHeaders(r.Headers); err != nil {
		return Config{}, err
	}
	if len(r.Body) > 0 && !bytes.Equal(r.Body, []byte("null")) {
		c.Body = r.Body
	}
	if r.Timeout != "" {
		d, err := time.ParseDuration(r.Timeout)
		switch {
		case err != nil:
			return Config{}, &ConfigError{Field: "timeout", Reason: ConfigReasonTimeoutNotADuration, Detail: fmt.Sprintf("%q", r.Timeout)}
		case d <= 0:
			return Config{}, &ConfigError{Field: "timeout", Reason: ConfigReasonTimeoutNotPositive, Detail: d.String()}
		case d > MaxTimeout:
			return Config{}, &ConfigError{Field: "timeout", Reason: ConfigReasonTimeoutAboveTheLimit, Detail: fmt.Sprintf("%s, max %s", d, MaxTimeout)}
		}
		c.Timeout = d
	}
	return c, nil
}

func decode(raw json.RawMessage) (rawConfig, error) {
	var r rawConfig
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(&r)
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return rawConfig{}, &ConfigError{Field: typeErr.Field, Reason: ConfigReasonWrongType, Detail: fmt.Sprintf("want a %s, got a JSON %s", typeErr.Type, typeErr.Value)}
	case err != nil:
		return rawConfig{}, &ConfigError{Reason: ConfigReasonNotAnObject, Detail: err.Error()}
	}
	return r, nil
}

func parseURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	switch {
	case s == "":
		return nil, &ConfigError{Field: "url", Reason: ConfigReasonRequired}
	case err != nil:
		return nil, &ConfigError{Field: "url", Reason: ConfigReasonNotHTTPURL, Detail: err.Error()}
	case u.Scheme != "http" && u.Scheme != "https", u.Host == "":
		return nil, &ConfigError{Field: "url", Reason: ConfigReasonNotHTTPURL, Detail: fmt.Sprintf("%q", s)}
	}
	return u, nil
}

func checkHeaders(h map[string]string) error {
	seen := make(map[string]string, len(h))
	for _, name := range slices.Sorted(maps.Keys(h)) {
		at := "headers." + name
		canonical := http.CanonicalHeaderKey(name)
		first, repeated := seen[canonical]
		switch {
		case !isToken(name):
			return &ConfigError{Field: "headers", Reason: ConfigReasonHeaderName, Detail: fmt.Sprintf("%q", name)}
		case repeated:
			return &ConfigError{Field: at, Reason: ConfigReasonHeaderRepeated, Detail: fmt.Sprintf("%q", first)}
		case canonical == idempotencyHeader:
			return &ConfigError{Field: at, Reason: ConfigReasonHeaderSetByEngine}
		case canonical == acceptEncodingHeader:
			return &ConfigError{Field: at, Reason: ConfigReasonHeaderSetByTransport}
		case hasControl(h[name]):
			return &ConfigError{Field: at, Reason: ConfigReasonHeaderControl}
		}
		seen[canonical] = name
	}
	return nil
}

func hasControl(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool {
		return (r < ' ' && r != '\t') || r == 0x7f
	})
}

func isToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r > '~' || r <= ' ' || strings.ContainsRune(`"(),/:;<=>?@[\]{}`, r) {
			return false
		}
	}
	return true
}
