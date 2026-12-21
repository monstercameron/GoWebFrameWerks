//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// ssrRun tracks one admitted-or-rejected SSR route render. A nil *ssrRun is
// valid and does nothing, so apps without admission, deadline or observer pay
// no allocation.
type ssrRun struct {
	app       *App
	pattern   string
	streamed  bool
	start     time.Time
	queue     time.Duration
	loader    time.Duration
	firstByte time.Duration
	outcome   SSRAdmissionOutcome
	release   func()
	cancel    context.CancelFunc
}

// beginSSRRoute applies the route deadline, waits for admission and returns the
// context loaders must use. start is when the SSR render began, so queue time
// counts against the deadline. On error the run is already finished.
// A rejection is returned as *ssrOverloadError; its shell field says the
// request may be answered with the data-free document shell.
func (a *App) beginSSRRoute(ctx context.Context, r *http.Request, pattern string, start time.Time, streamed bool) (context.Context, *ssrRun, error) {
	if a.ssrAdmission == nil && a.ssrDeadline <= 0 && a.ssrObserver == nil {
		return ctx, nil, nil
	}
	run := &ssrRun{app: a, pattern: pattern, streamed: streamed, start: start, outcome: SSRAdmitted}
	if a.ssrDeadline > 0 {
		ctx, run.cancel = context.WithDeadline(ctx, start.Add(a.ssrDeadline))
	}
	if a.ssrAdmission != nil {
		waitStart := time.Now()
		var release func()
		var err error
		if admission, ok := a.ssrAdmission.(ssrContextAdmission); ok {
			admittedCtx, acquiredRelease, acquireErr := admission.AcquireContext(ctx, pattern)
			release, err = acquiredRelease, acquireErr
			if admittedCtx != nil {
				ctx = admittedCtx
			}
		} else {
			release, err = a.ssrAdmission.Acquire(ctx, pattern)
		}
		run.queue = time.Since(waitStart)
		if err != nil {
			run.outcome = SSRRejected
			if errors.Is(ctx.Err(), context.Canceled) {
				run.outcome = SSRCancelled
			}
			shell := run.outcome == SSRRejected && a.ssrShellEligible(r, pattern)
			if shell {
				run.outcome = SSRShell
			}
			run.end()
			return ctx, nil, &ssrOverloadError{cause: err, shell: shell}
		}
		run.release = release
	}
	return ctx, run, nil
}

// ssrShellEligible reports whether a rejected request may get the data-free
// shell: the option is on, the method is a safe read and the route has not
// opted out. Guards already ran, so redirects and denials never reach here.
func (a *App) ssrShellEligible(r *http.Request, pattern string) bool {
	if a.ssrShell == nil || r == nil {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	_, skipped := a.ssrShell.skip[pattern]
	return !skipped
}

// loaded records the loader and view duration measured from since.
func (r *ssrRun) loaded(since time.Time) {
	if r != nil {
		r.loader = time.Since(since)
	}
}

// head records the moment the response head is ready to commit.
func (r *ssrRun) head() {
	if r != nil && r.firstByte == 0 {
		r.firstByte = time.Since(r.start)
	}
}

// end releases admission capacity and the deadline timer, then reports the
// event. It is safe to call once per run; capacity is released before the
// observer runs so a slow observer never holds it.
func (r *ssrRun) end() {
	if r == nil {
		return
	}
	if r.release != nil {
		r.release()
		r.release = nil
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.head()
	if obs := r.app.ssrObserver; obs != nil {
		obs(SSRAdmissionEvent{
			Pattern:   r.pattern,
			Outcome:   r.outcome,
			Streamed:  r.streamed,
			Queue:     r.queue,
			Loader:    r.loader,
			FirstByte: r.firstByte,
		})
	}
}
