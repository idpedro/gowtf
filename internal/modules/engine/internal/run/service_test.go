package run_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/platform/database/databasetest"
)

const (
	lease   = 30 * time.Second
	version = "00000000-0000-0000-0000-0000000000aa"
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
	jobs, err := s.Claim(t.Context(), 1, l)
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
		jobs, err := s.Claim(t.Context(), tt.limit, lease)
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
				jobs, err := s.Claim(context.Background(), 3, lease)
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

	if jobs, _ := s.Claim(t.Context(), 1, lease); len(jobs) != 0 {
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

	jobs, err := s.Claim(t.Context(), 2, lease)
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

	if err := s.Commit(t.Context(), forged, r.State, after, cmds); !errors.Is(err, run.ErrNotFound) {
		t.Fatalf("commit under the wrong workspace: err = %v, want ErrNotFound", err)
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
