package app

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/idpedro/gowtf/internal/modules/engine"
	"github.com/idpedro/gowtf/internal/platform/config"
	"github.com/idpedro/gowtf/internal/platform/database"
	"github.com/idpedro/gowtf/internal/platform/logx"
)

type redriver interface {
	Redrive(ctx context.Context, workspaceID, runID string) (string, error)
}

type redriveArgs struct {
	workspaceID string
	runID       string
}

func parseRedrive(args []string) (redriveArgs, error) {
	fs := flag.NewFlagSet("redrive", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	workspace := fs.String("workspace", "", "workspace of the run")
	var runIDs []string
	for {
		if err := fs.Parse(args); err != nil {
			return redriveArgs{}, fmt.Errorf("%w: redrive: %w", ErrUsage, err)
		}
		if fs.NArg() == 0 {
			break
		}
		runIDs = append(runIDs, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if *workspace == "" || len(runIDs) != 1 {
		return redriveArgs{}, fmt.Errorf("%w: redrive needs --workspace and one run id", ErrUsage)
	}
	return redriveArgs{workspaceID: *workspace, runID: runIDs[0]}, nil
}

func runRedrive(ctx context.Context, cfg config.Config, log *slog.Logger, a redriveArgs, out io.Writer) error {
	pool, err := database.Open(ctx, database.Options{URL: cfg.DatabaseURL, Schema: engine.Schema, MaxConns: 1})
	if err != nil {
		return err
	}
	defer pool.Close()
	return redrive(ctx, engine.NewOperator(engine.OperatorDeps{DB: pool, Logger: logx.ForModule(log, engine.Schema)}), a, out)
}

func redrive(ctx context.Context, r redriver, a redriveArgs, out io.Writer) error {
	node, err := r.Redrive(ctx, a.workspaceID, a.runID)
	if err != nil {
		return fmt.Errorf("redrive run %s: %w", a.runID, err)
	}
	_, err = fmt.Fprintf(out, "run %s reopened at node %q; a worker runs the step again\n", a.runID, node)
	return err
}
