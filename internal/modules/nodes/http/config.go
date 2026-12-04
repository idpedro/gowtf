package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

const idempotencyHeader = "Idempotency-Key"

var Spec = nodes.Spec{
	Type:        Type,
	Kind:        nodes.KindEffect,
	ParseConfig: func(raw json.RawMessage) (any, error) { return Parse(raw) },
}

type Config struct {
	Method  string
	URL     string
	Headers map[string]string
	Body    json.RawMessage
	Timeout time.Duration
}

type ConfigError struct {
	Field  string
	Detail string
}

func (e *ConfigError) Error() string {
	if e.Field == "" {
		return "http: " + e.Detail
	}
	return fmt.Sprintf("http: %s: %s", e.Field, e.Detail)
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
	c := Config{Method: strings.ToUpper(r.Method), URL: r.URL, Headers: r.Headers, Timeout: DefaultTimeout}

	if !slices.Contains(methods, c.Method) {
		return Config{}, &ConfigError{Field: "method", Detail: fmt.Sprintf("%q is not one of %s", r.Method, strings.Join(methods, ", "))}
	}
	if err := checkURL(r.URL); err != nil {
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
			return Config{}, &ConfigError{Field: "timeout", Detail: fmt.Sprintf("%q is not a duration such as \"10s\"", r.Timeout)}
		case d <= 0:
			return Config{}, &ConfigError{Field: "timeout", Detail: "must be positive"}
		case d > MaxTimeout:
			return Config{}, &ConfigError{Field: "timeout", Detail: fmt.Sprintf("%s is above the %s limit", d, MaxTimeout)}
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
		return rawConfig{}, &ConfigError{Field: typeErr.Field, Detail: fmt.Sprintf("want a %s, got a JSON %s", typeErr.Type, typeErr.Value)}
	case err != nil:
		return rawConfig{}, &ConfigError{Detail: fmt.Sprintf("want an object with method and url: %v", err)}
	}
	return r, nil
}

func checkURL(s string) error {
	u, err := url.Parse(s)
	switch {
	case s == "":
		return &ConfigError{Field: "url", Detail: "is required"}
	case err != nil:
		return &ConfigError{Field: "url", Detail: err.Error()}
	case u.Scheme != "http" && u.Scheme != "https", u.Host == "":
		return &ConfigError{Field: "url", Detail: fmt.Sprintf("%q is not an absolute http or https URL", s)}
	}
	return nil
}

func checkHeaders(h map[string]string) error {
	for name, value := range h {
		at := "headers." + name
		switch {
		case !isToken(name):
			return &ConfigError{Field: "headers", Detail: fmt.Sprintf("%q is not a valid header name", name)}
		case strings.EqualFold(name, idempotencyHeader):
			return &ConfigError{Field: at, Detail: "is set by the engine on every call"}
		case strings.ContainsAny(value, "\r\n\x00"):
			return &ConfigError{Field: at, Detail: "has a line break or a NUL character"}
		}
	}
	return nil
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
