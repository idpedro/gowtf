package run_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/platform/database/databasetest"
)

const (
	uniqueViolation = "23505"
	lease           = 30 * time.Second
	version         = "00000000-0000-0000-0000-0000000000aa"
)

var trigger = json.RawMessage(`{"data":{"amount":150}}`)

func setup(t *testing.T) (*run.Store, *pgxpool.Pool) {
	t.Helper()
	db := databasetest.Schema(t, engine.Migrations())
	return run.NewStore(db), db
}

func start(t *testing.T, s *run.Store, workspaceID string) string {
	t.Helper()
	id, err := s.Start(t.Context(), workspaceID, version, trigger)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return id
}

func claimOne(t *testing.T, s *run.Store, l time.Duration) run.Job {
	t.Helper()
	jobs, err := s.Claim(t.Context(), 1, l, time.Now())
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("claimed %d jobs, want 1", len(jobs))
	}
	return jobs[0]
}

func count(t *testing.T, db *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func expireLeases(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	if _, err := db.Exec(context.Background(), "UPDATE jobs SET locked_until = now() - interval '1 second' WHERE status = 'running'"); err != nil {
		t.Fatal(err)
	}
}

func advanced(before kernel.RunState, now time.Time) (kernel.RunState, []kernel.Command) {
	after := before
	after.Status = kernel.RunRunning
	after.StartedAt = now
	after.Current = "notify"
	after.Steps = map[string]kernel.StepResult{
		"big": {NodeID: "big", Status: kernel.StepCompleted, Branch: kernel.BranchTrue, Started: now, Finished: now},
	}
	return after, []kernel.Command{kernel.RunAction{NodeID: "notify", Type: "notify"}}
}

func TestStartWritesAPendingRunAndItsStartJob(t *testing.T) {
	s, _ := setup(t)
	id := start(t, s, "ws-a")

	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if r.State.ID != id || r.State.Status != kernel.RunPending || r.VersionID != version || r.WorkspaceID != "ws-a" {
		t.Errorf("run = %+v", r)
	}
	var got map[string]any
	if err := json.Unmarshal(r.State.Trigger, &got); err != nil || got["data"] == nil {
		t.Errorf("trigger = %s (%v)", r.State.Trigger, err)
	}

	job := claimOne(t, s, lease)
	if job.RunID != id || !job.Starts() || job.WorkspaceID != "ws-a" || job.LeaseToken != 1 {
		t.Errorf("job = %+v", job)
	}
}

func TestStartLeavesNoRunWhenItsJobCannotBeWritten(t *testing.T) {
	s, db := setup(t)
	if _, err := db.Exec(t.Context(), "ALTER TABLE jobs ADD CONSTRAINT refuse_jobs CHECK (false) NOT VALID"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Start(t.Context(), "ws-a", version, trigger); err == nil {
		t.Fatal("start: expected an error")
	}
	if n := count(t, db, "SELECT count(*) FROM runs"); n != 0 {
		t.Errorf("runs = %d, want 0", n)
	}
}

func TestStartNeedsAWorkspace(t *testing.T) {
	s, _ := setup(t)
	if _, err := s.Start(t.Context(), "", version, trigger); !errors.Is(err, run.ErrNoWorkspace) {
		t.Errorf("err = %v, want ErrNoWorkspace", err)
	}
}

func TestClaimNeverTakesMoreThanTheLimit(t *testing.T) {
	s, _ := setup(t)
	for range 5 {
		start(t, s, "ws-a")
	}

	for _, tt := range []struct{ limit, want int }{{0, 0}, {2, 2}, {10, 3}, {10, 0}} {
		jobs, err := s.Claim(t.Context(), tt.limit, lease, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) != tt.want {
			t.Errorf("claim(%d) = %d jobs, want %d", tt.limit, len(jobs), tt.want)
		}
	}
}

func TestConcurrentClaimsNeverShareAJob(t *testing.T) {
	s, _ := setup(t)
	const runs = 60
	for range runs {
		start(t, s, "ws-a")
	}

	var (
		mu   sync.Mutex
		seen = map[string]int{}
		wg   sync.WaitGroup
	)
	for range 8 {
		wg.Go(func() {
			for {
				jobs, err := s.Claim(context.Background(), 3, lease, time.Now())
				if err != nil {
					t.Error(err)
					return
				}
				if len(jobs) == 0 {
					return
				}
				mu.Lock()
				for _, j := range jobs {
					seen[j.ID]++
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(seen) != runs {
		t.Errorf("claimed %d distinct jobs, want %d", len(seen), runs)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("job %s claimed %d times", id, n)
		}
	}
}

func TestClaimTakesBackAnExpiredLeaseWithANewToken(t *testing.T) {
	s, db := setup(t)
	start(t, s, "ws-a")
	first := claimOne(t, s, lease)

	if jobs, _ := s.Claim(t.Context(), 1, lease, time.Now()); len(jobs) != 0 {
		t.Fatalf("claimed a job whose lease is still valid: %+v", jobs)
	}
	expireLeases(t, db)

	second := claimOne(t, s, lease)
	if second.ID != first.ID || second.LeaseToken != first.LeaseToken+1 {
		t.Errorf("second claim = %+v, want job %s with token %d", second, first.ID, first.LeaseToken+1)
	}
}

func TestCommitWithAStaleTokenWritesNothing(t *testing.T) {
	s, db := setup(t)
	id := start(t, s, "ws-a")
	stale := claimOne(t, s, lease)
	expireLeases(t, db)
	current := claimOne(t, s, lease)

	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	after, cmds := advanced(r.State, time.Now())

	if err := s.Commit(t.Context(), stale, r.State, after, cmds); !errors.Is(err, run.ErrLeaseLost) {
		t.Fatalf("stale commit: err = %v, want ErrLeaseLost", err)
	}
	if n := count(t, db, "SELECT count(*) FROM step_executions"); n != 0 {
		t.Errorf("steps after stale commit = %d, want 0", n)
	}
	if n := count(t, db, "SELECT count(*) FROM jobs"); n != 1 {
		t.Errorf("jobs after stale commit = %d, want 1", n)
	}
	if got, _ := s.Load(t.Context(), "ws-a", id); got.State.Status != kernel.RunPending {
		t.Errorf("run status after stale commit = %s, want pending", got.State.Status)
	}

	if err := s.Commit(t.Context(), current, r.State, after, cmds); err != nil {
		t.Fatalf("current commit: %v", err)
	}
	got, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if got.State.Status != kernel.RunRunning || got.State.Current != "notify" || got.State.Steps["big"].Branch != kernel.BranchTrue {
		t.Errorf("run after commit = %+v", got.State)
	}
	next := claimOne(t, s, lease)
	if next.NodeID != "notify" || next.RunID != id || next.WorkspaceID != "ws-a" {
		t.Errorf("next job = %+v", next)
	}
	if err := s.Commit(t.Context(), current, r.State, after, cmds); !errors.Is(err, run.ErrLeaseLost) {
		t.Errorf("second commit of a finished job: err = %v, want ErrLeaseLost", err)
	}
}

func TestRunIsScopedToItsWorkspace(t *testing.T) {
	s, db := setup(t)
	id := start(t, s, "ws-a")
	other := start(t, s, "ws-b")

	if _, err := s.Load(t.Context(), "ws-b", id); !errors.Is(err, run.ErrNotFound) {
		t.Errorf("ws-b loading ws-a's run: err = %v, want ErrNotFound", err)
	}
	if _, err := s.Load(t.Context(), "ws-a", "not-a-uuid"); !errors.Is(err, run.ErrNotFound) {
		t.Errorf("malformed id: err = %v, want ErrNotFound", err)
	}

	jobs, err := s.Claim(t.Context(), 2, lease, time.Now())
	if err != nil || len(jobs) != 2 {
		t.Fatalf("claim: %d jobs, %v", len(jobs), err)
	}
	job := jobs[0]
	if job.RunID != id {
		job = jobs[1]
	}
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	after, cmds := advanced(r.State, time.Now())
	forged := job
	forged.WorkspaceID = "ws-b"

	if err := s.Commit(t.Context(), forged, r.State, after, cmds); !errors.Is(err, run.ErrLeaseLost) {
		t.Fatalf("commit under the wrong workspace: err = %v, want ErrLeaseLost", err)
	}
	if n := count(t, db, "SELECT count(*) FROM step_executions"); n != 0 {
		t.Errorf("steps = %d, want 0", n)
	}
	if n := count(t, db, "SELECT count(*) FROM jobs WHERE status = 'running'"); n != 2 {
		t.Errorf("running jobs = %d, want 2 (the forged commit rolled back)", n)
	}
	if got, err := s.Load(t.Context(), "ws-b", other); err != nil || got.State.Status != kernel.RunPending {
		t.Errorf("ws-b's own run: %+v, %v", got.State, err)
	}
}

type jobRow struct {
	status    string
	token     int64
	attempt   int
	released  int
	lastError *string
	waitsMs   int64
}

func jobOf(t *testing.T, db *pgxpool.Pool, id string) jobRow {
	t.Helper()
	var j jobRow
	err := db.QueryRow(context.Background(), `
		SELECT status, lease_token, attempt, released, last_error, (extract(epoch FROM run_at - now()) * 1000)::bigint
		FROM jobs WHERE id = $1`, id).Scan(&j.status, &j.token, &j.attempt, &j.released, &j.lastError, &j.waitsMs)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestRetryReturnsTheJobToTheQueueWithTheNextAttemptAfterTheDelay(t *testing.T) {
	s, db := setup(t)
	start(t, s, "ws-a")
	job := claimOne(t, s, lease)
	if job.Attempt != 1 {
		t.Fatalf("first claim attempt = %d, want 1", job.Attempt)
	}

	if err := s.Retry(t.Context(), job, time.Hour, "mailbox full", time.Now()); err != nil {
		t.Fatalf("retry: %v", err)
	}
	j := jobOf(t, db, job.ID)
	if j.status != "pending" || j.attempt != 2 || j.lastError == nil || *j.lastError != "mailbox full" {
		t.Errorf("job after retry = %+v", j)
	}
	if j.waitsMs > time.Hour.Milliseconds() || j.waitsMs < (time.Hour-5*time.Second).Milliseconds() {
		t.Errorf("job runs again in %dms, want one hour", j.waitsMs)
	}
	if jobs, _ := s.Claim(t.Context(), 1, lease, time.Now()); len(jobs) != 0 {
		t.Errorf("claimed a job before its delay: %+v", jobs)
	}

	if _, err := db.Exec(t.Context(), "UPDATE jobs SET run_at = now()"); err != nil {
		t.Fatal(err)
	}
	again := claimOne(t, s, lease)
	if again.ID != job.ID || again.Attempt != 2 {
		t.Errorf("claim after the delay = %+v, want job %s on attempt 2", again, job.ID)
	}
}

func TestReleaseAndExpiredLeasesDoNotSpendAnAttempt(t *testing.T) {
	s, db := setup(t)
	start(t, s, "ws-a")
	job := claimOne(t, s, lease)

	if ok, err := s.Release(t.Context(), job, 0); err != nil || !ok {
		t.Fatalf("release: %v, %v", ok, err)
	}
	claimOne(t, s, lease)
	expireLeases(t, db)
	job = claimOne(t, s, lease)

	if job.Attempt != 1 || job.LeaseToken != 3 {
		t.Errorf("job after a release and an expired lease = %+v, want attempt 1 on its third claim", job)
	}
}

func TestAStaleWorkerCannotRescheduleOrBuryAnotherWorkersJob(t *testing.T) {
	s, db := setup(t)
	id := start(t, s, "ws-a")
	stale := claimOne(t, s, lease)
	expireLeases(t, db)
	current := claimOne(t, s, lease)

	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	failed := r.State.Abort(time.Now(), "gave up")

	if err := s.Retry(t.Context(), stale, time.Minute, "late", time.Now()); !errors.Is(err, run.ErrLeaseLost) {
		t.Errorf("stale retry: err = %v, want ErrLeaseLost", err)
	}
	if err := s.Bury(t.Context(), stale, "late", r.State, failed, nil); !errors.Is(err, run.ErrLeaseLost) {
		t.Errorf("stale bury: err = %v, want ErrLeaseLost", err)
	}
	j := jobOf(t, db, stale.ID)
	if j.status != "running" || j.token != current.LeaseToken || j.attempt != 1 || j.lastError != nil {
		t.Errorf("job after the stale worker = %+v, want it as the current worker holds it", j)
	}
	if got, _ := s.Load(t.Context(), "ws-a", id); got.State.Status != kernel.RunPending {
		t.Errorf("run after the stale bury = %s, want pending", got.State.Status)
	}
}

func TestBuryMovesTheJobToTheDeadLetterAndCommitsTheFailedRunTogether(t *testing.T) {
	s, db := setup(t)
	id := start(t, s, "ws-a")
	job := claimOne(t, s, lease)
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	failed := r.State.Abort(time.Now(), "gave up after 5 attempts: mailbox full")

	if err := s.Bury(t.Context(), job, "mailbox full", r.State, failed, nil); err != nil {
		t.Fatalf("bury: %v", err)
	}
	j := jobOf(t, db, job.ID)
	if j.status != "dead" || j.lastError == nil || *j.lastError != "mailbox full" {
		t.Errorf("job = %+v, want dead with the last error", j)
	}
	if got, _ := s.Load(t.Context(), "ws-a", id); got.State.Status != kernel.RunFailed {
		t.Errorf("run = %+v, want failed", got.State)
	}
	if jobs, _ := s.Claim(t.Context(), 1, lease, time.Now()); len(jobs) != 0 {
		t.Errorf("claimed a dead job: %+v", jobs)
	}
}

func TestBuryLeavesTheJobAndTheRunUntouchedWhenTheFailedRunCannotBeCommitted(t *testing.T) {
	s, db := setup(t)
	id := start(t, s, "ws-a")
	job := claimOne(t, s, lease)
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	failed := r.State.Abort(time.Now(), "gave up after 5 attempts: mailbox full")
	failed.ID = "00000000-0000-0000-0000-000000000000"

	if err := s.Bury(t.Context(), job, "mailbox full", r.State, failed, nil); !errors.Is(err, run.ErrNotFound) {
		t.Fatalf("bury with a run that cannot be updated: err = %v, want ErrNotFound", err)
	}
	j := jobOf(t, db, job.ID)
	if j.status != "running" || j.token != job.LeaseToken || j.lastError != nil {
		t.Errorf("job = %+v, want it still running and without an error", j)
	}
	if got, _ := s.Load(t.Context(), "ws-a", id); got.State.Status != kernel.RunPending {
		t.Errorf("run = %s, want pending", got.State.Status)
	}
}

type attemptRow struct {
	attempt  int
	token    int64
	outcome  *string
	err      *string
	finished bool
}

func attemptsOf(t *testing.T, db *pgxpool.Pool, runID string) []attemptRow {
	t.Helper()
	rows, err := db.Query(context.Background(), `
		SELECT attempt, lease_token, outcome, error, finished_at IS NOT NULL
		FROM step_attempts WHERE run_id = $1 ORDER BY lease_token`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []attemptRow
	for rows.Next() {
		var a attemptRow
		if err := rows.Scan(&a.attempt, &a.token, &a.outcome, &a.err, &a.finished); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (a attemptRow) is(outcome string) bool {
	return a.finished && a.outcome != nil && *a.outcome == outcome
}

func effectJob(t *testing.T, s *run.Store, workspaceID string) (string, run.Job) {
	t.Helper()
	id := start(t, s, workspaceID)
	starting := claimOne(t, s, lease)
	r, err := s.Load(t.Context(), workspaceID, id)
	if err != nil {
		t.Fatal(err)
	}
	after, cmds := advanced(r.State, time.Now())
	if err := s.Commit(t.Context(), starting, r.State, after, cmds); err != nil {
		t.Fatalf("commit the start job: %v", err)
	}
	job := claimOne(t, s, lease)
	if job.NodeID != "notify" {
		t.Fatalf("claimed %+v, want the notify job", job)
	}
	return id, job
}

func withNotify(before kernel.RunState, status kernel.StepStatus, message string) kernel.RunState {
	now := time.Now()
	step := kernel.StepResult{NodeID: "notify", Status: status, Started: now, Finished: now}
	if message != "" {
		step.Error = &kernel.StepError{Message: message}
	}
	after := before
	after.Steps = maps.Clone(before.Steps)
	after.Steps["notify"] = step
	after.Current = ""
	return after
}

func TestStartAttemptRecordsAnOpenAttemptForTheCurrentClaim(t *testing.T) {
	s, db := setup(t)
	id, job := effectJob(t, s, "ws-a")

	if err := s.StartAttempt(t.Context(), job, time.Now()); err != nil {
		t.Fatalf("start attempt: %v", err)
	}
	got := attemptsOf(t, db, id)
	if len(got) != 1 || got[0].attempt != 1 || got[0].token != job.LeaseToken || got[0].finished || got[0].outcome != nil {
		t.Errorf("attempts = %+v, want one open attempt 1 with token %d", got, job.LeaseToken)
	}
}

func TestAStaleWorkerCannotStartAnAttempt(t *testing.T) {
	s, db := setup(t)
	id, stale := effectJob(t, s, "ws-a")
	expireLeases(t, db)
	claimOne(t, s, lease)

	if err := s.StartAttempt(t.Context(), stale, time.Now()); !errors.Is(err, run.ErrLeaseLost) {
		t.Errorf("stale start attempt: err = %v, want ErrLeaseLost", err)
	}
	if got := attemptsOf(t, db, id); len(got) != 0 {
		t.Errorf("attempts = %+v, want none", got)
	}
}

func TestStartAttemptWaitsForAClaimInProgressAndThenLosesTheJob(t *testing.T) {
	s, db := setup(t)
	id, job := effectJob(t, s, "ws-a")
	claiming, err := db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = claiming.Rollback(context.Background()) }()
	if _, err := claiming.Exec(t.Context(), "UPDATE jobs SET lease_token = lease_token + 1 WHERE id = $1", job.ID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- s.StartAttempt(context.Background(), job, time.Now()) }()
	select {
	case err := <-done:
		t.Fatalf("start attempt returned %v while a claim held the job", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := claiming.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := <-done; !errors.Is(err, run.ErrLeaseLost) {
		t.Errorf("start attempt after the claim: err = %v, want ErrLeaseLost", err)
	}
	if got := attemptsOf(t, db, id); len(got) != 0 {
		t.Errorf("attempts = %+v, want none", got)
	}
}

func TestClaimClosesTheOpenAttemptOfAnEarlierClaimAsUncertain(t *testing.T) {
	s, db := setup(t)
	id, first := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), first, time.Now()); err != nil {
		t.Fatal(err)
	}
	expireLeases(t, db)

	second := claimOne(t, s, lease)
	if !second.Uncertain || second.FinishedAttempts != 0 {
		t.Errorf("second claim = %+v, want uncertain with no finished attempt", second)
	}
	if got := attemptsOf(t, db, id); len(got) != 1 || !got[0].is("uncertain") {
		t.Errorf("attempts = %+v, want the first one closed as uncertain", got)
	}

	expireLeases(t, db)
	third := claimOne(t, s, lease)
	if !third.Uncertain || third.ClaimsWithoutResult() != 3 {
		t.Errorf("third claim = %+v, want still uncertain with 3 claims without a result", third)
	}
}

func TestClaimLeavesTheAttemptOfARunningJobOpen(t *testing.T) {
	s, db := setup(t)
	id, job := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), job, time.Now()); err != nil {
		t.Fatal(err)
	}
	start(t, s, "ws-a")

	if jobs, err := s.Claim(t.Context(), 10, lease, time.Now()); err != nil || len(jobs) != 1 || jobs[0].Uncertain {
		t.Fatalf("claim = %+v, %v; want only the other run's start job", jobs, err)
	}
	if got := attemptsOf(t, db, id); len(got) != 1 || got[0].finished {
		t.Errorf("attempts = %+v, want the running attempt still open", got)
	}
}

func TestClaimCountsTheAttemptsThatReachedAResult(t *testing.T) {
	s, db := setup(t)
	_, job := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), job, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(t.Context(), job, 0, "mailbox full", time.Now()); err != nil {
		t.Fatal(err)
	}
	again := claimOne(t, s, lease)
	if again.FinishedAttempts != 1 || again.Uncertain || again.ClaimsWithoutResult() != 1 {
		t.Errorf("claim after a retry = %+v, want 1 finished attempt and only itself without a result", again)
	}
	if err := s.StartAttempt(t.Context(), again, time.Now()); err != nil {
		t.Fatal(err)
	}
	expireLeases(t, db)

	third := claimOne(t, s, lease)
	if third.FinishedAttempts != 1 || !third.Uncertain || third.ClaimsWithoutResult() != 2 {
		t.Errorf("third claim = %+v, want 1 finished attempt, uncertain, 2 claims without a result", third)
	}
}

type settlement func(s *run.Store, job run.Job, before kernel.RunState) error

func commitNotify(status kernel.StepStatus, message string) settlement {
	return func(s *run.Store, job run.Job, before kernel.RunState) error {
		return s.Commit(context.Background(), job, before, withNotify(before, status, message), nil)
	}
}

func retryNotify(s *run.Store, job run.Job, _ kernel.RunState) error {
	return s.Retry(context.Background(), job, time.Minute, "mailbox full", time.Now())
}

func buryNotify(s *run.Store, job run.Job, before kernel.RunState) error {
	return s.Bury(context.Background(), job, "mailbox full", before, withNotify(before, kernel.StepFailed, "gave up"), nil)
}

func runningAttempt(t *testing.T) (*run.Store, *pgxpool.Pool, string, run.Job, kernel.RunState) {
	t.Helper()
	s, db := setup(t)
	id, job := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), job, time.Now()); err != nil {
		t.Fatal(err)
	}
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	return s, db, id, job, r.State
}

func TestEachSettlementClosesTheAttemptWithItsOutcome(t *testing.T) {
	tests := []struct {
		name    string
		settle  settlement
		outcome string
		err     string
	}{
		{name: "commit of a completed step", settle: commitNotify(kernel.StepCompleted, ""), outcome: "completed"},
		{name: "commit of a failed step", settle: commitNotify(kernel.StepFailed, "invalid address"), outcome: "failed", err: "invalid address"},
		{name: "retry", settle: retryNotify, outcome: "retry", err: "mailbox full"},
		{name: "dead letter", settle: buryNotify, outcome: "failed", err: "mailbox full"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, db, id, job, before := runningAttempt(t)

			if err := tt.settle(s, job, before); err != nil {
				t.Fatalf("settle: %v", err)
			}
			got := attemptsOf(t, db, id)
			if len(got) != 1 || !got[0].is(tt.outcome) {
				t.Fatalf("attempts = %+v, want one closed as %s", got, tt.outcome)
			}
			if tt.err == "" && got[0].err != nil || tt.err != "" && (got[0].err == nil || *got[0].err != tt.err) {
				t.Errorf("attempt error = %v, want %q", got[0].err, tt.err)
			}
		})
	}
}

func TestTheOutcomeIsWrittenInTheSameTransactionAsTheSettlement(t *testing.T) {
	tests := []struct {
		name   string
		settle settlement
	}{
		{name: "commit", settle: commitNotify(kernel.StepCompleted, "")},
		{name: "retry", settle: retryNotify},
		{name: "dead letter", settle: buryNotify},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, db, id, job, before := runningAttempt(t)
			if _, err := db.Exec(t.Context(), "ALTER TABLE step_attempts ADD CONSTRAINT refuse_outcomes CHECK (outcome IS NULL) NOT VALID"); err != nil {
				t.Fatal(err)
			}

			if err := tt.settle(s, job, before); err == nil {
				t.Fatal("settle: expected an error when the outcome cannot be written")
			}
			j := jobOf(t, db, job.ID)
			if j.status != "running" || j.attempt != 1 || j.lastError != nil {
				t.Errorf("job = %+v, want it running as before", j)
			}
			if n := count(t, db, "SELECT count(*) FROM step_executions WHERE node_id = 'notify'"); n != 0 {
				t.Errorf("notify steps = %d, want 0", n)
			}
			if got, _ := s.Load(t.Context(), "ws-a", id); got.State.Status != kernel.RunRunning {
				t.Errorf("run = %s, want running", got.State.Status)
			}
		})
	}
}

func TestTheOutcomeStaysOpenWhenTheSettlementCannotBeWritten(t *testing.T) {
	tests := []struct {
		name   string
		settle settlement
	}{
		{name: "commit", settle: commitNotify(kernel.StepCompleted, "")},
		{name: "retry", settle: retryNotify},
		{name: "dead letter", settle: buryNotify},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, db, id, job, before := runningAttempt(t)
			if _, err := db.Exec(t.Context(), "ALTER TABLE jobs ADD CONSTRAINT refuse_settlements CHECK (status = 'running') NOT VALID"); err != nil {
				t.Fatal(err)
			}

			if err := tt.settle(s, job, before); err == nil {
				t.Fatal("settle: expected an error when the job cannot be settled")
			}
			if got := attemptsOf(t, db, id); len(got) != 1 || got[0].finished || got[0].outcome != nil {
				t.Errorf("attempts = %+v, want the attempt still open", got)
			}
		})
	}
}

