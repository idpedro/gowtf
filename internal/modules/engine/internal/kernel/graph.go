package kernel

import "encoding/json"

type Kind string

const (
	KindCompute Kind = "compute"
	KindEffect  Kind = "effect"
	KindEnd     Kind = "end"
)

type Branch string

const (
	BranchNone  Branch = ""
	BranchTrue  Branch = "true"
	BranchFalse Branch = "false"
)

type Graph struct {
	Start string `json:"start"`
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

type Node struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Kind   Kind            `json:"kind"`
	Config json.RawMessage `json:"config,omitempty"`
	Parsed any             `json:"-"`
}

type Edge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Branch Branch `json:"branch,omitempty"`
}

func (g Graph) Node(id string) (Node, bool) {
	for _, n := range g.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

func (g Graph) next(from string, branch Branch) (string, bool) {
	for _, e := range g.Edges {
		if e.From == from && e.Branch == branch {
			return e.To, true
		}
	}
	return "", false
}
