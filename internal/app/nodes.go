package app

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	httpnode "github.com/idpedro/gowtf/internal/modules/nodes/http"
	"github.com/idpedro/gowtf/internal/modules/nodes/sendmail"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
	"github.com/idpedro/gowtf/internal/platform/config"
)

func nodeRegistry(cfg config.Config) *nodes.Registry {
	hostname, _ := os.Hostname()
	r := nodes.NewRegistry()
	r.RegisterTrigger(trigger.Spec)
	r.RegisterCompute(condition.Spec, condition.Predicate{})
	r.RegisterEffect(httpnode.Spec, httpnode.NewExecutor(httpnode.Options{AllowPrivateNetworks: cfg.NodesHTTPAllowPrivateNetworks}))
	r.RegisterEffect(sendmail.Spec, sendmail.NewExecutor(sendmail.Options{Addr: cfg.NodesSMTPAddr, Hostname: hostname, Now: time.Now}))
	r.RegisterEnd(end.Spec)
	return r
}

func warnUnsafeNodeSettings(ctx context.Context, cfg config.Config, log *slog.Logger) {
	if cfg.NodesHTTPAllowPrivateNetworks {
		log.WarnContext(ctx, "NODES_HTTP_ALLOW_PRIVATE_NETWORKS is on: http nodes can reach loopback, private and link-local addresses; use it only in development")
	}
}