func TestAReleaseIsNotAClaimWithoutAResult(t *testing.T) {
	s, db := setup(t)
	start(t, s, "ws-a")
	for range 2 {
		job := claimOne(t, s, lease)
		if ok, err := s.Release(t.Context(), job, 0); err != nil || !ok {
			t.Fatalf("release: %v, %v", ok, err)
		}
	}
	claimOne(t, s, lease)
	expireLeases(t, db)

	job := claimOne(t, s, lease)
	if job.LeaseToken != 4 || job.Released != 2 || job.ClaimsWithoutResult() != 2 {
		t.Errorf("job after two releases and one expired lease = %+v with %d claims without a result, want 2: the expired claim and this one",
			job, job.ClaimsWithoutResult())
	}
}

func TestReleaseReturnsTheJobAfterTheDelay(t *testing.T) {
	s, db := setup(t)
	start(t, s, "ws-a")
	job := claimOne(t, s, lease)

	if ok, err := s.Release(t.Context(), job, time.Hour); err != nil || !ok {
		t.Fatalf("release: %v, %v", ok, err)
	}
	j := jobOf(t, db, job.ID)
	if j.status != "pending" || j.released != 1 || j.waitsMs < (time.Hour-5*time.Second).Milliseconds() {
		t.Errorf("job = %+v, want pending, released once, back in one hour", j)
	}
	if jobs, _ := s.Claim(t.Context(), 1, lease, time.Now()); len(jobs) != 0 {
		t.Errorf("claimed a released job before its delay: %+v", jobs)
	}
}

