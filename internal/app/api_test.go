package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadinessReportsEachModule(t *testing.T) {
	ok := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("connection refused") }

	tests := []struct {
		name       string
		checks     []check
		wantStatus int
		want       map[string]string
	}{
		{"all up", []check{{"events", ok}, {"engine", ok}}, http.StatusOK,
			map[string]string{"events": "ok", "engine": "ok"}},
		{"one down", []check{{"events", ok}, {"engine", down}}, http.StatusServiceUnavailable,
			map[string]string{"events": "ok", "engine": "unavailable"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			readiness(tt.checks, slog.New(slog.DiscardHandler)).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))

			if rec.Code != tt.wantStatus {
				t.Errorf("status: got %d, want %d", rec.Code, tt.wantStatus)
			}
			var body struct{ Modules map[string]string }
			if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			for k, v := range tt.want {
				if body.Modules[k] != v {
					t.Errorf("module %s: got %q, want %q", k, body.Modules[k], v)
				}
			}
		})
	}
}
