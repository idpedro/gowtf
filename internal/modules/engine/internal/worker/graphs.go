package worker

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/plugins"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/workflows"
)

var errUnusableVersion = errors.New("workflow version cannot run")

type versions interface {
	Version(ctx context.Context, workspaceID, id string) (workflows.CompiledVersion, error)
}

type graphs struct {
	versions versions
	registry *nodes.Registry

	mu    sync.Mutex
	cache map[string]kernel.Graph
}

func newGraphs(v versions, r *nodes.Registry) *graphs {
	return &graphs{versions: v, registry: r, cache: map[string]kernel.Graph{}}
}

func (g *graphs) get(ctx context.Context, workspaceID, versionID string) (kernel.Graph, error) {
	key := workspaceID + "/" + versionID
	g.mu.Lock()
	cached, ok := g.cache[key]
	g.mu.Unlock()
	if ok {
		return cached, nil
	}

	v, err := g.versions.Version(ctx, workspaceID, versionID)
	if errors.Is(err, workflows.ErrVersionNotFound) {
		return kernel.Graph{}, fmt.Errorf("%w: version %s not found", errUnusableVersion, versionID)
	}
	if err != nil {
		return kernel.Graph{}, fmt.Errorf("load version %s: %w", versionID, err)
	}
	graph, err := plugins.Prepare(g.registry, toGraph(v))
	if err != nil {
		return kernel.Graph{}, fmt.Errorf("%w: version %s: %w", errUnusableVersion, versionID, err)
	}

	g.mu.Lock()
	g.cache[key] = graph
	g.mu.Unlock()
	return graph, nil
}

func toGraph(v workflows.CompiledVersion) kernel.Graph {
	g := kernel.Graph{
		Start: v.Start,
		Nodes: make([]kernel.Node, len(v.Nodes)),
		Edges: make([]kernel.Edge, len(v.Edges)),
	}
	for i, n := range v.Nodes {
		g.Nodes[i] = kernel.Node{ID: n.ID, Type: n.Type, Kind: kernel.Kind(n.Kind), Config: n.Config}
	}
	for i, e := range v.Edges {
		g.Edges[i] = kernel.Edge{From: e.From, To: e.To, Branch: kernel.Branch(e.Branch)}
	}
	return g
}
