package kernel_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

func failedOn(node string) kernel.RunState {
	return kernel.RunState{
		ID:     "r1",
		Status: kernel.RunFailed,
		Steps: map[string]kernel.StepResult{
			"crm": done("crm"),
			node:  {NodeID: node, Status: kernel.StepFailed, Error: &kernel.StepError{Message: "gave up after 5 attempts: 503"}},
		},
		Failure:    `node "` + node + `" failed: gave up after 5 attempts: 503`,
		StartedAt:  t0,
		FinishedAt: t0.Add(time.Minute),
	}
}

func TestReopenWaitsOnTheFailedNodeAgainAndKeepsTheStepsBeforeIt(t *testing.T) {
	before := failedOn("notify")

	got, err := before.Reopen("notify")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	want := kernel.RunState{
		ID:        "r1",
		Status:    kernel.RunRunning,
		Steps:     map[string]kernel.StepResult{"crm": done("crm")},
		Current:   "notify",
		StartedAt: t0,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("reopened = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(before, failedOn("notify")) {
		t.Errorf("reopen changed its input: %+v", before)
	}
}

func TestAReopenedRunTakesTheNewResultOfTheNodeAndGoesOn(t *testing.T) {
	g := kernel.Graph{
		Start: "crm",
		Nodes: []kernel.Node{effect("crm"), effect("notify"), end("end")},
		Edges: []kernel.Edge{edge("crm", "notify"), edge("notify", "end")},
	}
	reopened, err := failedOn("notify").Reopen("notify")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}

	got, cmds := fakes.Advance(g, reopened, done("notify"), t0)
	if got.Status != kernel.RunCompleted || !reflect.DeepEqual(cmds, []kernel.Command{kernel.Complete{}}) {
		t.Fatalf("run = %+v, commands = %#v; want completed", got, cmds)
	}
	if got.Steps["notify"].Status != kernel.StepCompleted {
		t.Errorf("notify = %+v, want the new completed step", got.Steps["notify"])
	}
}

func TestReopenRefusesARunThatDidNotFailOnTheNode(t *testing.T) {
	tests := []struct {
		name string
		run  kernel.RunState
		node string
		want error
	}{
		{"pending", pending(), "notify", kernel.ErrNotFailed},
		{"running", waitingOn("notify"), "notify", kernel.ErrNotFailed},
		{"completed", kernel.RunState{ID: "r1", Status: kernel.RunCompleted, Steps: map[string]kernel.StepResult{"notify": done("notify")}}, "notify", kernel.ErrNotFailed},
		{"failed on another node", failedOn("billing"), "notify", kernel.ErrNotFailedOnNode},
		{"failed on a node, asked for one that completed", failedOn("notify"), "crm", kernel.ErrNotFailedOnNode},
		{"failed without a step", pending().Abort(t0, "version not found"), "notify", kernel.ErrNotFailedOnNode},
		{"failed on a node, asked for no node", failedOn("notify"), "", kernel.ErrNotFailedOnNode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run.Reopen(tt.node)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if !reflect.DeepEqual(got, tt.run) {
				t.Errorf("a refused reopen changed the run: %+v", got)
			}
		})
	}
}
