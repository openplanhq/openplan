package queue

import "time"

// The clock, the timer and the random source are boundaries the package does
// not own, and Controller wires the real ones with no exported option, so the
// external tests reach them through these test-only hooks.

// SetClock makes the controller read the time from now.
func SetClock(controller *Controller, now func() time.Time) { controller.now = now }

// SetTimer makes the controller wait out an idle poll on after.
func SetTimer(controller *Controller, after func(time.Duration) <-chan time.Time) {
	controller.after = after
}

// SetRandom makes the controller draw its jitter from int63n, which must
// answer in [0, n) as math/rand's does.
func SetRandom(controller *Controller, int63n func(int64) int64) { controller.int63n = int63n }
