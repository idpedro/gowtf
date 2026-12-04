package workflows

import (
	"context"
	"encoding/json"
	"time"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/workflows/internal/compiler"
	"github.com/idpedro/gowtf/internal/modules/workflows/internal/version"
)

var (
	ErrVersionNotFound = version.ErrNotFound
	ErrNoWorkspace     = version.ErrNoWorkspace
)

type CompileError = compiler.Error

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

type CompiledVersion struct {
	ID          string
	WorkspaceID string
	Trigger     CompiledNode
	Start       string
	Nodes       []CompiledNode
	Edges       []Edge
	CreatedAt   time.Time
}

type CompiledNode struct {
	ID     string
	Type   string
	Kind   nodes.Kind
	Config json.RawMessage
}

type Facade struct {
	versions *version.Service
}

func (f *Facade) Publish(ctx context.Context, workspaceID string, def Definition) (CompiledVersion, error) {
	v, err := f.versions.Publish(ctx, workspaceID, toCompiler(def))
	if err != nil {
		return CompiledVersion{}, err
	}
	return fromVersion(v), nil
}

func (f *Facade) Version(ctx context.Context, workspaceID, id string) (CompiledVersion, error) {
	v, err := f.versions.Get(ctx, workspaceID, id)
	if err != nil {
		return CompiledVersion{}, err
	}
	return fromVersion(v), nil
}

func toCompiler(def Definition) compiler.Definition {
	out := compiler.Definition{
		Nodes: make([]compiler.Node, len(def.Nodes)),
		Edges: make([]compiler.Edge, len(def.Edges)),
	}
	for i, n := range def.Nodes {
		out.Nodes[i] = compiler.Node(n)
	}
	for i, e := range def.Edges {
		out.Edges[i] = compiler.Edge(e)
	}
	return out
}

func fromVersion(v version.Version) CompiledVersion {
	out := CompiledVersion{
		ID:          v.ID,
		WorkspaceID: v.WorkspaceID,
		Trigger:     fromNode(v.Graph.Trigger),
		Start:       v.Graph.Start,
		Nodes:       make([]CompiledNode, len(v.Graph.Nodes)),
		Edges:       make([]Edge, len(v.Graph.Edges)),
		CreatedAt:   v.CreatedAt,
	}
	for i, n := range v.Graph.Nodes {
		out.Nodes[i] = fromNode(n)
	}
	for i, e := range v.Graph.Edges {
		out.Edges[i] = Edge(e)
	}
	return out
}

func fromNode(n compiler.CompiledNode) CompiledNode {
	return CompiledNode{ID: n.ID, Type: n.Type, Kind: n.Kind, Config: n.Config}
}
