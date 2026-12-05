package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	httpnode "github.com/idpedro/gowtf/internal/modules/nodes/http"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail/sendmailtest"
	"github.com/idpedro/gowtf/internal/platform/config"
)

func TestTheRegistryHasEveryNodeType(t *testing.T) {
	r := nodeRegistry(config.Config{})
	for _, typ := range []string{"trigger", "condition", "http", "send_mail", "end"} {
		if _, ok := r.Spec(typ); !ok {
			t.Errorf("type %q is not registered", typ)
		}
	}
	for _, typ := range []string{"http", "send_mail"} {
		if _, ok := r.Executor(typ); !ok {
			t.Errorf("%s has no executor", typ)
		}
	}
}

func TestTheSendMailNodeSendsToTheConfiguredServer(t *testing.T) {
	s := sendmailtest.NewServer(t)
	r := nodeRegistry(config.Config{NodesSMTPAddr: s.Addr})
	spec, _ := r.Spec(sendmail.Type)
	cfg, err := spec.ParseConfig(json.RawMessage(`{"from":"loja@example.com","to":"client@example.com","subject":"Welcome"}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	executor, _ := r.Executor(sendmail.Type)

	out, err := executor.Execute(t.Context(), nodes.Call{Config: cfg, IdempotencyKey: "run-1:mail", Attempt: 1})

	if err != nil || out["message_id"] != sendmail.MessageID("run-1:mail", "loja@example.com") {
		t.Fatalf("Execute = %v, %v; want the message id", out, err)
	}
	if n := len(s.Delivered()); n != 1 {
		t.Errorf("the configured server received %d messages, want 1", n)
	}
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "localhost"
	}
	if got := s.Sessions()[0].Hello; got != hostname {
		t.Errorf("EHLO %q, want the machine's name %q", got, hostname)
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
			r := nodeRegistry(config.Config{NodesHTTPAllowPrivateNetworks: tt.allow})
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

func TestOnlyTheWorkerWarnsThatPrivateNetworksAreAllowed(t *testing.T) {
	tests := []struct {
		role  string
		allow bool
		warns int
	}{
		{role: "worker", allow: true, warns: 1},
		{role: "worker", allow: false, warns: 0},
		{role: "api", allow: true, warns: 0},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s allow=%v", tt.role, tt.allow), func(t *testing.T) {
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			cfg := config.Config{DatabaseURL: "://unreachable", NodesHTTPAllowPrivateNetworks: tt.allow}

			c, err := Parse([]string{tt.role})
			if err != nil {
				t.Fatal(err)
			}
			if err := Run(t.Context(), c, cfg, log, io.Discard); err == nil {
				t.Fatal("want the run to stop at the database")
			}

			if got := strings.Count(logs.String(), `level=WARN msg="NODES_HTTP_ALLOW_PRIVATE_NETWORKS`); got != tt.warns {
				t.Errorf("warnings = %d, want %d; logs:\n%s", got, tt.warns, logs.String())
			}
		})
	}
}
