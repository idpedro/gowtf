package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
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
	store    *run.Store
	graphs   *graphs
	kernel   kernel.Kernel
	registry *nodes.Registry
	opts     Options
	log      *slog.Logger
	now      func() time.Time
}

func New(store *run.Store, v versions, registry *nodes.Registry, log *slog.Logger, opts Options) *Worker {
	return &Worker{
		store:    store,
		graphs:   newGraphs(v, registry),
		registry: registry,
		kernel:   plugins.Kernel(registry),
		opts:     opts,
		log:      log,
		now:      time.Now,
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
		w.logFailure(ctx, log, "advance run", err)
		return
	}
	if err := w.store.Commit(ctx, job, r.State, after, cmds); err != nil {
		w.logFailure(ctx, log, "commit step", err)
	}
}

func (w *Worker) logFailure(ctx context.Context, log *slog.Logger, msg string, err error) {
	if errors.Is(err, run.ErrLeaseLost) {
		log.WarnContext(ctx, "lease lost, result discarded", slog.String("during", msg))
		return
	}
	log.ErrorContext(ctx, msg, slog.Any("error", err))
}

func (w *Worker) advance(ctx context.Context, job run.Job, r run.Run) (kernel.RunState, []kernel.Command, error) {
	g, err := w.graphs.get(ctx, r.WorkspaceID, r.VersionID)
	if errors.Is(err, errUnusableVersion) {
		return r.State.Abort(w.now(), err.Error()), nil, nil
	}
	if err != nil {
		return kernel.RunState{}, nil, err
	}
	if job.Starts() {
		after, cmds := w.kernel.Advance(g, r.State, kernel.StepResult{}, w.now())
		return after, cmds, nil
	}

	if !r.State.Awaits(job.NodeID) {
		return r.State, nil, nil
	}
	n, ok := g.Node(job.NodeID)
	if !ok {
		return r.State.Abort(w.now(), fmt.Sprintf("node %q not found", job.NodeID)), nil, nil
	}
	step, err := w.execute(ctx, job, n)
	if err != nil {
		return kernel.RunState{}, nil, err
	}
	after, cmds := w.kernel.Advance(g, r.State, step, w.now())
	return after, cmds, nil
}

func (w *Worker) execute(ctx context.Context, job run.Job, n kernel.Node) (kernel.StepResult, error) {
	step := kernel.StepResult{NodeID: n.ID, Started: w.now()}
	exec, ok := w.registry.Executor(n.Type)
	if !ok {
		return failed(step, w.now(), fmt.Sprintf("no executor registered for type %q", n.Type)), nil
	}

	nodeCtx, cancel := context.WithCancel(ctx)
	var lost atomic.Bool
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		w.heartbeat(nodeCtx, cancel, job, &lost)
	}()

	out, err := exec.Execute(nodeCtx, n.Parsed, nil)

	cancel()
	<-hbDone

	switch {
	case lost.Load():
		return kernel.StepResult{}, run.ErrLeaseLost
	case ctx.Err() != nil:
		return kernel.StepResult{}, ctx.Err()
	case err != nil:
		return failed(step, w.now(), err.Error()), nil
	}
	output, err := json.Marshal(out)
	if err != nil {
		return failed(step, w.now(), fmt.Sprintf("encode output: %v", err)), nil
	}
	step.Status, step.Output, step.Finished = kernel.StepCompleted, output, w.now()
	return step, nil
}

func (w *Worker) heartbeat(ctx context.Context, cancel context.CancelFunc, job run.Job, lost *atomic.Bool) {
	ticker := time.NewTicker(w.opts.Lease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		ok, err := w.store.ExtendLease(ctx, job, w.opts.Lease)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			w.log.WarnContext(ctx, "heartbeat failed, retrying on the next tick", slog.String("job", job.ID), slog.Any("error", err))
		case !ok:
			lost.Store(true)
			cancel()
			return
		}
	}
}

func failed(step kernel.StepResult, now time.Time, reason string) kernel.StepResult {
	step.Status, step.Error, step.Finished = kernel.StepFailed, &kernel.StepError{Message: reason}, now
	return step
}
