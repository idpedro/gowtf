package condition

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

func resolve(run kernel.RunState, path string) (any, bool, error) {
	segs := strings.Split(path, ".")
	switch segs[0] {
	case "trigger":
		return dig(run.Trigger, segs[1:])
	case "steps":
		return resolveStep(run, path, segs[1:])
	default:
		return nil, false, fmt.Errorf("path %q must start with trigger or steps", path)
	}
}

func resolveStep(run kernel.RunState, path string, segs []string) (any, bool, error) {
	if len(segs) < 2 || (segs[1] != "status" && segs[1] != "output") {
		return nil, false, fmt.Errorf("path %q must be steps.<node_id>.status or steps.<node_id>.output[...]", path)
	}
	step, ok := run.Steps[segs[0]]
	if !ok {
		return nil, false, nil
	}
	if segs[1] == "status" {
		return string(step.Status), len(segs) == 2, nil
	}
	return dig(step.Output, segs[2:])
}

func dig(raw json.RawMessage, segs []string) (any, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	var cur any
	if err := json.Unmarshal(raw, &cur); err != nil {
		return nil, false, fmt.Errorf("decode document: %w", err)
	}
	for _, s := range segs {
		next, ok := child(cur, s)
		if !ok {
			return nil, false, nil
		}
		cur = next
	}
	return cur, true, nil
}

func child(v any, key string) (any, bool) {
	switch t := v.(type) {
	case map[string]any:
		c, ok := t[key]
		return c, ok
	case []any:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(t) {
			return nil, false
		}
		return t[i], true
	default:
		return nil, false
	}
}
