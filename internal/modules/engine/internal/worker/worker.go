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
	Grace        time.Duration
	Retry        Retry
	CrashLimit   int
}

func DefaultOptions() Options {
	return Options{
		Concurrency:  4,
		BatchSize:    10,
		Lease:        30 * time.Second,
		PollInterval: time.Second,
		Grace:        25 * time.Second,
		Retry:        DefaultRetry(),
		CrashLimit:   5,
	}
}

const (
	releaseTimeout  = 5 * time.Second
	uncertainEffect = "uncertain effect: an earlier attempt may have run without recording its result"
)

type queue interface {
	Claim(ctx context.Context, limit int, lease time.Duration) ([]run.Job, error)
	ExtendLease(ctx context.Context, job run.Job, lease time.Duration) (bool, error)
	Release(ctx context.Context, job run.Job) (bool, error)
	Load(ctx context.Context, workspaceID, runID string) (run.Run, error)
	StartAttempt(ctx context.Context, job run.Job) error
	Commit(ctx context.Context, job run.Job, before, after kernel.RunState, cmds []kernel.Command) error
	Retry(ctx context.Context, job run.Job, delay time.Duration, lastError string) error
	Bury(ctx context.Context, job run.Job, lastError string, before, after kernel.RunState, cmds []kernel.Command) error
}

type Worker struct {
	store    queue
	graphs   *graphs
	kernel   kernel.Kernel
	registry *nodes.Registry
	opts     Options
	log      *slog.Logger
	now      func() time.Time
}

func New(store queue, v versions, registry *nodes.Registry, log *slog.Logger, opts Options) *Worker {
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

func (w *Worker) Run(sigCtx context.Context) error {
	procCtx, hardStop := context.WithCancel(context.WithoutCancel(sigCtx))
	defer hardStop()

	slots := make(chan struct{}, w.opts.Concurrency)
	freed := make(chan struct{}, 1)
	var wg sync.WaitGroup

	ticker := time.NewTicker(w.opts.PollInterval)
	defer ticker.Stop()

	for sigCtx.Err() == nil {
		limit := min(w.opts.BatchSize, cap(slots)-len(slots))
		jobs, err := w.store.Claim(procCtx, limit, w.opts.Lease)
		if err != nil {
			w.log.ErrorContext(sigCtx, "claim jobs", slog.Any("error", err))
		}
		if sigCtx.Err() != nil {
			for _, job := range jobs {
				w.release(procCtx, job)
			}
			break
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
				w.handle(procCtx, job)
			})
		}
		if limit > 0 && len(jobs) == limit {
			continue
		}
		select {
		case <-sigCtx.Done():
		case <-ticker.C:
		case <-freed:
		}
	}

	w.drain(&wg, hardStop)
	return nil
}

func (w *Worker) drain(wg *sync.WaitGroup, hardStop context.CancelFunc) {
	drained := make(chan struct{})
	go func() {
		wg.Wait()
		close(drained)
	}()

	w.log.Info("shutdown: draining in-flight jobs", slog.Duration("grace", w.opts.Grace))
	timer := time.NewTimer(w.opts.Grace)
	defer timer.Stop()
	select {
	case <-drained:
		w.log.Info("shutdown: all jobs finished")
	case <-timer.C:
		w.log.Warn("shutdown: grace period expired, interrupting jobs")
		hardStop()
		<-drained
	}
}

func (w *Worker) handle(ctx context.Context, job run.Job) {
	log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID))
	err := w.process(ctx, job)
	switch {
	case err == nil:
	case ctx.Err() != nil:
		w.release(ctx, job)
	default:
		w.logFailure(ctx, log, err)
	}
}

func (w *Worker) process(ctx context.Context, job run.Job) error {
	r, err := w.store.Load(ctx, job.WorkspaceID, job.RunID)
	if err != nil {
		return fmt.Errorf("load run: %w", err)
	}
	out, err := w.advance(ctx, job, r)
	if err != nil {
		return fmt.Errorf("advance run: %w", err)
	}
	return w.settle(ctx, job, r.State, out)
}

func (w *Worker) settle(ctx context.Context, job run.Job, before kernel.RunState, out outcome) error {
	log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID), slog.Int("attempt", job.Attempt))
	switch o := out.(type) {
	case advanced:
		if err := w.store.Commit(ctx, job, before, o.after, o.cmds); err != nil {
			return fmt.Errorf("commit step: %w", err)
		}
	case retry:
		if err := w.store.Retry(ctx, job, o.delay, o.reason); err != nil {
			return fmt.Errorf("reschedule job: %w", err)
		}
		log.InfoContext(ctx, "step failed, retrying", slog.Duration("delay", o.delay), slog.String("error", o.reason))
	case buried:
		if err := w.store.Bury(ctx, job, o.reason, before, o.after, o.cmds); err != nil {
			return fmt.Errorf("move job to the dead letter: %w", err)
		}
		log.WarnContext(ctx, "job moved to the dead letter", slog.String("error", o.reason))
	}
	return nil
}