func lost(ok bool, err error) error {
	switch {
	case err != nil:
		return err
	case ok:
		return nil
	default:
		return run.ErrLeaseLost
	}
}

func TestAJobOperationUnderAnotherWorkspaceChangesNothing(t *testing.T) {
	s, db := setup(t)
	id, job := effectJob(t, s, "ws-a")
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	forged := job
	forged.WorkspaceID = "ws-b"
	ctx := context.Background()

	ops := []struct {
		name string
		run  func() error
	}{
		{"extend lease", func() error { return lost(s.ExtendLease(ctx, forged, lease)) }},
		{"release", func() error { return lost(s.Release(ctx, forged, 0)) }},
		{"start attempt", func() error { return s.StartAttempt(ctx, forged, time.Now()) }},
		{"retry", func() error { return s.Retry(ctx, forged, 0, "mailbox full", time.Now()) }},
		{"commit", func() error {
			return s.Commit(ctx, forged, r.State, withNotify(r.State, kernel.StepCompleted, ""), nil)
		}},
		{"dead letter", func() error {
			return s.Bury(ctx, forged, "mailbox full", r.State, withNotify(r.State, kernel.StepFailed, "gave up"), nil)
		}},
	}
	for _, op := range ops {
		if err := op.run(); !errors.Is(err, run.ErrLeaseLost) {
			t.Errorf("%s under ws-b: err = %v, want ErrLeaseLost", op.name, err)
		}
	}

	j := jobOf(t, db, job.ID)
	if j.status != "running" || j.token != job.LeaseToken || j.attempt != 1 || j.released != 0 || j.lastError != nil {
		t.Errorf("job = %+v, want it running as ws-a's worker holds it", j)
	}
	if got := attemptsOf(t, db, id); len(got) != 0 {
		t.Errorf("attempts = %+v, want none", got)
	}
	if n := count(t, db, "SELECT count(*) FROM step_executions WHERE node_id = 'notify'"); n != 0 {
		t.Errorf("notify steps = %d, want 0", n)
	}
}

