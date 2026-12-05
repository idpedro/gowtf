package worker

import (
	"testing"
	"time"
)

func TestTheBackoffCeilingDoublesFromTheBaseUpToTheCap(t *testing.T) {
	r := DefaultRetry()
	r.Draw = func(ceiling time.Duration) time.Duration { return ceiling }
	want := map[int]time.Duration{
		1:   time.Second,
		2:   2 * time.Second,
		3:   4 * time.Second,
		8:   128 * time.Second,
		9:   256 * time.Second,
		10:  5 * time.Minute,
		11:  5 * time.Minute,
		64:  5 * time.Minute,
		500: 5 * time.Minute,
	}
	for attempt, d := range want {
		if got := r.backoff(attempt); got != d {
			t.Errorf("backoff(%d) = %s, want %s", attempt, got, d)
		}
	}
}

func TestTheJitterDrawsWithinTheCeiling(t *testing.T) {
	r := DefaultRetry()
	for attempt := 1; attempt <= 12; attempt++ {
		ceiling := min(r.Base<<(attempt-1), r.Cap)
		for range 200 {
			if d := r.backoff(attempt); d < 0 || d > ceiling {
				t.Fatalf("backoff(%d) = %s, outside [0, %s]", attempt, d, ceiling)
			}
		}
	}
}

func TestTheJitterSpreadsRetriesOfTheSameAttempt(t *testing.T) {
	r := DefaultRetry()
	seen := map[time.Duration]bool{}
	for range 50 {
		seen[r.backoff(10)] = true
	}
	if len(seen) < 10 {
		t.Errorf("50 draws gave %d distinct delays, want them spread", len(seen))
	}
}

func TestTheDefaultGivesUpOnTheFifthAttempt(t *testing.T) {
	r := DefaultRetry()
	for attempt := 1; attempt < 5; attempt++ {
		if r.exhausted(attempt) {
			t.Errorf("attempt %d exhausted, want a retry", attempt)
		}
	}
	if !r.exhausted(5) {
		t.Error("attempt 5 not exhausted, want the dead letter")
	}
}
