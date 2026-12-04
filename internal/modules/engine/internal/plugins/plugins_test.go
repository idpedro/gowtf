package plugins_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/plugins"
)

func TestPrepareParsesComputeNodesOnce(t *testing.T) {
	raw := kernel.Graph{
		Start: "c",
		Nodes: []kernel.Node{
			{ID: "c", Type: "condition", Kind: kernel.KindCompute, Config: json.RawMessage(`{"path":"trigger","op":"exists"}`)},
			{ID: "mail", Type: "send_mail", Kind: kernel.KindEffect, Config: json.RawMessage(`{"template":"x"}`)},
		},
	}

	g, err := plugins.Prepare(registry(), raw)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if g.Nodes[0].Parsed == nil {
		t.Error("compute node config was not parsed")
	}
	if g.Nodes[1].Parsed != nil {
		t.Error("effect config should stay raw for the executor")
	}
	if raw.Nodes[0].Parsed != nil {
		t.Error("prepare changed the input graph")
	}
}

func TestPrepareReportsEveryBadNode(t *testing.T) {
	raw := kernel.Graph{Nodes: []kernel.Node{
		{ID: "c", Type: "condition", Kind: kernel.KindCompute, Config: json.RawMessage(`{"path":"env","op":"exists"}`)},
		{ID: "t", Type: "teleport", Kind: kernel.KindCompute},
	}}

	_, err := plugins.Prepare(registry(), raw)
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{`node "c": invalid config`, `node "t": unknown type "teleport"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
