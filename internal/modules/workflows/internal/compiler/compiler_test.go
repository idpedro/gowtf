package compiler_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
	"github.com/idpedro/gowtf/internal/modules/workflows/internal/compiler"
)

type notifier struct{}

func (notifier) Execute(context.Context, nodes.Call) (map[string]any, error) {
	return nil, nil
}

var notify = nodes.Spec{
	Type:        "notify",
	Kind:        nodes.KindEffect,
	OnUncertain: nodes.Resend,
	ParseConfig: func(raw json.RawMessage) (any, error) { return raw, nil },
}

func registry() *nodes.Registry {
	r := nodes.NewRegistry()
	r.RegisterTrigger(trigger.Spec)
	r.RegisterCompute(condition.Spec, condition.Predicate{})
	r.RegisterEffect(notify, notifier{})
	r.RegisterEnd(end.Spec)
	return r
}

func node(id, typ, config string) compiler.Node {
	n := compiler.Node{ID: id, Type: typ}
	if config != "" {
		n.Config = json.RawMessage(config)
	}
	return n
}

func start(id string) compiler.Node { return node(id, "trigger", `{"event":"com.acme.order.paid"}`) }
func cond(id string) compiler.Node {
	return node(id, "condition", `{"path":"trigger.data.amount","op":"gt","value":100}`)
}
func notifyNode(id string) compiler.Node { return node(id, "notify", `{"to":"ops"}`) }
func stop(id string) compiler.Node       { return node(id, "end", "") }

func edge(from, to string) compiler.Edge { return compiler.Edge{From: from, To: to} }
func branch(from, to, b string) compiler.Edge {
	return compiler.Edge{From: from, To: to, Branch: b}
}

func valid() compiler.Definition {
	return compiler.Definition{
		Nodes: []compiler.Node{start("t"), cond("c"), notifyNode("s"), stop("done"), stop("skip")},
		Edges: []compiler.Edge{
			edge("t", "c"),
			branch("c", "s", "true"),
			branch("c", "skip", "false"),
			edge("s", "done"),
		},
	}
}

func TestCompile(t *testing.T) {
	got, err := compiler.Compile(valid(), registry())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	if got.Trigger.ID != "t" || got.Trigger.Parsed != (trigger.Config{Event: "com.acme.order.paid"}) {
		t.Errorf("trigger = %+v", got.Trigger)
	}
	if got.Start != "c" {
		t.Errorf("start = %q, want c", got.Start)
	}

	kinds := map[string]nodes.Kind{}
	for _, n := range got.Nodes {
		kinds[n.ID] = n.Kind
		if n.Kind == nodes.KindCompute && n.Parsed == nil {
			t.Errorf("node %q: config was not parsed", n.ID)
		}
	}
	want := map[string]nodes.Kind{"c": nodes.KindCompute, "s": nodes.KindEffect, "done": nodes.KindEnd, "skip": nodes.KindEnd}
	if !reflect.DeepEqual(kinds, want) {
		t.Errorf("kinds = %v, want %v (trigger left out)", kinds, want)
	}
	if len(got.Edges) != 3 {
		t.Errorf("edges = %v, want the three after the trigger", got.Edges)
	}
}

