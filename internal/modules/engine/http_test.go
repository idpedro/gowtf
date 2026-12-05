package engine

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	httpnode "github.com/idpedro/gowtf/internal/modules/nodes/http"
	"github.com/idpedro/gowtf/internal/modules/workflows"
)

func setupHTTP(t *testing.T, o httpnode.Options) harness {
	t.Helper()
	r := registry(newEffect())
	r.RegisterEffect(httpnode.Spec, httpnode.NewExecutor(o))
	return setupNodes(t, r)
}

var allowLocal = httpnode.Options{AllowPrivateNetworks: true}

type answer struct {
	status int
	body   string
}

type erp struct {
	mu      sync.Mutex
	keys    []string
	answers []answer
}

func newERP(t *testing.T, answers ...answer) (*erp, string) {
	t.Helper()
	e := &erp{answers: answers}
	s := httptest.NewServer(e)
	t.Cleanup(s.Close)
	return e, s.URL
}

func (e *erp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.keys = append(e.keys, r.Header.Get("Idempotency-Key"))
	a := e.answers[min(len(e.keys), len(e.answers))-1]
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.status)
	_, _ = io.WriteString(w, a.body)
}

func (e *erp) received() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.keys)
}

func (h harness) publishHTTP(t *testing.T, workspaceID, config string) (string, error) {
	t.Helper()
	v, err := h.workflows.Publish(t.Context(), workspaceID, workflows.Definition{
		Nodes: []workflows.Node{
			{ID: "paid", Type: "trigger", Config: json.RawMessage(`{"event":"com.acme.order.paid"}`)},
			{ID: "call", Type: httpnode.Type, Config: json.RawMessage(config)},
			{ID: "done", Type: "end"},
		},
		Edges: []workflows.Edge{{From: "paid", To: "call"}, {From: "call", To: "done"}},
	})
	return v.ID, err
}

func (h harness) mustPublishHTTP(t *testing.T, workspaceID, config string) string {
	t.Helper()
	id, err := h.publishHTTP(t, workspaceID, config)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return id
}

func (h harness) callJob(t *testing.T, runID string) (status string, attempt int) {
	t.Helper()
	err := h.db.QueryRow(t.Context(), "SELECT status, attempt FROM jobs WHERE run_id = $1 AND node_id = 'call'", runID).Scan(&status, &attempt)
	if err != nil {
		t.Fatal(err)
	}
	return status, attempt
}

func post(url string) string {
	return `{"method":"POST","url":"` + url + `/orders","body":{"order":7}}`
}

func TestAnHTTPStepCompletesTheRunWithTheResponseAsItsOutput(t *testing.T) {
	_, url := newERP(t, answer{http.StatusCreated, `{"id":"42"}`})
	h := setupHTTP(t, allowLocal)
	version := h.mustPublishHTTP(t, "ws-a", post(url))
	h.runWorkers(t)

	r := h.finished(t, "ws-a", h.start(t, "ws-a", version, `{}`))

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	step := r.State.Steps["call"]
	if step.Status != kernel.StepCompleted || !sameJSON(t, step.Output, `{"status":201,"body":{"id":"42"}}`) {
		t.Errorf("call step = %+v (output %s), want status 201 and the response JSON", step, step.Output)
	}
}

func TestAnHTTPResponseWithANULCharacterIsStored(t *testing.T) {
	_, url := newERP(t, answer{http.StatusOK, `{"note\u0000":"a\u0000b"}`})
	h := setupHTTP(t, allowLocal)
	version := h.mustPublishHTTP(t, "ws-a", post(url))
	h.runWorkers(t)

	r := h.finished(t, "ws-a", h.start(t, "ws-a", version, `{}`))

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	if out := r.State.Steps["call"].Output; !sameJSON(t, out, `{"status":200,"body":{"note\ufffd":"a\ufffdb"}}`) {
		t.Errorf("call output = %s, want the NUL replaced by U+FFFD", out)
	}
}

func TestAnHTTPStepRetriesInstabilityWithTheSameIdempotencyKey(t *testing.T) {
	api, url := newERP(t, answer{http.StatusServiceUnavailable, `{}`}, answer{http.StatusCreated, `{"id":"42"}`})
	h := setupHTTP(t, allowLocal)
	version := h.mustPublishHTTP(t, "ws-a", post(url))
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed after the retry", r.State)
	}
	if want := []string{id + ":call", id + ":call"}; !slices.Equal(api.received(), want) {
		t.Errorf("idempotency keys = %q, want %q", api.received(), want)
	}
	if status, attempt := h.callJob(t, id); status != "done" || attempt != 2 {
		t.Errorf("call job = %s on attempt %d, want done on attempt 2", status, attempt)
	}
}

func TestAnHTTPClientErrorFailsTheRunWithoutARetry(t *testing.T) {
	api, url := newERP(t, answer{http.StatusNotFound, `{"error":"unknown order"}`})
	h := setupHTTP(t, allowLocal)
	version := h.mustPublishHTTP(t, "ws-a", post(url))
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, "404") {
		t.Errorf("run = %+v, want failed with the status", r.State)
	}
	if n := len(api.received()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	if status, attempt := h.callJob(t, id); status != "done" || attempt != 1 {
		t.Errorf("call job = %s on attempt %d, want done on its only attempt", status, attempt)
	}
}

func TestAnHTTPStepToABlockedAddressFailsTheRunWithTheReason(t *testing.T) {
	api, url := newERP(t, answer{http.StatusOK, `{}`})
	h := setupHTTP(t, httpnode.Options{})
	version := h.mustPublishHTTP(t, "ws-a", post(url))
	h.runWorkers(t)

	id := h.start(t, "ws-a", version, `{}`)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, httpnode.ErrBlockedAddress.Error()) {
		t.Errorf("run = %+v, want failed because the address is blocked", r.State)
	}
	if n := len(api.received()); n != 0 {
		t.Errorf("requests = %d, want none", n)
	}
	if status, attempt := h.callJob(t, id); status != "done" || attempt != 1 {
		t.Errorf("call job = %s on attempt %d, want done on its only attempt", status, attempt)
	}
}

func TestPublishingRejectsAnInvalidHTTPConfigPointingAtTheField(t *testing.T) {
	h := setupHTTP(t, httpnode.Options{})
	tests := []struct {
		name, config, field string
	}{
		{"unknown method", `{"method":"FETCH","url":"https://erp.example.com"}`, "method"},
		{"relative url", `{"method":"GET","url":"/orders"}`, "url"},
		{"timeout above the ceiling", `{"method":"GET","url":"https://erp.example.com","timeout":"1m"}`, "timeout"},
		{"header that the transport sets", `{"method":"GET","url":"https://erp.example.com","headers":{"Accept-Encoding":"gzip"}}`, "headers.Accept-Encoding"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := h.publishHTTP(t, "ws-a", tt.config)

			var compileErr *workflows.CompileError
			if !errors.As(err, &compileErr) || len(compileErr.Problems) != 1 {
				t.Fatalf("err = %v, want a CompileError with one problem", err)
			}
			p := compileErr.Problems[0]
			if p.Node != "call" || !strings.Contains(p.Message, "http: "+tt.field+":") {
				t.Errorf("problem = %+v, want it on node call pointing at %s", p, tt.field)
			}
		})
	}
}
