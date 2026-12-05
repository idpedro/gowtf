package http

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

func config(t *testing.T, raw string) Config {
	t.Helper()
	c, err := Parse(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	return c
}

func get(t *testing.T, url string) Config {
	t.Helper()
	return config(t, `{"method":"GET","url":"`+url+`"}`)
}

func call(c Config) nodes.Call {
	return nodes.Call{Config: c, IdempotencyKey: "run-1:call", Attempt: 1}
}

func respond(status int, contentType, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func server(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func isPermanent(err error) bool {
	var perm *nodes.PermanentError
	return errors.As(err, &perm)
}

func TestASuccessfulCallReturnsTheStatusAndTheDecodedJSON(t *testing.T) {
	var got struct {
		method, path, contentType, tenant string
		body                              map[string]any
	}
	s := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path = r.Method, r.URL.Path
		got.contentType, got.tenant = r.Header.Get("Content-Type"), r.Header.Get("X-Tenant")
		if err := json.NewDecoder(r.Body).Decode(&got.body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		respond(http.StatusCreated, "application/json; charset=utf-8", `{"id":"42","items":[1,2]}`)(w, r)
	}))
	c := config(t, `{"method":"POST","url":"`+s.URL+`/orders","headers":{"X-Tenant":"acme"},"body":{"order":7}}`)

	out, err := newExecutor(nil).Execute(t.Context(), call(c))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := map[string]any{"status": 201, "body": map[string]any{"id": "42", "items": []any{1.0, 2.0}}}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("output = %#v, want %#v", out, want)
	}
	if got.method != "POST" || got.path != "/orders" || got.contentType != "application/json" || got.tenant != "acme" {
		t.Errorf("request = %+v", got)
	}
	if !reflect.DeepEqual(got.body, map[string]any{"order": 7.0}) {
		t.Errorf("request body = %v, want the configured JSON", got.body)
	}
}

func TestAConfiguredContentTypeWinsOverTheDefault(t *testing.T) {
	var contentType string
	s := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusNoContent)
	}))
	c := config(t, `{"method":"PUT","url":"`+s.URL+`","headers":{"Content-Type":"application/merge-patch+json"},"body":{}}`)

	if _, err := newExecutor(nil).Execute(t.Context(), call(c)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if contentType != "application/merge-patch+json" {
		t.Errorf("content type = %q, want the configured one", contentType)
	}
}

func TestTheResponseBodyIsDecodedOnlyWhenItIsJSON(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		want        any
	}{
		{name: "json", contentType: "application/json", body: `{"ok":true}`, want: map[string]any{"ok": true}},
		{name: "json suffix", contentType: "application/problem+json", body: `{"title":"x"}`, want: map[string]any{"title": "x"}},
		{name: "text", contentType: "text/plain", body: "accepted", want: "accepted"},
		{name: "no content type", body: "accepted", want: "accepted"},
		{name: "json that does not decode", contentType: "application/json", body: `{oops`, want: "{oops"},
		{name: "empty", contentType: "application/json", body: "", want: nil},
		{name: "text the database cannot store", contentType: "application/octet-stream", body: "a\x00b\xff", want: "a�b�"},
		{
			name: "json the database cannot store", contentType: "application/json",
			body: `{"k\u0000":["v\u0000",{"n\u0000":"\u0000"}],"ok":"a\u0000b"}`,
			want: map[string]any{"k\uFFFD": []any{"v\uFFFD", map[string]any{"n\uFFFD": "\uFFFD"}}, "ok": "a\uFFFDb"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := server(t, respond(http.StatusOK, tt.contentType, tt.body))

			out, err := newExecutor(nil).Execute(t.Context(), call(get(t, s.URL)))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(out["body"], tt.want) {
				t.Errorf("body = %#v, want %#v", out["body"], tt.want)
			}
		})
	}
}

func TestEveryAttemptSendsTheSameIdempotencyKey(t *testing.T) {
	var (
		mu   sync.Mutex
		keys []string
	)
	s := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	e, c := newExecutor(nil), get(t, s.URL)

	for attempt := 1; attempt <= 3; attempt++ {
		_, _ = e.Execute(t.Context(), nodes.Call{Config: c, IdempotencyKey: "run-1:call", Attempt: attempt})
	}

	if want := []string{"run-1:call", "run-1:call", "run-1:call"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("keys = %q, want %q", keys, want)
	}
}

func TestAClientErrorIsPermanent(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 422} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			s := server(t, respond(status, "application/json", `{"error":"no"}`))

			_, err := newExecutor(nil).Execute(t.Context(), call(get(t, s.URL)))
			if !isPermanent(err) || !strings.Contains(err.Error(), http.StatusText(status)) {
				t.Errorf("err = %v, want a permanent error with the status", err)
			}
		})
	}
}