type attemptTime struct{ started, finished time.Time }

func attemptTimesOf(t *testing.T, db *pgxpool.Pool, runID string) []attemptTime {
	t.Helper()
	rows, err := db.Query(context.Background(), `
		SELECT started_at, finished_at FROM step_attempts WHERE run_id = $1 ORDER BY lease_token`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []attemptTime
	for rows.Next() {
		var a attemptTime
		if err := rows.Scan(&a.started, &a.finished); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAttemptTimesComeFromTheCallersClock(t *testing.T) {
	s, db := setup(t)
	id, first := effectJob(t, s, "ws-a")
	at := func(seconds int) time.Time { return time.Date(2001, 2, 3, 4, 5, seconds, 0, time.UTC) }

	if err := s.StartAttempt(t.Context(), first, at(0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(t.Context(), first, 0, "mailbox full", at(1)); err != nil {
		t.Fatal(err)
	}
	second := claimOne(t, s, lease)
	if err := s.StartAttempt(t.Context(), second, at(2)); err != nil {
		t.Fatal(err)
	}
	expireLeases(t, db)
	jobs, err := s.Claim(t.Context(), 1, lease, at(3))
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %+v, %v", jobs, err)
	}
	third := jobs[0]
	if err := s.StartAttempt(t.Context(), third, at(4)); err != nil {
		t.Fatal(err)
	}
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	after := withNotify(r.State, kernel.StepCompleted, "")
	step := after.Steps["notify"]
	step.Started, step.Finished = at(4), at(5)
	after.Steps["notify"] = step
	if err := s.Commit(t.Context(), third, r.State, after, nil); err != nil {
		t.Fatal(err)
	}

	got := attemptTimesOf(t, db, id)
	want := []attemptTime{{at(0), at(1)}, {at(2), at(3)}, {at(4), at(5)}}
	if len(got) != len(want) {
		t.Fatalf("attempts = %+v, want %d", got, len(want))
	}
	for i, w := range want {
		if !got[i].started.Equal(w.started) || !got[i].finished.Equal(w.finished) {
			t.Errorf("attempt %d ran %s to %s, want %s to %s", i+1, got[i].started, got[i].finished, w.started, w.finished)
		}
	}
}

func TestAClaimClosesTheAttemptsOfEveryEarlierClaim(t *testing.T) {
	s, db := setup(t)
	id, first := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), first, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(),
		"UPDATE jobs SET lease_token = lease_token + 1, locked_until = now() - interval '1 second' WHERE id = $1", first.ID); err != nil {
		t.Fatal(err)
	}

	job := claimOne(t, s, lease)
	if !job.Uncertain || job.LeaseToken != first.LeaseToken+2 {
		t.Errorf("claim = %+v, want uncertain two claims after the attempt", job)
	}
	if got := attemptsOf(t, db, id); len(got) != 1 || !got[0].is("uncertain") {
		t.Errorf("attempts = %+v, want the attempt closed as uncertain", got)
	}
}

func TestClaimReturnsTheJobsWhenItCannotCloseTheirEarlierAttempts(t *testing.T) {
	s, db := setup(t)
	id, first := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), first, time.Now()); err != nil {
		t.Fatal(err)
	}
	expireLeases(t, db)
	if _, err := db.Exec(t.Context(), "ALTER TABLE step_attempts ADD CONSTRAINT refuse_uncertain CHECK (outcome <> 'uncertain') NOT VALID"); err != nil {
		t.Fatal(err)
	}

	if jobs, err := s.Claim(t.Context(), 1, lease, time.Now()); err == nil || len(jobs) != 0 {
		t.Fatalf("claim = %+v, %v; want an error and no job", jobs, err)
	}
	if j := jobOf(t, db, first.ID); j.status != "pending" || j.released != 1 {
		t.Errorf("job = %+v, want it released back to the queue", j)
	}
	if got := attemptsOf(t, db, id); len(got) != 1 || got[0].finished {
		t.Errorf("attempts = %+v, want the attempt still open", got)
	}

	if _, err := db.Exec(t.Context(), "ALTER TABLE step_attempts DROP CONSTRAINT refuse_uncertain"); err != nil {
		t.Fatal(err)
	}
	again := claimOne(t, s, lease)
	if !again.Uncertain || again.ClaimsWithoutResult() != 2 {
		t.Errorf("claim = %+v, want uncertain with the expired claim and itself without a result", again)
	}
}

