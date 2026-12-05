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
	UncertainEffect = "uncertain effect: the step may have had its effect, and its result is unknown"
	ResultRejected  = "the database rejected the step result"
)

type queue interface {
	Claim(ctx context.Context, limit int, lease time.Duration, now time.Time) ([]run.Job, error)
	ExtendLease(ctx context.Context, job run.Job, lease time.Duration) (bool, error)
	Release(ctx context.Context, job run.Job, delay time.Duration) (bool, error)
	Load(ctx context.Context, workspaceID, runID string) (run.Run, error)
	StartAttempt(ctx context.Context, job run.Job, started time.Time) error
	Commit(ctx context.Context, job run.Job, before, after kernel.RunState, cmds []kernel.Command) error
	Retry(ctx context.Context, job run.Job, delay time.Duration, lastError string, failedAt time.Time) error
	Bury(ctx context.Context, job run.Job, lastError string, before, after kernel.RunState, cmds []kernel.Command) error
	BuryUncertain(ctx context.Context, job run.Job, lastError, cause string, before, after kernel.RunState, cmds []kernel.Command) error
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
		jobs, err := w.store.Claim(procCtx, limit, w.opts.Lease, w.now())
		if err != nil {
			w.log.ErrorContext(sigCtx, "claim jobs", slog.Any("error", err))
		}
		if sigCtx.Err() != nil {
			for _, job := range jobs {
				w.release(procCtx, job, 0)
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
		w.release(ctx, job, 0)
	case errors.Is(err, run.ErrLeaseLost):
		log.WarnContext(ctx, "lease lost, result discarded", slog.Any("error", err))
	default:
		log.ErrorContext(ctx, "job failed, returning it to the queue", slog.Any("error", err))
		w.release(ctx, job, w.opts.PollInterval)
	}
}

func (w *Worker) process(ctx context.Context, job run.Job) error {
	r, err := w.store.Load(ctx, job.WorkspaceID, job.RunID)
	if err != nil {
		return fmt.Errorf("load run: %w", err)
	}
	g, err := w.graphs.get(ctx, r.WorkspaceID, r.VersionID)
	if errors.Is(err, errUnusableVersion) {
		return w.settle(ctx, job, r.State, advanced{after: r.State.Abort(w.now(), err.Error())})
	}
	if err != nil {
		return err
	}
	out, err := w.advance(ctx, job, g, r.State)
	if err != nil {
		return fmt.Errorf("advance run: %w", err)
	}
	err = w.settle(ctx, job, r.State, out)
	var rejected *run.RejectedError
	if !errors.As(err, &rejected) {
		return err
	}
	failure, ok := w.rejectResult(g, job, r.State, out, rejected)
	if !ok {
		return err
	}
	w.log.WarnContext(ctx, "the database rejected the step result, failing the step",
		slog.String("job", job.ID), slog.String("run", job.RunID), slog.Any("error", rejected.Err))
	return w.settle(ctx, job, r.State, failure)
}

func (w *Worker) rejectResult(g kernel.Graph, job run.Job, before kernel.RunState, out outcome, rejected *run.RejectedError) (outcome, bool) {
	step, ok := attemptedStep(job, before, out)
	if !ok {
		return nil, false
	}
	reason := fmt.Sprintf("%s: %v", ResultRejected, rejected.Err)
	return w.step(g, before, failed(kernel.StepResult{NodeID: job.NodeID, Started: step.Started}, w.now(), reason)), true
}

func attemptedStep(job run.Job, before kernel.RunState, out outcome) (kernel.StepResult, bool) {
	var after kernel.RunState
	switch o := out.(type) {
	case retry:
		return o.step, true
	case advanced:
		after = o.after
	case buried:
		after = o.after
	case buriedUncertain:
		after = o.after
	}
	step, added := after.Steps[job.NodeID]
	if _, seen := before.Steps[job.NodeID]; job.Starts() || !added || seen {
		return kernel.StepResult{}, false
	}
	return step, true
}

func (w *Worker) settle(ctx context.Context, job run.Job, before kernel.RunState, out outcome) error {
	log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID), slog.Int("attempt", job.Attempt))
	switch o := out.(type) {
	case advanced:
		if err := w.store.Commit(ctx, job, before, o.after, o.cmds); err != nil {
			return fmt.Errorf("commit step: %w", err)
		}
	case retry:
		reason := o.step.Error.Message
		if err := w.store.Retry(ctx, job, o.delay, reason, o.step.Finished); err != nil {
			return fmt.Errorf("reschedule job: %w", err)
		}
		log.InfoContext(ctx, "step failed, retrying", slog.Duration("delay", o.delay), slog.String("error", reason))
	case buried:
		if err := w.store.Bury(ctx, job, o.reason, before, o.after, o.cmds); err != nil {
			return fmt.Errorf("move job to the dead letter: %w", err)
		}
		log.WarnContext(ctx, "job moved to the dead letter", slog.String("error", o.reason))
	case buriedUncertain:
		if err := w.store.BuryUncertain(ctx, job, UncertainEffect, o.cause, before, o.after, o.cmds); err != nil {
			return fmt.Errorf("move job to the dead letter: %w", err)
		}
		log.WarnContext(ctx, "uncertain effect, job moved to the dead letter", slog.String("cause", o.cause))
	}
	return nil
}