func TestInstabilityIsTransient(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	slow := server(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))

	tests := []struct {
		name string
		cfg  func(t *testing.T) Config
	}{
		{name: "408", cfg: answering(http.StatusRequestTimeout)},
		{name: "429", cfg: answering(http.StatusTooManyRequests)},
		{name: "500", cfg: answering(http.StatusInternalServerError)},
		{name: "503", cfg: answering(http.StatusServiceUnavailable)},
		{name: "slower than the timeout", cfg: func(t *testing.T) Config {
			return config(t, `{"method":"GET","url":"`+slow.URL+`","timeout":"50ms"}`)
		}},
		{name: "connection refused", cfg: func(t *testing.T) Config { return get(t, closed.URL) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newExecutor(nil).Execute(t.Context(), call(tt.cfg(t)))
			if err == nil || isPermanent(err) {
				t.Errorf("err = %v, want a transient error", err)
			}
		})
	}
}

func answering(status int) func(t *testing.T) Config {
	return func(t *testing.T) Config {
		return get(t, server(t, respond(status, "", "")).URL)
	}
}

func TestAResponseAtTheLimitIsRead(t *testing.T) {
	s := server(t, respond(http.StatusOK, "text/plain", strings.Repeat("a", maxResponseBytes)))

	out, err := newExecutor(nil).Execute(t.Context(), call(get(t, s.URL)))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if body, _ := out["body"].(string); len(body) != maxResponseBytes {
		t.Errorf("body has %d bytes, want %d", len(body), maxResponseBytes)
	}
}

func TestAnEndlessResponseIsCutAtTheLimit(t *testing.T) {
	s := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		chunk := []byte(strings.Repeat("a", 32<<10))
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}))
	c := config(t, `{"method":"GET","url":"`+s.URL+`","timeout":"1s"}`)

	_, err := newExecutor(nil).Execute(t.Context(), call(c))
	if !isPermanent(err) {
		t.Errorf("err = %v, want a permanent error for the size", err)
	}
}

func TestErrorsDoNotLeakTheCredentialsOrTheQuery(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	tests := []struct {
		name string
		host string
	}{
		{name: "error status", host: server(t, respond(http.StatusNotFound, "", "")).Listener.Addr().String()},
		{name: "connection refused", host: closed.Listener.Addr().String()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := get(t, "http://user:hunter2@"+tt.host+"/orders?api_key=SECRET")

			_, err := newExecutor(nil).Execute(t.Context(), call(c))
			if err == nil {
				t.Fatal("want an error")
			}
			msg := err.Error()
			if strings.Contains(msg, "hunter2") || strings.Contains(msg, "api_key") || strings.Contains(msg, "SECRET") {
				t.Errorf("err = %q, leaks the password or the query", msg)
			}
			if !strings.HasPrefix(msg, "http: GET http://user:xxxxx@"+tt.host+"/orders") {
				t.Errorf("err = %q, want the method and the redacted URL", msg)
			}
		})
	}
}

func TestATransportErrorKeepsItsCause(t *testing.T) {
	slow := server(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	c := config(t, `{"method":"GET","url":"`+slow.URL+`","timeout":"50ms"}`)

	_, err := newExecutor(nil).Execute(t.Context(), call(c))
	if !errors.Is(err, context.DeadlineExceeded) || isPermanent(err) {
		t.Errorf("err = %v, want a transient error wrapping context.DeadlineExceeded", err)
	}
}

func TestThePrivateNetworkIsRefusedBeforeTheCallLeaves(t *testing.T) {
	var hits atomic.Int32
	s := server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	port := s.Listener.Addr().(*net.TCPAddr).Port

	for _, url := range []string{
		s.URL,
		fmt.Sprintf("http://localhost:%d/", port),
		"http://10.0.0.5/",
		"http://169.254.169.254/latest/meta-data/",
		fmt.Sprintf("http://[::1]:%d/", port),
		fmt.Sprintf("http://[::ffff:127.0.0.1]:%d/", port),
	} {
		t.Run(url, func(t *testing.T) {
			_, err := NewExecutor(Options{}).Execute(t.Context(), call(get(t, url)))
			if !isPermanent(err) || !errors.Is(err, ErrBlockedAddress) {
				t.Errorf("err = %v, want a permanent ErrBlockedAddress", err)
			}
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the server received %d requests, want none", n)
	}
}

func TestARedirectCannotLeadIntoThePrivateNetwork(t *testing.T) {
	var internalHits atomic.Int32
	internal := server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	var originHits atomic.Int32
	origin := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		http.Redirect(w, r, internal.URL+"/admin", http.StatusFound)
	}))
	originOnly := func(network, address string, c syscall.RawConn) error {
		if address == origin.Listener.Addr().String() {
			return nil
		}
		return refusePrivate(network, address, c)
	}

	_, err := newExecutor(originOnly).Execute(t.Context(), call(get(t, origin.URL)))

	if !isPermanent(err) {
		t.Errorf("err = %v, want a permanent error", err)
	}
	if originHits.Load() != 1 || internalHits.Load() != 0 {
		t.Errorf("origin hits = %d, internal hits = %d; want the origin called and the redirect refused", originHits.Load(), internalHits.Load())
	}
}