func TestACommitTheDatabaseRejectsReturnsARejectedErrorAndWritesNothing(t *testing.T) {
	s, db, id, job, before := runningAttempt(t)
	after := withNotify(before, kernel.StepCompleted, "")
	step := after.Steps["notify"]
	step.Output = json.RawMessage(`{"text":"a\u0000b"}`)
	after.Steps["notify"] = step

	err := s.Commit(t.Context(), job, before, after, nil)
	var (
		rejected *run.RejectedError
		pgErr    *pgconn.PgError
	)
	if !errors.As(err, &rejected) || !errors.As(rejected.Err, &pgErr) || pgErr.Code != "22P05" {
		t.Fatalf("commit: err = %v, want a RejectedError with SQLSTATE 22P05", err)
	}
	if j := jobOf(t, db, job.ID); j.status != "running" {
		t.Errorf("job = %+v, want it running as before", j)
	}
	if got := attemptsOf(t, db, id); len(got) != 1 || got[0].finished {
		t.Errorf("attempts = %+v, want the attempt still open", got)
	}
	if n := count(t, db, "SELECT count(*) FROM step_executions WHERE node_id = 'notify'"); n != 0 {
		t.Errorf("notify steps = %d, want 0", n)
	}
}

func failedNotify(before kernel.RunState) kernel.RunState {
	after := withNotify(before, kernel.StepFailed, "gave up after 2 attempts: mailbox full")
	after.Status, after.Failure, after.FinishedAt = kernel.RunFailed, `node "notify" failed: gave up`, time.Now()
	return after
}