func (w *Worker) release(ctx context.Context, job run.Job) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID))
	ok, err := w.store.Release(cleanup, job)
	switch {
	case err != nil:
		log.ErrorContext(cleanup, "release job, it returns to the queue when its lease expires", slog.Any("error", err))
	case ok:
		log.InfoContext(cleanup, "job released")
	}
}

func (w *Worker) logFailure(ctx context.Context, log *slog.Logger, err error) {
	if errors.Is(err, run.ErrLeaseLost) {
		log.WarnContext(ctx, "lease lost, result discarded", slog.Any("error", err))
		return
	}
	log.ErrorContext(ctx, "job failed, it returns to the queue when its lease expires", slog.Any("error", err))
}

func (w *Worker) advance(ctx context.Context, job run.Job, r run.Run) (outcome, error) {
	if claims := job.ClaimsWithoutResult(); claims > int64(w.opts.CrashLimit) {
		reason := crashed(job, claims)
		return buried{reason: reason, after: r.State.Abort(w.now(), reason)}, nil
	}
	g, err := w.graphs.get(ctx, r.WorkspaceID, r.VersionID)
	if errors.Is(err, errUnusableVersion) {
		return advanced{after: r.State.Abort(w.now(), err.Error())}, nil
	}
	if err != nil {
		return nil, err
	}
	if job.Starts() {
		return w.step(g, r.State, kernel.StepResult{}), nil
	}

	if !r.State.Awaits(job.NodeID) {
		return advanced{after: r.State}, nil
	}
	n, ok := g.Node(job.NodeID)
	if !ok {
		return advanced{after: r.State.Abort(w.now(), fmt.Sprintf("node %q not found", job.NodeID))}, nil
	}
	if job.Uncertain {
		log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID), slog.String("node", n.ID))
		if spec, _ := w.registry.Spec(n.Type); spec.OnUncertain == nodes.Fail {
			log.WarnContext(ctx, "uncertain effect, failing the step without running it")
			now := w.now()
			return w.step(g, r.State, failed(kernel.StepResult{NodeID: n.ID, Started: now}, now, uncertainEffect)), nil
		}
		log.InfoContext(ctx, "uncertain effect, running it again")
	}
	a, err := w.execute(ctx, job, n)
	if err != nil {
		return nil, err
	}
	if !a.transient {
		return w.step(g, r.State, a.step), nil
	}
	reason := a.step.Error.Message
	if !w.opts.Retry.exhausted(job.Attempt) {
		return retry{delay: w.opts.Retry.backoff(job.Attempt), reason: reason}, nil
	}
	a.step.Error = &kernel.StepError{Message: fmt.Sprintf("gave up after %d attempts: %s", job.Attempt, reason)}
	final := w.step(g, r.State, a.step)
	return buried{reason: reason, after: final.after, cmds: final.cmds}, nil
}

func (w *Worker) step(g kernel.Graph, state kernel.RunState, in kernel.StepResult) advanced {
	after, cmds := w.kernel.Advance(g, state, in, w.now())
	return advanced{after: after, cmds: cmds}
}

func (w *Worker) execute(ctx context.Context, job run.Job, n kernel.Node) (attempt, error) {
	step := kernel.StepResult{NodeID: n.ID, Started: w.now()}
	exec, ok := w.registry.Executor(n.Type)
	if !ok {
		return attempt{step: failed(step, w.now(), fmt.Sprintf("no executor registered for type %q", n.Type))}, nil
	}
	if err := w.store.StartAttempt(ctx, job); err != nil {
		return attempt{}, fmt.Errorf("record attempt: %w", err)
	}

	nodeCtx, cancel := context.WithCancel(ctx)
	var lost atomic.Bool
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		w.heartbeat(nodeCtx, cancel, job, &lost)
	}()

	out, err := exec.Execute(nodeCtx, nodes.Call{Config: n.Parsed, IdempotencyKey: job.IdempotencyKey(), Attempt: job.Attempt})

	cancel()
	<-hbDone

	var permanent *nodes.PermanentError
	switch {
	case lost.Load():
		return attempt{}, run.ErrLeaseLost
	case ctx.Err() != nil:
		return attempt{}, ctx.Err()
	case errors.As(err, &permanent):
		return attempt{step: failed(step, w.now(), err.Error())}, nil
	case err != nil:
		return attempt{step: failed(step, w.now(), err.Error()), transient: true}, nil
	}
	output, err := json.Marshal(out)
	if err != nil {
		return attempt{step: failed(step, w.now(), fmt.Sprintf("encode output: %v", err))}, nil
	}
	step.Status, step.Output, step.Finished = kernel.StepCompleted, output, w.now()
	return attempt{step: step}, nil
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

func crashed(job run.Job, claims int64) string {
	what := "the start of the run"
	if !job.Starts() {
		what = fmt.Sprintf("node %q", job.NodeID)
	}
	return fmt.Sprintf("%s was claimed %d times without a result; it may be crashing the worker", what, claims)
}

func failed(step kernel.StepResult, now time.Time, reason string) kernel.StepResult {
	step.Status, step.Error, step.Finished = kernel.StepFailed, &kernel.StepError{Message: reason}, now
	return step
}