func TestARedirectToAnotherOriginIsRefusedBeforeTheHeadersLeave(t *testing.T) {
	var (
		mu       sync.Mutex
		received []string
	)
	var otherHost string
	other := server(t, redirectOnce(&otherHost, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Header.Get("X-Api-Key")+" "+r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})))
	otherHost = fmt.Sprintf("http://localhost:%d/landing", other.Listener.Addr().(*net.TCPAddr).Port)
	otherPort, notHTTP := other.URL+"/landing", "file:///etc/passwd"
	var otherScheme string
	sameHostAndPort := server(t, redirectOnce(&otherScheme, nil))
	otherScheme = "https://" + sameHostAndPort.Listener.Addr().String() + "/landing"

	tests := []struct {
		name   string
		origin string
	}{
		{name: "another host", origin: other.URL},
		{name: "another port", origin: server(t, redirectOnce(&otherPort, nil)).URL},
		{name: "another scheme", origin: sameHostAndPort.URL},
		{name: "a scheme that is not http", origin: server(t, redirectOnce(&notHTTP, nil)).URL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := config(t, `{"method":"POST","url":"`+tt.origin+`/start","headers":{"X-Api-Key":"SECRET"}}`)

			_, err := newExecutor(nil).Execute(t.Context(), call(c))

			if !isPermanent(err) || !errors.Is(err, ErrRedirectRefused) {
				t.Errorf("err = %v, want a permanent ErrRedirectRefused", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(received) != 0 {
				t.Errorf("the other origin received %q, want nothing", received)
			}
		})
	}
}

func redirectOnce(location *string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, *location, http.StatusTemporaryRedirect)
			return
		}
		if next != nil {
			next.ServeHTTP(w, r)
		}
	})
}

func TestARedirectWithinTheOriginIsFollowedWithTheHeaders(t *testing.T) {
	var apiKey, idempotencyKey string
	s := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusTemporaryRedirect)
			return
		}
		apiKey, idempotencyKey = r.Header.Get("X-Api-Key"), r.Header.Get("Idempotency-Key")
		respond(http.StatusOK, "text/plain", "moved")(w, r)
	}))
	c := config(t, `{"method":"POST","url":"`+s.URL+`/old","headers":{"X-Api-Key":"k"}}`)

	out, err := newExecutor(nil).Execute(t.Context(), call(c))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["body"] != "moved" || apiKey != "k" || idempotencyKey != "run-1:call" {
		t.Errorf("output = %v, headers = %q %q; want the redirect followed with the headers", out, apiKey, idempotencyKey)
	}
}

func TestARedirectLoopIsPermanent(t *testing.T) {
	var hits atomic.Int32
	s := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, r.URL.Path, http.StatusFound)
	}))
	c := config(t, `{"method":"GET","url":"`+s.URL+`/loop","timeout":"2s"}`)

	_, err := newExecutor(nil).Execute(t.Context(), call(c))

	if !isPermanent(err) || !errors.Is(err, ErrRedirectRefused) {
		t.Errorf("err = %v, want a permanent ErrRedirectRefused", err)
	}
	if n := hits.Load(); n != maxRedirects {
		t.Errorf("the server received %d requests, want %d", n, maxRedirects)
	}
}

func TestAnUntrustedCertificateIsPermanent(t *testing.T) {
	s := httptest.NewTLSServer(respond(http.StatusOK, "text/plain", "ok"))
	t.Cleanup(s.Close)
	port := s.Listener.Addr().(*net.TCPAddr).Port
	trusting := func(t *testing.T) *Executor {
		e := newExecutor(nil)
		roots := x509.NewCertPool()
		roots.AddCert(s.Certificate())
		e.client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		return e
	}

	tests := []struct {
		name     string
		executor func(t *testing.T) *Executor
		url      string
	}{
		{name: "unknown authority", executor: func(*testing.T) *Executor { return newExecutor(nil) }, url: s.URL},
		{name: "another host name", executor: trusting, url: fmt.Sprintf("https://localhost:%d/", port)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.executor(t).Execute(t.Context(), call(get(t, tt.url)))
			if !isPermanent(err) {
				t.Errorf("err = %v, want a permanent error", err)
			}
		})
	}
}

func TestTheTransportIgnoresTheProxyEnvironment(t *testing.T) {
	transport, ok := newExecutor(nil).client.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Error("the transport uses a proxy; the address checked at dial time would be the proxy's")
	}
}

func TestLocalServicesAreReachableWhenPrivateNetworksAreAllowed(t *testing.T) {
	s := server(t, respond(http.StatusOK, "text/plain", "pong"))

	out, err := NewExecutor(Options{AllowPrivateNetworks: true}).Execute(t.Context(), call(get(t, s.URL)))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["status"] != 200 || out["body"] != "pong" {
		t.Errorf("output = %v", out)
	}
}

func TestExecuteRejectsAnUnparsedConfig(t *testing.T) {
	_, err := newExecutor(nil).Execute(t.Context(), nodes.Call{Config: json.RawMessage(`{}`)})
	if !isPermanent(err) {
		t.Errorf("err = %v, want a permanent error", err)
	}
}
