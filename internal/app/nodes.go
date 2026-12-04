package app

import (
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
)

func nodeRegistry() *nodes.Registry {
	r := nodes.NewRegistry()
	r.RegisterTrigger(trigger.Spec)
	r.RegisterCompute(condition.Spec, condition.Predicate{})
	r.RegisterEnd(end.Spec)
	return r
}
