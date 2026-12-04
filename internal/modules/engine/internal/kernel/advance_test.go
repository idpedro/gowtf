package kernel_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

var t0 = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

var fakes = kernel.New(map[string]kernel.Predicate{
	"yes": kernel.PredicateFunc(func(kernel.Node, kernel.RunState) (bool, error) { return true, nil }),
	"no":  kernel.PredicateFunc(func(kernel.Node, kernel.RunState) (bool, error) { return false, nil }),
	"boom": kernel.PredicateFunc(func(kernel.Node, kernel.RunState) (bool, error) {
		return false, errors.New("exploded")
	}),
})

func effect(id string) kernel.Node {
	return kernel.Node{ID: id, Type: "http", Kind: kernel.KindEffect, Config: json.RawMessage(`{"url":"x"}`)}
}

func check(id, typ string) kernel.Node {
	return kernel.Node{ID: id, Type: typ, Kind: kernel.KindCompute}
}

func end(id string) kernel.Node {
	return kernel.Node{ID: id, Type: "end", Kind: kernel.KindEnd}
}

func edge(from, to string) kernel.Edge {
	return kernel.Edge{From: from, To: to}
}

func branch(from, to string, b kernel.Branch) kernel.Edge {
	return kernel.Edge{From: from, To: to, Branch: b}
}

func runAction(id string) kernel.RunAction {
	return kernel.RunAction{NodeID: id, Type: "http", Config: json.RawMessage(`{"url":"x"}`), IdempotencyKey: "r1:" + id}
}

func pending() kernel.RunState {
	return kernel.RunState{ID: "r1", Status: kernel.RunPending}
}

func waitingOn(node string) kernel.RunState {
	return kernel.RunState{ID: "r1", Status: kernel.RunRunning, Current: node, StartedAt: t0, Steps: map[string]kernel.StepResult{}}
}

func done(node string) kernel.StepResult {
	return kernel.StepResult{NodeID: node, Status: kernel.StepCompleted}
}

