package nodes

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type Run struct {
	Trigger json.RawMessage
	Steps   map[string]Step
}

type Step struct {
	Status string
	Output json.RawMessage
}

type Path struct {
	raw   string
	step  string
	field string
	segs  []string
}

func ParsePath(s string) (Path, error) {
	segs := strings.Split(s, ".")
	if slices.Contains(segs, "") {
		return Path{}, fmt.Errorf("nodes: path %q has an empty segment", s)
	}
	switch segs[0] {
	case "trigger":
		return Path{raw: s, segs: segs[1:]}, nil
	case "steps":
		if len(segs) < 3 || (segs[2] != "status" && segs[2] != "output") {
			return Path{}, fmt.Errorf("nodes: path %q must be steps.<node_id>.status or steps.<node_id>.output[...]", s)
		}
		if segs[2] == "status" && len(segs) > 3 {
			return Path{}, fmt.Errorf("nodes: path %q: a step status has no fields", s)
		}
		return Path{raw: s, step: segs[1], field: segs[2], segs: segs[3:]}, nil
	default:
		return Path{}, fmt.Errorf("nodes: path %q must start with trigger or steps", s)
	}
}

func (p Path) String() string { return p.raw }

func (p Path) Step() string { return p.step }

func (r Run) Lookup(p Path) (any, bool, error) {
	if p.step == "" {
		return dig(r.Trigger, p.segs)
	}
	step, ok := r.Steps[p.step]
	if !ok {
		return nil, false, nil
	}
	if p.field == "status" {
		return step.Status, true, nil
	}
	return dig(step.Output, p.segs)
}

func dig(raw json.RawMessage, segs []string) (any, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	var cur any
	if err := json.Unmarshal(raw, &cur); err != nil {
		return nil, false, fmt.Errorf("nodes: decode document: %w", err)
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
