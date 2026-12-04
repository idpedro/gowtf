package app

import (
	"testing"

	"github.com/idpedro/gowtf/internal/platform/config"
)

func TestTheRegistryHasEveryNodeType(t *testing.T) {
	r := nodeRegistry(config.Config{})
	for _, typ := range []string{"trigger", "condition", "http", "end"} {
		if _, ok := r.Spec(typ); !ok {
			t.Errorf("type %q is not registered", typ)
		}
	}
	if _, ok := r.Executor("http"); !ok {
		t.Error("http has no executor")
	}
}
