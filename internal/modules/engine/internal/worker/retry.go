package worker

import (
	"math/rand/v2"
	"time"
)

type Retry struct {
	MaxAttempts int
	Base        time.Duration
	Cap         time.Duration
	Draw        func(ceiling time.Duration) time.Duration
}

func DefaultRetry() Retry {
	return Retry{MaxAttempts: 5, Base: time.Second, Cap: 5 * time.Minute, Draw: fullJitter}
}

func (r Retry) exhausted(attempt int) bool {
	return attempt >= r.MaxAttempts
}

func (r Retry) backoff(attempt int) time.Duration {
	ceiling := r.Cap
	if shift := attempt - 1; shift < 63 && r.Base <= r.Cap>>shift {
		ceiling = r.Base << shift
	}
	return r.Draw(ceiling)
}

func fullJitter(ceiling time.Duration) time.Duration {
	return rand.N(ceiling + 1) //nolint:gosec // jitter spreads retries; it needs no cryptographic randomness
}
