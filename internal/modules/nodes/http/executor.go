package http

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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

const (
	maxResponseBytes = 1 << 20
	maxRedirects     = 10
)

var ErrRedirectRefused = errors.New("http: redirect refused")

var defaultPorts = map[string]string{"http": "80", "https": "443"}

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
	return &Executor{client: &http.Client{Transport: transport, CheckRedirect: checkRedirect}}
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("%w: stopped after %d redirects", ErrRedirectRefused, maxRedirects)
	}
	if origin(req.URL) != origin(via[0].URL) {
		return fmt.Errorf("%w: %s leaves the origin %s", ErrRedirectRefused, redact(req.URL), origin(via[0].URL))
	}
	return nil
}

func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = defaultPorts[u.Scheme]
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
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
		if retryCannotHelp(err) {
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

func retryCannotHelp(err error) bool {
	var (
		verification *tls.CertificateVerificationError
		authority    x509.UnknownAuthorityError
		hostname     x509.HostnameError
		invalid      x509.CertificateInvalidError
	)
	return errors.Is(err, ErrBlockedAddress) || errors.Is(err, ErrRedirectRefused) ||
		errors.As(err, &verification) || errors.As(err, &authority) ||
		errors.As(err, &hostname) || errors.As(err, &invalid)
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
			return withoutNUL(v)
		}
	}
	return jsonbSafe(string(body))
}

func withoutNUL(v any) any {
	switch v := v.(type) {
	case string:
		return replaceNUL(v)
	case []any:
		for i, item := range v {
			v[i] = withoutNUL(item)
		}
		return v
	case map[string]any:
		clean := make(map[string]any, len(v))
		for k, item := range v {
			clean[replaceNUL(k)] = withoutNUL(item)
		}
		return clean
	default:
		return v
	}
}

func jsonbSafe(text string) string {
	return replaceNUL(strings.ToValidUTF8(text, "\uFFFD"))
}

func replaceNUL(s string) string {
	return strings.ReplaceAll(s, "\x00", "\uFFFD")
}

func isJSON(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
}
