package app

import (
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
)

func nodeRegistry() *nodes.Registry {
	r := nodes.NewRegistry()
	r.Register(trigger.Spec, nil)
	r.Register(condition.Spec, condition.Predicate{})
	r.Register(end.Spec, nil)
	return r
}
