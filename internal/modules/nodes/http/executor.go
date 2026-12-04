package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

const maxResponseBytes = 1 << 20

type Options struct {
	AllowPrivateNetworks bool
}

type Executor struct {
	client *http.Client
}

type dialControl func(network, address string, c syscall.RawConn) error

func NewExecutor(o Options) *Executor {
	if o.AllowPrivateNetworks {
		return newExecutor(nil)
	}
	return newExecutor(refusePrivate)
}

func newExecutor(control dialControl) *Executor {
	dialer := &net.Dialer{Control: control}
	transport := &http.Transport{
		DialContext:       dialer.DialContext,
		ForceAttemptHTTP2: true,
		IdleConnTimeout:   90 * time.Second,
	}
	return &Executor{client: &http.Client{Transport: transport}}
}

func (e *Executor) Execute(ctx context.Context, call nodes.Call) (map[string]any, error) {
	c, ok := call.Config.(Config)
	if !ok {
		return nil, nodes.Permanent(fmt.Errorf("http: config is %T, want a parsed http.Config", call.Config))
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	target := c.Method + " " + redact(c.URL)

	req, err := newRequest(ctx, c, call.IdempotencyKey)
	if err != nil {
		return nil, nodes.Permanent(fmt.Errorf("http: build the request %s: %w", target, withoutURL(err)))
	}
	resp, err := e.client.Do(req)
	if err != nil {
		err = fmt.Errorf("http: %s: %w", target, withoutURL(err))
		if errors.Is(err, ErrBlockedAddress) {
			return nil, nodes.Permanent(err)
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if err := statusError(target, resp); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("http: read the response of %s: %w", target, err)
	}
	if len(body) > maxResponseBytes {
		return nil, nodes.Permanent(fmt.Errorf("http: the response of %s is larger than %d bytes", target, maxResponseBytes))
	}
	return map[string]any{"status": resp.StatusCode, "body": decodeBody(resp.Header.Get("Content-Type"), body)}, nil
}

func newRequest(ctx context.Context, c Config, idempotencyKey string) (*http.Request, error) {
	var body io.Reader
	if c.Body != nil {
		body = bytes.NewReader(c.Body)
	}
	req, err := http.NewRequestWithContext(ctx, c.Method, c.URL.String(), body)
	if err != nil {
		return nil, err
	}
	if c.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range c.Headers {
		req.Header.Set(name, value)
	}
	req.Header.Set(idempotencyHeader, idempotencyKey)
	return req, nil
}

func redact(u *url.URL) string {
	r := *u
	r.RawQuery, r.ForceQuery, r.Fragment, r.RawFragment = "", false, "", ""
	return r.Redacted()
}

func withoutURL(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}

func statusError(target string, resp *http.Response) error {
	code := resp.StatusCode
	if code < 400 {
		return nil
	}
	err := fmt.Errorf("http: %s responded %s", target, resp.Status)
	if code >= 500 || code == http.StatusRequestTimeout || code == http.StatusTooManyRequests {
		return err
	}
	return nodes.Permanent(err)
}

func decodeBody(contentType string, body []byte) any {
	if len(body) == 0 {
		return nil
	}
	if isJSON(contentType) {
		var v any
		if err := json.Unmarshal(body, &v); err == nil {
			return v
		}
	}
	return jsonbSafe(string(body))
}

func jsonbSafe(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", "\uFFFD")
}

func isJSON(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
}
