package auth_test

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/idpedro/gowtf/internal/platform/auth"
)

type authenticatorFunc func(*http.Request) (auth.Principal, error)

func (f authenticatorFunc) Authenticate(r *http.Request) (auth.Principal, error) { return f(r) }

func TestRequirePutsThePrincipalInTheContext(t *testing.T) {
	want := auth.Principal{WorkspaceID: "ws_1", Actor: auth.Actor{Kind: auth.ActorAPIKey, ID: "key_1"}}
	var got auth.Principal
	h := auth.Require(
		authenticatorFunc(func(*http.Request) (auth.Principal, error) { return want, nil }),
		slog.New(slog.DiscardHandler),
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got, _ = auth.FromContext(r.Context()) }),
	)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK || got != want {
		t.Fatalf("status %d, principal %+v; want 200 and %+v", rec.Code, got, want)
	}
}

func TestRequireRejectsWithoutCallingTheHandler(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"unauthenticated", fmt.Errorf("bad key: %w", auth.ErrUnauthenticated), http.StatusUnauthorized},
		{"authenticator failure", errors.New("identity store down"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			h := auth.Require(
				authenticatorFunc(func(*http.Request) (auth.Principal, error) { return auth.Principal{}, tt.err }),
				slog.New(slog.DiscardHandler),
				http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }),
			)

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

			if rec.Code != tt.wantStatus || called {
				t.Fatalf("status %d, handler called %v; want %d and not called", rec.Code, called, tt.wantStatus)
			}
		})
	}
}

func TestFromContextWithoutPrincipal(t *testing.T) {
	if _, ok := auth.FromContext(t.Context()); ok {
		t.Fatal("expected no principal")
	}
}
