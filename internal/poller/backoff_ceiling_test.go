package poller

import (
	"testing"
	"time"
)

// TestAWorkerBacksOffToFifteenMinutes checks the ceiling a worker really gets,
// written out here so that raising maxBackoff fails.
func TestAWorkerBacksOffToFifteenMinutes(t *testing.T) {
	t.Parallel()

	r := newReachability(t.Name(), time.Minute)
	t.Cleanup(r.forget)

	want := []time.Duration{1, 2, 4, 8, 15, 15, 15}
	for i, minutes := range want {
		if got := r.record(false); got != minutes*time.Minute {
			t.Errorf("delay after %d silent polls = %v, want %v", i+1, got, minutes*time.Minute)
		}
	}
}

// TestALongIntervalIsNotCutToTheCeiling checks that backing off never polls a
// device more often than it was configured to be.
func TestALongIntervalIsNotCutToTheCeiling(t *testing.T) {
	t.Parallel()

	const interval = 20 * time.Minute
	r := newReachability(t.Name(), interval)
	t.Cleanup(r.forget)

	for i := range 5 {
		if got := r.record(false); got != interval {
			t.Errorf("delay after %d silent polls = %v, want %v", i+1, got, interval)
		}
	}
}