func TestAdvance(t *testing.T) {
	linear := kernel.Graph{
		Start: "a",
		Nodes: []kernel.Node{effect("a"), effect("b"), end("end")},
		Edges: []kernel.Edge{edge("a", "b"), edge("b", "end")},
	}
	fork := func(predicate string) kernel.Graph {
		return kernel.Graph{
			Start: "c",
			Nodes: []kernel.Node{check("c", predicate), effect("on_true"), effect("on_false")},
			Edges: []kernel.Edge{branch("c", "on_true", kernel.BranchTrue), branch("c", "on_false", kernel.BranchFalse)},
		}
	}

	tests := []struct {
		name        string
		graph       kernel.Graph
		run         kernel.RunState
		in          kernel.StepResult
		want        []kernel.Command
		wantStatus  kernel.RunStatus
		wantCurrent string
		wantFail    string
	}{
		{
			name:        "pending run starts at the first effect",
			graph:       linear,
			run:         pending(),
			want:        []kernel.Command{runAction("a")},
			wantStatus:  kernel.RunRunning,
			wantCurrent: "a",
		},
		{
			name:        "completed effect moves to the next one",
			graph:       linear,
			run:         waitingOn("a"),
			in:          done("a"),
			want:        []kernel.Command{runAction("b")},
			wantStatus:  kernel.RunRunning,
			wantCurrent: "b",
		},
		{
			name:       "last effect completes the run",
			graph:      linear,
			run:        waitingOn("b"),
			in:         done("b"),
			want:       []kernel.Command{kernel.Complete{}},
			wantStatus: kernel.RunCompleted,
		},
		{
			name:       "graph starting at an end completes at once",
			graph:      kernel.Graph{Start: "end", Nodes: []kernel.Node{end("end")}},
			run:        pending(),
			want:       []kernel.Command{kernel.Complete{}},
			wantStatus: kernel.RunCompleted,
		},
		{
			name:        "predicate that holds takes the true branch",
			graph:       fork("yes"),
			run:         pending(),
			want:        []kernel.Command{runAction("on_true")},
			wantStatus:  kernel.RunRunning,
			wantCurrent: "on_true",
		},
		{
			name:        "predicate that does not hold takes the false branch",
			graph:       fork("no"),
			run:         pending(),
			want:        []kernel.Command{runAction("on_false")},
			wantStatus:  kernel.RunRunning,
			wantCurrent: "on_false",
		},
		{
			name:        "result for a node the run is not waiting on is ignored",
			graph:       linear,
			run:         waitingOn("b"),
			in:          done("a"),
			wantStatus:  kernel.RunRunning,
			wantCurrent: "b",
		},
		{
			name:        "empty result on a running run is ignored",
			graph:       linear,
			run:         waitingOn("a"),
			wantStatus:  kernel.RunRunning,
			wantCurrent: "a",
		},
		{
			name:       "result after the run completed is ignored",
			graph:      linear,
			run:        kernel.RunState{ID: "r1", Status: kernel.RunCompleted},
			in:         done("b"),
			wantStatus: kernel.RunCompleted,
		},
		{
			name:     "failed effect fails the run",
			graph:    linear,
			run:      waitingOn("a"),
			in:       kernel.StepResult{NodeID: "a", Status: kernel.StepFailed, Error: &kernel.StepError{Message: "503"}},
			wantFail: `node "a" failed: 503`,
		},
		{
			name:     "failed effect without an error still fails",
			graph:    linear,
			run:      waitingOn("a"),
			in:       kernel.StepResult{NodeID: "a", Status: kernel.StepFailed},
			wantFail: `node "a" failed: no error reported`,
		},
		{
			name:     "unknown step status fails the run",
			graph:    linear,
			run:      waitingOn("a"),
			in:       kernel.StepResult{NodeID: "a", Status: "weird"},
			wantFail: `node "a" reported unknown status "weird"`,
		},
		{
			name:     "effect without an outgoing edge fails",
			graph:    kernel.Graph{Start: "a", Nodes: []kernel.Node{effect("a")}},
			run:      waitingOn("a"),
			in:       done("a"),
			wantFail: `node "a" has no outgoing edge`,
		},
		{
			name: "predicate without the chosen branch fails",
			graph: kernel.Graph{
				Start: "c",
				Nodes: []kernel.Node{check("c", "yes"), end("end")},
				Edges: []kernel.Edge{branch("c", "end", kernel.BranchFalse)},
			},
			run:      pending(),
			wantFail: `node "c" has no "true" branch`,
		},
		{
			name:     "compute node of an unregistered type fails",
			graph:    kernel.Graph{Start: "c", Nodes: []kernel.Node{check("c", "set")}},
			run:      pending(),
			wantFail: `node "c": no predicate registered for type "set"`,
		},
		{
			name:     "predicate that cannot be checked fails the run",
			graph:    kernel.Graph{Start: "c", Nodes: []kernel.Node{check("c", "boom")}},
			run:      pending(),
			wantFail: `node "c": exploded`,
		},
		{
			name:     "edge to a missing node fails",
			graph:    kernel.Graph{Start: "ghost"},
			run:      pending(),
			wantFail: `node "ghost" not found`,
		},
		{
			name: "compute nodes in a cycle fail instead of looping",
			graph: kernel.Graph{
				Start: "c1",
				Nodes: []kernel.Node{check("c1", "yes"), check("c2", "yes")},
				Edges: []kernel.Edge{branch("c1", "c2", kernel.BranchTrue), branch("c2", "c1", kernel.BranchTrue)},
			},
			run:      pending(),
			wantFail: "compute nodes form a cycle",
		},
		{
			name:     "unknown node kind fails",
			graph:    kernel.Graph{Start: "x", Nodes: []kernel.Node{{ID: "x", Kind: "teleport"}}},
			run:      pending(),
			wantFail: `node "x" has unknown kind "teleport"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.wantFail != "" {
				tt.want = []kernel.Command{kernel.Fail{Reason: tt.wantFail}}
				tt.wantStatus = kernel.RunFailed
			}

			got, cmds := fakes.Advance(tt.graph, tt.run, tt.in, t0)

			if !reflect.DeepEqual(cmds, tt.want) {
				t.Errorf("commands = %#v, want %#v", cmds, tt.want)
			}
			if got.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", got.Status, tt.wantStatus)
			}
			if got.Current != tt.wantCurrent {
				t.Errorf("current = %q, want %q", got.Current, tt.wantCurrent)
			}
			if got.Failure != tt.wantFail {
				t.Errorf("failure = %q, want %q", got.Failure, tt.wantFail)
			}
			if tt.want == nil && !reflect.DeepEqual(got, tt.run) {
				t.Errorf("ignored input changed the run: got %#v, want %#v", got, tt.run)
			}
		})
	}
}

func TestAdvanceRecordsTimes(t *testing.T) {
	g := kernel.Graph{Start: "a", Nodes: []kernel.Node{effect("a"), end("end")}, Edges: []kernel.Edge{edge("a", "end")}}

	run, _ := fakes.Advance(g, pending(), kernel.StepResult{}, t0)
	if !run.StartedAt.Equal(t0) {
		t.Errorf("started at = %v, want %v", run.StartedAt, t0)
	}
	if !run.FinishedAt.IsZero() {
		t.Errorf("finished at = %v, want zero while running", run.FinishedAt)
	}

	later := t0.Add(time.Minute)
	run, _ = fakes.Advance(g, run, done("a"), later)
	if !run.StartedAt.Equal(t0) {
		t.Errorf("started at moved to %v", run.StartedAt)
	}
	if !run.FinishedAt.Equal(later) {
		t.Errorf("finished at = %v, want %v", run.FinishedAt, later)
	}
}

func TestAdvanceRecordsTheChosenBranchWithoutMutatingTheInput(t *testing.T) {
	g := kernel.Graph{
		Start: "a",
		Nodes: []kernel.Node{effect("a"), check("c", "no"), end("end")},
		Edges: []kernel.Edge{edge("a", "c"), branch("c", "end", kernel.BranchFalse)},
	}
	before := waitingOn("a")

	after, _ := fakes.Advance(g, before, done("a"), t0)

	if len(before.Steps) != 0 {
		t.Errorf("input steps were mutated: %v", before.Steps)
	}
	if len(after.Steps) != 3 {
		t.Errorf("got %d steps, want a, c and end", len(after.Steps))
	}
	if got := after.Steps["c"]; got.Branch != kernel.BranchFalse || got.Output != nil {
		t.Errorf("predicate step = %+v, want branch false and no output", got)
	}
}

func TestNewCopiesTheRegistry(t *testing.T) {
	registry := map[string]kernel.Predicate{}
	k := kernel.New(registry)
	registry["yes"] = kernel.PredicateFunc(func(kernel.Node, kernel.RunState) (bool, error) { return true, nil })

	g := kernel.Graph{Start: "c", Nodes: []kernel.Node{check("c", "yes")}}
	run, _ := k.Advance(g, pending(), kernel.StepResult{}, t0)

	if run.Failure != `node "c": no predicate registered for type "yes"` {
		t.Errorf("registry changed after New: failure = %q", run.Failure)
	}
}

func TestAbortFailsARunThatHasNotFinished(t *testing.T) {
	tests := []struct {
		name string
		run  kernel.RunState
		want kernel.RunState
	}{
		{"pending", pending(), kernel.RunState{ID: "r1", Status: kernel.RunFailed, Failure: "no graph", FinishedAt: t0}},
		{"running", waitingOn("a"), kernel.RunState{ID: "r1", Status: kernel.RunFailed, Failure: "no graph", StartedAt: t0, FinishedAt: t0, Steps: map[string]kernel.StepResult{}}},
		{"completed", kernel.RunState{ID: "r1", Status: kernel.RunCompleted, FinishedAt: t0}, kernel.RunState{ID: "r1", Status: kernel.RunCompleted, FinishedAt: t0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.run.Abort(t0, "no graph"); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
