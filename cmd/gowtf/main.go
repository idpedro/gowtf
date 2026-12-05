package main

import (
	"context"
	"errors"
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

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	role := args[0]

	cfg, err := config.FromEnv()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	log := logx.New(stderr, string(cfg.LogFormat), cfg.LogLevel).With(slog.String("role", role))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, role, args[1:], cfg, log, stdout); err != nil {
		if errors.Is(err, app.ErrUnknownRole) || errors.Is(err, app.ErrUsage) {
			_, _ = fmt.Fprintf(stderr, "%v\n%s\n", err, usage)
			return 2
		}
		log.Error("exited with error", slog.Any("error", err))
		return 1
	}
	log.Info("stopped")
	return 0
}
