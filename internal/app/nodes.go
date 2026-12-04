package app

import (
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	httpnode "github.com/idpedro/gowtf/internal/modules/nodes/http"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
	"github.com/idpedro/gowtf/internal/platform/config"
)

func nodeRegistry(cfg config.Config) *nodes.Registry {
	r := nodes.NewRegistry()
	r.RegisterTrigger(trigger.Spec)
	r.RegisterCompute(condition.Spec, condition.Predicate{})
	r.RegisterEffect(httpnode.Spec, httpnode.NewExecutor(httpnode.Options{AllowPrivateNetworks: cfg.HTTPAllowPrivateNetworks}))
	r.RegisterEnd(end.Spec)
	return r
}
