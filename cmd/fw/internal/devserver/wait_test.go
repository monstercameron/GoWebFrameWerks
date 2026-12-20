package devserver

import "time"

// pollUntil reports whether cond became true within d, checking every tick. The
// dev server tests wait on real sockets, files and OS watchers that a synctest
// bubble cannot drive, so they poll under a deadline instead of sleeping.
func pollUntil(d, every time.Duration, cond func() bool) bool {
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if cond() {
			return true
		}
		select {
		case <-deadline.C:
			return cond()
		case <-tick.C:
		}
	}
}

// holdsFor reports whether cond stays true for the whole window d. It checks
// every tick and returns false at the first violation, so an unwanted event is
// caught as soon as it happens. A window is the only way to assert that
// something does not happen when nothing observable marks the end of the work.
func holdsFor(d, every time.Duration, cond func() bool) bool {
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if !cond() {
			return false
		}
		select {
		case <-deadline.C:
			return cond()
		case <-tick.C:
		}
	}
}
