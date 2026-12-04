package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/plugins"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/nodes"
)

type Options struct {
	Concurrency  int
	BatchSize    int
	Lease        time.Duration
	PollInterval time.Duration
}

func DefaultOptions() Options {
	return Options{Concurrency: 4, BatchSize: 10, Lease: 30 * time.Second, PollInterval: time.Second}
}

type Worker struct {
	store  *run.Store
	graphs *graphs
	kernel kernel.Kernel
	opts   Options
	log    *slog.Logger
	now    func() time.Time
}

func New(store *run.Store, v versions, registry *nodes.Registry, log *slog.Logger, opts Options) *Worker {
	return &Worker{
		store:  store,
		graphs: newGraphs(v, registry),
		kernel: plugins.Kernel(registry),
		opts:   opts,
		log:    log,
		now:    time.Now,
	}
}

func (w *Worker) Run(ctx context.Context) error {
	slots := make(chan struct{}, w.opts.Concurrency)
	freed := make(chan struct{}, 1)
	var wg sync.WaitGroup
	defer wg.Wait()

	ticker := time.NewTicker(w.opts.PollInterval)
	defer ticker.Stop()

	for ctx.Err() == nil {
		limit := min(w.opts.BatchSize, cap(slots)-len(slots))
		jobs, err := w.store.Claim(ctx, limit, w.opts.Lease)
		if err != nil && ctx.Err() == nil {
			w.log.ErrorContext(ctx, "claim jobs", slog.Any("error", err))
		}
		for _, job := range jobs {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() {
					<-slots
					select {
					case freed <- struct{}{}:
					default:
					}
				}()
				w.handle(ctx, job)
			})
		}
		if limit > 0 && len(jobs) == limit {
			continue
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-freed:
		}
	}
	return nil
}

func (w *Worker) handle(ctx context.Context, job run.Job) {
	log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID))
	r, err := w.store.Load(ctx, job.WorkspaceID, job.RunID)
	if err != nil {
		log.ErrorContext(ctx, "load run", slog.Any("error", err))
		return
	}
	after, cmds, err := w.advance(ctx, job, r)
	if err != nil {
		log.ErrorContext(ctx, "advance run", slog.Any("error", err))
		return
	}
	err = w.store.Commit(ctx, job, r.State, after, cmds)
	switch {
	case errors.Is(err, run.ErrLeaseLost):
		log.WarnContext(ctx, "lease lost, result discarded")
	case err != nil:
		log.ErrorContext(ctx, "commit step", slog.Any("error", err))
	}
}

func (w *Worker) advance(ctx context.Context, job run.Job, r run.Run) (kernel.RunState, []kernel.Command, error) {
	now := w.now()
	g, err := w.graphs.get(ctx, r.WorkspaceID, r.VersionID)
	if errors.Is(err, errUnusableVersion) {
		return r.State.Abort(now, err.Error()), nil, nil
	}
	if err != nil {
		return kernel.RunState{}, nil, err
	}
	if !job.Starts() {
		return kernel.RunState{}, nil, fmt.Errorf("node %q: effect jobs are not handled yet", job.NodeID)
	}
	after, cmds := w.kernel.Advance(g, r.State, kernel.StepResult{}, now)
	return after, cmds, nil
}
