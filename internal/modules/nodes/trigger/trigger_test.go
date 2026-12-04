package trigger_test

import (
	"encoding/json"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
)

func TestParseConfig(t *testing.T) {
	got, err := trigger.Spec.ParseConfig(json.RawMessage(`{"event":"com.acme.order.paid"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != (trigger.Config{Event: "com.acme.order.paid"}) {
		t.Errorf("config = %+v", got)
	}

	for _, raw := range []string{`{not json`, `{}`, `{"event":""}`} {
		if _, err := trigger.Spec.ParseConfig(json.RawMessage(raw)); err == nil {
			t.Errorf("config %s: want an error", raw)
		}
	}
}
