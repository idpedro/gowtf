package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/idpedro/gowtf/internal/platform/httpx"
)

type ActorKind string

const (
	ActorUser   ActorKind = "user"
	ActorAPIKey ActorKind = "api_key"
)

type Actor struct {
	Kind ActorKind
	ID   string
}

type Principal struct {
	WorkspaceID string
	Actor       Actor
}

var ErrUnauthenticated = errors.New("unauthenticated")

type Authenticator interface {
	Authenticate(r *http.Request) (Principal, error)
}

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

func Require(a Authenticator, log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Authenticate(r)
		if errors.Is(err, ErrUnauthenticated) {
			httpx.JSON(w, http.StatusUnauthorized, map[string]string{"error": ErrUnauthenticated.Error()})
			return
		}
		if err != nil {
			log.ErrorContext(r.Context(), "authenticate", slog.Any("error", err))
			httpx.JSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}
