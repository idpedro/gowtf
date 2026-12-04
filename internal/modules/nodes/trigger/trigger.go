package trigger

import (
	"encoding/json"
	"fmt"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

const Type = "trigger"

var Spec = nodes.Spec{
	Type:        Type,
	Kind:        nodes.KindTrigger,
	ParseConfig: func(raw json.RawMessage) (any, error) { return Parse(raw) },
}

type Config struct {
	Event string `json:"event"`
}

func Parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return Config{}, fmt.Errorf("want {\"event\": \"<event type>\"}: %w", err)
	}
	if c.Event == "" {
		return Config{}, fmt.Errorf("event must name the event type that starts the run")
	}
	return c, nil
}
