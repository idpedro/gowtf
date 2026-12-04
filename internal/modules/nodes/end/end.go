package end

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

const Type = "end"

var Spec = nodes.Spec{
	Type:        Type,
	Kind:        nodes.KindEnd,
	ParseConfig: parse,
}

func parse(raw json.RawMessage) (any, error) {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", "{}":
		return nil, nil
	default:
		return nil, fmt.Errorf("end takes no config")
	}
}
