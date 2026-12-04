package end_test

import (
	"encoding/json"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes/end"
)

func TestParseConfig(t *testing.T) {
	for _, raw := range []string{``, `null`, `{}`, ` {} `} {
		if _, err := end.Spec.ParseConfig(json.RawMessage(raw)); err != nil {
			t.Errorf("config %q: unexpected error %v", raw, err)
		}
	}
	if _, err := end.Spec.ParseConfig(json.RawMessage(`{"x":1}`)); err == nil {
		t.Error("want an error for an end node with config")
	}
}
