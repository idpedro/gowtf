package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/idpedro/gowtf/internal/app"
	"github.com/idpedro/gowtf/internal/platform/config"
	"github.com/idpedro/gowtf/internal/platform/logx"
)

const usage = "usage: gowtf <api|worker|migrate>"

func main() {
	os.Exit(run())
}

func run() int {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	role := os.Args[1]

	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	log := logx.New(os.Stderr, string(cfg.LogFormat), cfg.LogLevel).With(slog.String("role", role))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, role, cfg, log); err != nil {
		if errors.Is(err, app.ErrUnknownRole) {
			fmt.Fprintln(os.Stderr, usage)
			return 2
		}
		log.Error("exited with error", slog.Any("error", err))
		return 1
	}
	log.Info("stopped")
	return 0
}