func deadNotify(t *testing.T) (*run.Store, *pgxpool.Pool, string, run.Job) {
	t.Helper()
	s, db := setup(t)
	id, job := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), job, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(t.Context(), job, 0, "mailbox full", time.Now()); err != nil {
		t.Fatal(err)
	}
	released := claimOne(t, s, lease)
	if err := s.StartAttempt(t.Context(), released, time.Now()); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Release(t.Context(), released, 0); err != nil || !ok {
		t.Fatalf("release: %v, %v", ok, err)
	}
	last := claimOne(t, s, lease)
	if !last.Uncertain || last.Attempt != 2 || last.Released != 1 {
		t.Fatalf("last claim = %+v, want an uncertain attempt 2 released once", last)
	}
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Bury(t.Context(), last, "mailbox full", r.State, failedNotify(r.State), nil); err != nil {
		t.Fatalf("bury: %v", err)
	}
	return s, db, id, last
}

func TestRedriveReopensTheRunAndReturnsTheDeadJobToTheQueueForANewSeries(t *testing.T) {
	s, db, id, buried := deadNotify(t)

	node, err := s.Redrive(t.Context(), "ws-a", id)
	if err != nil || node != "notify" {
		t.Fatalf("redrive = %q, %v; want notify", node, err)
	}
	j := jobOf(t, db, buried.ID)
	if j.status != "pending" || j.attempt != 1 || j.released != 0 || j.token != buried.LeaseToken || j.waitsMs > 0 {
		t.Errorf("job = %+v, want pending now on attempt 1, never released, with its lease token", j)
	}
	if j.lastError != nil {
		t.Errorf("job last error = %q, want none: the error belongs to the series before the redrive", *j.lastError)
	}
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if r.State.Status != kernel.RunRunning || r.State.Current != "notify" || r.State.Failure != "" || !r.State.FinishedAt.IsZero() {
		t.Errorf("run = %+v, want running on notify again, without the failure", r.State)
	}
	if _, ok := r.State.Steps["notify"]; ok {
		t.Errorf("steps = %+v, want the failed notify step out of the reopened run", r.State.Steps)
	}
	if _, ok := r.State.Steps["big"]; !ok {
		t.Errorf("steps = %+v, want the steps before notify kept", r.State.Steps)
	}

	again := claimOne(t, s, lease)
	if again.ID != buried.ID || again.Redrive != 1 || again.LeaseToken != buried.LeaseToken+1 {
		t.Errorf("claim after the redrive = %+v, want the same job, redrive 1, the next lease token", again)
	}
	if again.Uncertain || again.FinishedAttempts != 0 || again.ClaimsWithoutResult() != 1 {
		t.Errorf("claim after the redrive = %+v with %d claims without a result, want only the attempts and claims since the redrive",
			again, again.ClaimsWithoutResult())
	}
}

