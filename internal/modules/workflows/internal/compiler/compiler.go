package compiler

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

type Definition struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

type Node struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Config json.RawMessage `json:"config,omitempty"`
}

type Edge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Branch string `json:"branch,omitempty"`
}

type Compiled struct {
	Trigger CompiledNode   `json:"trigger"`
	Start   string         `json:"start"`
	Nodes   []CompiledNode `json:"nodes"`
	Edges   []Edge         `json:"edges"`
}

type CompiledNode struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Kind   nodes.Kind      `json:"kind"`
	Config json.RawMessage `json:"config,omitempty"`
	Parsed any             `json:"-"`
}

type Problem struct {
	Node    string
	Message string
}

func (p Problem) String() string {
	if p.Node == "" {
		return p.Message
	}
	return fmt.Sprintf("node %q: %s", p.Node, p.Message)
}

type Error struct {
	Problems []Problem
}

func (e *Error) Error() string {
	lines := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		lines[i] = p.String()
	}
	return "workflow does not compile: " + strings.Join(lines, "; ")
}

type specs interface {
	Spec(typ string) (nodes.Spec, bool)
}

func Compile(def Definition, registry specs) (Compiled, error) {
	c := compilation{def: def, registry: registry, byID: map[string]CompiledNode{}, specs: map[string]nodes.Spec{}}
	c.parseNodes()
	c.checkTrigger()
	c.checkEdges()
	if trigger, ok := c.trigger(); ok {
		c.checkReachable(trigger)
	}
	c.checkAcyclic()

	if len(c.problems) > 0 {
		return Compiled{}, &Error{Problems: c.problems}
	}
	return c.result(), nil
}

type compilation struct {
	def      Definition
	registry specs
	byID     map[string]CompiledNode
	specs    map[string]nodes.Spec
	order    []string
	triggers []string
	problems []Problem
}

func (c *compilation) fail(node, format string, args ...any) {
	c.problems = append(c.problems, Problem{Node: node, Message: fmt.Sprintf(format, args...)})
}

func (c *compilation) parseNodes() {
	for i, n := range c.def.Nodes {
		if n.ID == "" {
			c.fail("", "node #%d has no id", i)
			continue
		}
		if _, dup := c.byID[n.ID]; dup {
			c.fail(n.ID, "id is used by more than one node")
			continue
		}
		cn := CompiledNode{ID: n.ID, Type: n.Type, Config: n.Config}
		if spec, ok := c.registry.Spec(n.Type); ok {
			c.specs[n.ID] = spec
			cn.Kind = spec.Kind
			parsed, err := spec.ParseConfig(n.Config)
			if err != nil {
				c.fail(n.ID, "invalid config: %v", err)
			}
			cn.Parsed = parsed
		} else {
			c.fail(n.ID, "unknown type %q", n.Type)
		}
		c.byID[n.ID] = cn
		c.order = append(c.order, n.ID)
		if cn.Kind == nodes.KindTrigger {
			c.triggers = append(c.triggers, n.ID)
		}
	}
}

func (c *compilation) checkTrigger() {
	switch len(c.triggers) {
	case 0:
		c.fail("", "workflow has no trigger")
	case 1:
	default:
		for _, id := range c.triggers {
			c.fail(id, "workflow has %d triggers, want one", len(c.triggers))
		}
	}
}

func (c *compilation) trigger() (string, bool) {
	if len(c.triggers) != 1 {
		return "", false
	}
	return c.triggers[0], true
}

func (c *compilation) checkEdges() {
	out := map[string][]Edge{}
	for _, e := range c.def.Edges {
		_, fromOK := c.byID[e.From]
		_, toOK := c.byID[e.To]
		switch {
		case !fromOK:
			c.fail("", "edge from unknown node %q to %q", e.From, e.To)
			continue
		case !toOK:
			c.fail(e.From, "edge to unknown node %q", e.To)
			continue
		}
		if c.byID[e.To].Kind == nodes.KindTrigger {
			c.fail(e.To, "a trigger cannot have incoming edges (from %q)", e.From)
		}
		out[e.From] = append(out[e.From], e)
	}

	for _, id := range c.order {
		spec, ok := c.specs[id]
		if !ok {
			continue
		}
		switch {
		case spec.Kind == nodes.KindEnd:
			if n := len(out[id]); n > 0 {
				c.fail(id, "an end node has no outgoing edges, got %d", n)
			}
		case len(spec.Branches) > 0:
			c.checkBranches(id, spec.Branches, out[id])
		default:
			c.checkSingleEdge(id, out[id])
		}
	}
}

func (c *compilation) checkBranches(id string, branches []string, edges []Edge) {
	wired := map[string]bool{}
	for _, e := range edges {
		switch {
		case !slices.Contains(branches, e.Branch):
			c.fail(id, "edge to %q has branch %q, want one of %s", e.To, e.Branch, strings.Join(branches, ", "))
		case wired[e.Branch]:
			c.fail(id, "branch %q is wired more than once", e.Branch)
		default:
			wired[e.Branch] = true
		}
	}
	for _, b := range branches {
		if !wired[b] {
			c.fail(id, "branch %q is not wired", b)
		}
	}
}

func (c *compilation) checkSingleEdge(id string, edges []Edge) {
	for _, e := range edges {
		if e.Branch != "" {
			c.fail(id, "edge to %q has branch %q, but this node does not branch", e.To, e.Branch)
		}
	}
	switch len(edges) {
	case 0:
		c.fail(id, "needs an outgoing edge")
	case 1:
	default:
		c.fail(id, "has %d outgoing edges, want one", len(edges))
	}
}

func (c *compilation) successors(id string) []string {
	var next []string
	for _, e := range c.def.Edges {
		if _, ok := c.byID[e.To]; ok && e.From == id {
			next = append(next, e.To)
		}
	}
	return next
}

func (c *compilation) checkReachable(trigger string) {
	seen := map[string]bool{trigger: true}
	queue := []string{trigger}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, next := range c.successors(id) {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	for _, id := range c.order {
		if !seen[id] {
			c.fail(id, "not reachable from the trigger")
		}
	}
}

func (c *compilation) checkAcyclic() {
	const (
		unvisited = iota
		visiting
		done
	)
	state := map[string]int{}
	var path []string

	var visit func(id string)
	visit = func(id string) {
		state[id] = visiting
		path = append(path, id)
		for _, next := range c.successors(id) {
			switch state[next] {
			case visiting:
				cycle := append(slices.Clone(path[slices.Index(path, next):]), next)
				c.fail(next, "is part of a cycle: %s", strings.Join(cycle, " -> "))
			case unvisited:
				visit(next)
			}
		}
		path = path[:len(path)-1]
		state[id] = done
	}

	for _, id := range c.order {
		if state[id] == unvisited {
			visit(id)
		}
	}
}

func (c *compilation) result() Compiled {
	trigger, _ := c.trigger()
	out := Compiled{Trigger: c.byID[trigger]}
	for _, id := range c.order {
		if id != trigger {
			out.Nodes = append(out.Nodes, c.byID[id])
		}
	}
	for _, e := range c.def.Edges {
		if e.From == trigger {
			out.Start = e.To
			continue
		}
		out.Edges = append(out.Edges, e)
	}
	return out
}