func (w *Worker) release(ctx context.Context, job run.Job, delay time.Duration) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID))
	ok, err := w.store.Release(cleanup, job, delay)
	switch {
	case err != nil:
		log.ErrorContext(cleanup, "release job, it returns to the queue when its lease expires", slog.Any("error", err))
	case ok:
		log.InfoContext(cleanup, "job released", slog.Duration("delay", delay))
	}
}

func (w *Worker) advance(ctx context.Context, job run.Job, g kernel.Graph, state kernel.RunState) (outcome, error) {
	claims := job.ClaimsWithoutResult()
	crashing := claims > int64(w.opts.CrashLimit)
	if job.Starts() {
		if crashing {
			reason := CrashReason(job, claims)
			return buried{reason: reason, after: state.Abort(w.now(), reason)}, nil
		}
		return w.step(g, state, kernel.StepResult{}), nil
	}

	if !state.Awaits(job.NodeID) {
		return advanced{after: state}, nil
	}
	n, ok := g.Node(job.NodeID)
	if !ok {
		return advanced{after: state.Abort(w.now(), fmt.Sprintf("node %q not found", job.NodeID))}, nil
	}
	if crashing {
		reason := CrashReason(job, claims)
		now := w.now()
		final := w.step(g, state, failed(kernel.StepResult{NodeID: n.ID, Started: now}, now, reason))
		return buried{reason: reason, after: final.after, cmds: final.cmds}, nil
	}
	if job.Uncertain {
		if out, stop := w.uncertain(ctx, job, g, state, n); stop {
			return out, nil
		}
	}
	a, err := w.execute(ctx, job, n)
	if err != nil {
		return nil, err
	}
	switch a.kind {
	case succeeded, permanent:
		return w.step(g, state, a.step), nil
	case uncertain:
		if !w.resends(n) {
			return w.buryUncertain(g, state, a.step, a.step.Finished, a.step.Error.Message), nil
		}
	}
	reason := a.step.Error.Message
	if !w.opts.Retry.exhausted(job.Attempt) {
		return retry{delay: w.opts.Retry.backoff(job.Attempt), step: a.step}, nil
	}
	a.step.Error = &kernel.StepError{Message: fmt.Sprintf("gave up after %d attempts: %s", job.Attempt, reason)}
	final := w.step(g, state, a.step)
	return buried{reason: reason, after: final.after, cmds: final.cmds}, nil
}

func (w *Worker) uncertain(ctx context.Context, job run.Job, g kernel.Graph, state kernel.RunState, n kernel.Node) (outcome, bool) {
	log := w.log.With(slog.String("job", job.ID), slog.String("run", job.RunID), slog.String("node", n.ID))
	now := w.now()
	spec, ok := w.registry.Spec(n.Type)
	if !ok {
		return w.step(g, state, failed(kernel.StepResult{NodeID: n.ID, Started: now}, now, fmt.Sprintf("no spec registered for type %q", n.Type))), true
	}
	if spec.OnUncertain == nodes.Fail {
		log.WarnContext(ctx, "uncertain effect, failing the step without running it")
		return w.buryUncertain(g, state, kernel.StepResult{NodeID: n.ID, Started: now}, now, ""), true
	}
	log.InfoContext(ctx, "uncertain effect, running it again")
	return nil, false
}

func (w *Worker) buryUncertain(g kernel.Graph, state kernel.RunState, step kernel.StepResult, finished time.Time, cause string) buriedUncertain {
	final := w.step(g, state, failed(step, finished, UncertainEffect))
	return buriedUncertain{cause: cause, after: final.after, cmds: final.cmds}
}

func (w *Worker) resends(n kernel.Node) bool {
	spec, ok := w.registry.Spec(n.Type)
	return ok && spec.OnUncertain == nodes.Resend
}

func (w *Worker) step(g kernel.Graph, state kernel.RunState, in kernel.StepResult) advanced {
	after, cmds := w.kernel.Advance(g, state, in, w.now())
	return advanced{after: after, cmds: cmds}
}

func (w *Worker) execute(ctx context.Context, job run.Job, n kernel.Node) (attempt, error) {
	step := kernel.StepResult{NodeID: n.ID, Started: w.now()}
	exec, ok := w.registry.Executor(n.Type)
	if !ok {
		return attempt{step: failed(step, w.now(), fmt.Sprintf("no executor registered for type %q", n.Type)), kind: permanent}, nil
	}
	if err := w.store.StartAttempt(ctx, job, step.Started); err != nil {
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

	switch {
	case lost.Load():
		return attempt{}, run.ErrLeaseLost
	case ctx.Err() != nil:
		return attempt{}, ctx.Err()
	case err != nil:
		return attempt{step: failed(step, w.now(), err.Error()), kind: classify(err)}, nil
	}
	output, err := json.Marshal(out)
	if err != nil {
		return attempt{step: failed(step, w.now(), fmt.Sprintf("encode output: %v", err)), kind: permanent}, nil
	}
	step.Status, step.Output, step.Finished = kernel.StepCompleted, output, w.now()
	return attempt{step: step, kind: succeeded}, nil
}

// classify reads the executor's error. An error marked both uncertain and permanent is uncertain:
// permanent claims the effect did not happen, and the uncertain mark says nobody knows.
func classify(err error) attemptKind {
	var (
		u *nodes.UncertainError
		p *nodes.PermanentError
	)
	switch {
	case errors.As(err, &u):
		return uncertain
	case errors.As(err, &p):
		return permanent
	}
	return transient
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

func CrashReason(job run.Job, claims int64) string {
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
