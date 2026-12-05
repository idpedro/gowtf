package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/idpedro/gowtf/internal/app"
	"github.com/idpedro/gowtf/internal/platform/config"
	"github.com/idpedro/gowtf/internal/platform/logx"
)

const usage = `usage: gowtf <api|worker|migrate>
       gowtf redrive --workspace <workspace-id> <run-id>`

type runner func(ctx context.Context, c app.Command, cfg config.Config, log *slog.Logger, out io.Writer) error

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, app.Run))
}

func run(args []string, stdout, stderr io.Writer, exec runner) int {
	c, err := app.Parse(args)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n%s\n", err, usage)
		return 2
	}

	cfg, err := config.FromEnv()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	log := logx.New(stderr, string(cfg.LogFormat), cfg.LogLevel).With(slog.String("role", c.Role()))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := exec(ctx, c, cfg, log, stdout); err != nil {
		log.Error("exited with error", slog.Any("error", err))
		return 1
	}
	if c.RunsUntilStopped() {
		log.Info("stopped")
	}
	return 0
}
