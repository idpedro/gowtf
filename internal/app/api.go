package app

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/idpedro/gowtf/internal/platform/config"
	"github.com/idpedro/gowtf/internal/platform/httpx"
)

func runAPI(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	m, err := wire(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer m.close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.Handle("GET /readyz", readiness(m.checks, log))

	m.identity.Routes(mux)
	m.events.Routes(mux)
	m.workflows.Routes(mux)
	m.engine.Routes(mux)
	m.history.Routes(mux)

	return httpx.Serve(ctx, cfg.HTTPAddr, mux, cfg.ShutdownTimeout, log)
}

func readiness(checks []check, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		status := http.StatusOK
		modules := make(map[string]string, len(checks))
		for _, c := range checks {
			if err := c.probe(ctx); err != nil {
				log.WarnContext(ctx, "readiness probe failed", slog.String("module", c.name), slog.Any("error", err))
				modules[c.name] = "unavailable"
				status = http.StatusServiceUnavailable
				continue
			}
			modules[c.name] = "ok"
		}
		httpx.JSON(w, status, map[string]any{"modules": modules})
	})
}