func TestCompileRejects(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(d *compiler.Definition)
		def   *compiler.Definition
		wants []compiler.Problem
	}{
		{
			name:  "node without an id",
			edit:  func(d *compiler.Definition) { d.Nodes = append(d.Nodes, stop("")) },
			wants: []compiler.Problem{{Message: "node #5 has no id"}},
		},
		{
			name:  "two nodes with the same id",
			edit:  func(d *compiler.Definition) { d.Nodes = append(d.Nodes, stop("s")) },
			wants: []compiler.Problem{{Node: "s", Message: "id is used by more than one node"}},
		},
		{
			name: "unknown type",
			edit: func(d *compiler.Definition) {
				d.Nodes = append(d.Nodes, node("x", "teleport", ""))
				d.Edges = append(d.Edges, edge("x", "done"))
			},
			wants: []compiler.Problem{
				{Node: "x", Message: `unknown type "teleport"`},
				{Node: "x", Message: "not reachable from the trigger"},
			},
		},
		{
			name: "invalid config",
			edit: func(d *compiler.Definition) {
				d.Nodes[1] = node("c", "condition", `{"and":[{"path":"trigger","op":"like","value":1}]}`)
			},
			wants: []compiler.Problem{{Node: "c", Message: `invalid config: condition: and[0]: unknown operator "like"`}},
		},
		{
			name: "no trigger",
			def: &compiler.Definition{
				Nodes: []compiler.Node{notifyNode("s"), stop("done")},
				Edges: []compiler.Edge{edge("s", "done")},
			},
			wants: []compiler.Problem{{Message: "workflow has no trigger"}},
		},
		{
			name: "two triggers",
			edit: func(d *compiler.Definition) {
				d.Nodes = append(d.Nodes, start("t2"))
				d.Edges = append(d.Edges, edge("t2", "c"))
			},
			wants: []compiler.Problem{
				{Node: "t", Message: "workflow has 2 triggers, want one"},
				{Node: "t2", Message: "workflow has 2 triggers, want one"},
			},
		},
		{
			name:  "edge into the trigger",
			edit:  func(d *compiler.Definition) { d.Edges[3] = edge("s", "t") },
			wants: []compiler.Problem{{Node: "t", Message: `a trigger cannot have incoming edges (from "s")`}, {Node: "done", Message: "not reachable from the trigger"}, {Node: "t", Message: "is part of a cycle: t -> c -> s -> t"}},
		},
		{
			name:  "edge from an unknown node",
			edit:  func(d *compiler.Definition) { d.Edges = append(d.Edges, edge("ghost", "done")) },
			wants: []compiler.Problem{{Message: `edge from unknown node "ghost" to "done"`}},
		},
		{
			name:  "edge to an unknown node",
			edit:  func(d *compiler.Definition) { d.Edges[3] = edge("s", "ghost") },
			wants: []compiler.Problem{{Node: "s", Message: `edge to unknown node "ghost"`}, {Node: "s", Message: "needs an outgoing edge"}, {Node: "done", Message: "not reachable from the trigger"}},
		},
		{
			name:  "missing branch",
			edit:  func(d *compiler.Definition) { d.Edges = d.Edges[:2]; d.Edges = append(d.Edges, edge("s", "done")) },
			wants: []compiler.Problem{{Node: "c", Message: `branch "false" is not wired`}, {Node: "skip", Message: "not reachable from the trigger"}},
		},
		{
			name: "branch wired twice",
			edit: func(d *compiler.Definition) { d.Edges[2] = branch("c", "skip", "true") },
			wants: []compiler.Problem{
				{Node: "c", Message: `branch "true" is wired more than once`},
				{Node: "c", Message: `branch "false" is not wired`},
			},
		},
		{
			name: "unknown branch",
			edit: func(d *compiler.Definition) { d.Edges[2] = branch("c", "skip", "maybe") },
			wants: []compiler.Problem{
				{Node: "c", Message: `edge to "skip" has branch "maybe", want one of true, false`},
				{Node: "c", Message: `branch "false" is not wired`},
			},
		},
		{
			name:  "labeled edge out of a node that does not branch",
			edit:  func(d *compiler.Definition) { d.Edges[3] = branch("s", "done", "true") },
			wants: []compiler.Problem{{Node: "s", Message: `edge to "done" has branch "true", but this node does not branch`}},
		},
		{
			name:  "node without an outgoing edge",
			edit:  func(d *compiler.Definition) { d.Edges = d.Edges[:3] },
			wants: []compiler.Problem{{Node: "s", Message: "needs an outgoing edge"}, {Node: "done", Message: "not reachable from the trigger"}},
		},
		{
			name:  "node with two outgoing edges",
			edit:  func(d *compiler.Definition) { d.Edges = append(d.Edges, edge("s", "skip")) },
			wants: []compiler.Problem{{Node: "s", Message: "has 2 outgoing edges, want one"}},
		},
		{
			name:  "trigger without an outgoing edge",
			edit:  func(d *compiler.Definition) { d.Edges = d.Edges[1:] },
			wants: []compiler.Problem{{Node: "t", Message: "needs an outgoing edge"}, {Node: "c", Message: "not reachable from the trigger"}, {Node: "s", Message: "not reachable from the trigger"}, {Node: "done", Message: "not reachable from the trigger"}, {Node: "skip", Message: "not reachable from the trigger"}},
		},
		{
			name:  "edge out of an end",
			edit:  func(d *compiler.Definition) { d.Edges = append(d.Edges, edge("done", "skip")) },
			wants: []compiler.Problem{{Node: "done", Message: "an end node has no outgoing edges, got 1"}},
		},
		{
			name: "unreachable island",
			edit: func(d *compiler.Definition) {
				d.Nodes = append(d.Nodes, notifyNode("orphan"), stop("orphan_end"))
				d.Edges = append(d.Edges, edge("orphan", "orphan_end"))
			},
			wants: []compiler.Problem{
				{Node: "orphan", Message: "not reachable from the trigger"},
				{Node: "orphan_end", Message: "not reachable from the trigger"},
			},
		},
		{
			name: "cycle",
			edit: func(d *compiler.Definition) {
				d.Nodes = append(d.Nodes, notifyNode("s2"))
				d.Edges[3] = edge("s", "s2")
				d.Edges = append(d.Edges, edge("s2", "s"))
			},
			wants: []compiler.Problem{
				{Node: "done", Message: "not reachable from the trigger"},
				{Node: "s", Message: "is part of a cycle: s -> s2 -> s"},
			},
		},
		{
			name:  "node pointing at itself",
			edit:  func(d *compiler.Definition) { d.Edges[3] = edge("s", "s") },
			wants: []compiler.Problem{{Node: "done", Message: "not reachable from the trigger"}, {Node: "s", Message: "is part of a cycle: s -> s"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			def := valid()
			if tt.def != nil {
				def = *tt.def
			}
			if tt.edit != nil {
				tt.edit(&def)
			}

			_, err := compiler.Compile(def, registry())

			var cerr *compiler.Error
			if !errors.As(err, &cerr) {
				t.Fatalf("err = %v, want a *compiler.Error", err)
			}
			if !reflect.DeepEqual(cerr.Problems, tt.wants) {
				t.Errorf("problems:\n got  %v\n want %v", cerr.Problems, tt.wants)
			}
		})
	}
}

func TestErrorPointsAtEachNode(t *testing.T) {
	err := &compiler.Error{Problems: []compiler.Problem{
		{Message: "workflow has no trigger"},
		{Node: "c", Message: `branch "false" is not wired`},
	}}

	want := `workflow does not compile: workflow has no trigger; node "c": branch "false" is not wired`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}
