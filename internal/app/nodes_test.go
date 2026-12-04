package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	httpnode "github.com/idpedro/gowtf/internal/modules/nodes/http"
	"github.com/idpedro/gowtf/internal/platform/config"
)

func TestTheRegistryHasEveryNodeType(t *testing.T) {
	r := nodeRegistry(config.Config{})
	for _, typ := range []string{"trigger", "condition", "http", "end"} {
		if _, ok := r.Spec(typ); !ok {
			t.Errorf("type %q is not registered", typ)
		}
	}
	if _, ok := r.Executor("http"); !ok {
		t.Error("http has no executor")
	}
}

func TestTheHTTPNodeFollowsThePrivateNetworksSetting(t *testing.T) {
	tests := []struct {
		name    string
		allow   bool
		blocked bool
		hits    int32
	}{
		{name: "refused by default", allow: false, blocked: true, hits: 0},
		{name: "allowed when configured", allow: true, blocked: false, hits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}))
			t.Cleanup(s.Close)
			r := nodeRegistry(config.Config{HTTPAllowPrivateNetworks: tt.allow})
			spec, _ := r.Spec(httpnode.Type)
			cfg, err := spec.ParseConfig(json.RawMessage(`{"method":"GET","url":"` + s.URL + `"}`))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			executor, ok := r.Executor(httpnode.Type)
			if !ok {
				t.Fatal("http has no executor")
			}

			_, err = executor.Execute(t.Context(), nodes.Call{Config: cfg, IdempotencyKey: "run-1:call", Attempt: 1})

			if blocked := errors.Is(err, httpnode.ErrBlockedAddress); blocked != tt.blocked || (!tt.blocked && err != nil) {
				t.Errorf("err = %v, want blocked %v", err, tt.blocked)
			}
			if hits.Load() != tt.hits {
				t.Errorf("the server received %d requests, want %d", hits.Load(), tt.hits)
			}
		})
	}
}