func TestAStepAfterARedriveIsAddedToTheHistoryAndTheRunReadsTheLatest(t *testing.T) {
	s, db, id, _ := deadNotify(t)
	if _, err := s.Redrive(t.Context(), "ws-a", id); err != nil {
		t.Fatal(err)
	}
	job := claimOne(t, s, lease)
	if err := s.StartAttempt(t.Context(), job, time.Now()); err != nil {
		t.Fatal(err)
	}
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(t.Context(), job, r.State, withNotify(r.State, kernel.StepCompleted, ""), nil); err != nil {
		t.Fatalf("commit: %v", err)
	}

	got, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if step := got.State.Steps["notify"]; step.Status != kernel.StepCompleted {
		t.Errorf("notify = %+v, want the step of the redrive", step)
	}
	const steps = "SELECT count(*) FROM step_executions WHERE run_id = $1 AND node_id = 'notify' AND status = $2 AND redrive = $3"
	if n := count(t, db, steps, id, "failed", 0); n != 1 {
		t.Errorf("failed notify steps before the redrive = %d, want 1 kept in the history", n)
	}
	if n := count(t, db, steps, id, "completed", 1); n != 1 {
		t.Errorf("completed notify steps of the redrive = %d, want 1", n)
	}
	if n := count(t, db, "SELECT count(*) FROM step_attempts WHERE run_id = $1 AND redrive = 1 AND outcome = 'completed'", id); n != 1 {
		t.Errorf("completed attempts of the redrive = %d, want 1", n)
	}
}

func TestRedriveChangesNothingWhenTheJobCannotBeReopened(t *testing.T) {
	s, db, id, buried := deadNotify(t)
	if _, err := db.Exec(t.Context(), "ALTER TABLE jobs ADD CONSTRAINT refuse_redrive CHECK (redrive = 0) NOT VALID"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Redrive(t.Context(), "ws-a", id); err == nil {
		t.Fatal("redrive: expected an error")
	}
	if j := jobOf(t, db, buried.ID); j.status != "dead" {
		t.Errorf("job = %+v, want it still dead", j)
	}
	if r, _ := s.Load(t.Context(), "ws-a", id); r.State.Status != kernel.RunFailed {
		t.Errorf("run = %+v, want it still failed", r.State)
	}
}

func TestRedriveIsScopedToTheWorkspace(t *testing.T) {
	s, db, id, buried := deadNotify(t)

	if _, err := s.Redrive(t.Context(), "ws-b", id); !errors.Is(err, run.ErrNotFound) {
		t.Errorf("redrive from another workspace: err = %v, want ErrNotFound", err)
	}
	if j := jobOf(t, db, buried.ID); j.status != "dead" {
		t.Errorf("job = %+v, want it still dead", j)
	}
}

func TestRedriveOfAFailedRunWithoutAJobInTheDeadLetterSaysSo(t *testing.T) {
	s, db := setup(t)
	id, job := effectJob(t, s, "ws-a")
	if err := s.StartAttempt(t.Context(), job, time.Now()); err != nil {
		t.Fatal(err)
	}
	r, err := s.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(t.Context(), job, r.State, failedNotify(r.State), nil); err != nil {
		t.Fatalf("commit: %v", err)
	}

	if _, err := s.Redrive(t.Context(), "ws-a", id); !errors.Is(err, run.ErrNotDead) {
		t.Errorf("redrive of a run whose job is done: err = %v, want ErrNotDead", err)
	}
	if j := jobOf(t, db, job.ID); j.status != "done" {
		t.Errorf("job = %+v, want it still done", j)
	}
	if r, _ := s.Load(t.Context(), "ws-a", id); r.State.Status != kernel.RunFailed {
		t.Errorf("run = %+v, want it still failed", r.State)
	}
}

func TestARunHasAtMostOneJobInTheDeadLetter(t *testing.T) {
	_, db, id, _ := deadNotify(t)

	_, err := db.Exec(t.Context(), "UPDATE jobs SET status = 'dead' WHERE run_id = $1 AND node_id IS NULL", id)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != uniqueViolation {
		t.Fatalf("a second dead job in the run: err = %v, want a unique violation", err)
	}
}

func TestARunHasOneJobPerNode(t *testing.T) {
	s, db := setup(t)
	id, _ := effectJob(t, s, "ws-a")
	insert := func(nodeID *string) error {
		_, err := db.Exec(t.Context(), "INSERT INTO jobs (workspace_id, run_id, node_id) VALUES ('ws-a', $1, $2)", id, nodeID)
		return err
	}
	notify, other := "notify", "audit"

	for _, tt := range []struct {
		name string
		node *string
	}{
		{"a second job for the node", &notify},
		{"a second start job", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var pgErr *pgconn.PgError
			if err := insert(tt.node); !errors.As(err, &pgErr) || pgErr.Code != uniqueViolation {
				t.Fatalf("err = %v, want a unique violation", err)
			}
		})
	}
	if err := insert(&other); err != nil {
		t.Errorf("a job for another node of the run: %v", err)
	}
	if n := count(t, db, "SELECT count(*) FROM jobs WHERE run_id = $1", id); n != 3 {
		t.Errorf("jobs of the run = %d, want the start job, notify and audit", n)
	}
}
