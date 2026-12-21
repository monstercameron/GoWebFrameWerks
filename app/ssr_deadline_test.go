//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// waitAdmission waits for wait on the (fake) clock, or for ctx, then admits.
type waitAdmission struct {
	wait time.Duration
}

func (w waitAdmission) Acquire(ctx context.Context, _ string) (func(), error) {
	select {
	case <-time.After(w.wait):
		return func() {}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type recordedEvents struct {
	mu     sync.Mutex
	events []SSRAdmissionEvent
}

func (r *recordedEvents) add(e SSRAdmissionEvent) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

func (r *recordedEvents) all() []SSRAdmissionEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SSRAdmissionEvent(nil), r.events...)
}

// timedLoaderMux has one route whose loader takes loaderTime on the fake clock
// and reports the time left on the context it received.
func timedLoaderMux(loaderTime time.Duration, left *time.Duration, hasDeadline *bool) *router.Mux {
	mux := router.New()
	mux.Handle("/slow", router.Loaded(
		func(ctx context.Context, _ *router.Context) (string, error) {
			if dl, ok := ctx.Deadline(); ok {
				*hasDeadline = true
				*left = time.Until(dl)
			}
			<-time.After(loaderTime)
			return "ok", nil
		},
		func(context.Context, *router.Context, rx.Read[string]) h.Node { return h.Div(h.T("page")) }))
	return mux
}

var ssrModes = []struct {
	name string
	mode SSRMode
}{{"buffered", SSRBuffered}, {"stream", SSRStream}}

func TestSSRDeadlineCountsQueueTime(t *testing.T) {
	tests := []struct {
		name       string
		queue      time.Duration
		deadline   time.Duration
		wantLeft   time.Duration
		wantStatus int
		wantNoDL   bool
	}{
		{name: "queue comes out of the deadline", queue: 40 * time.Millisecond, deadline: 100 * time.Millisecond, wantLeft: 60 * time.Millisecond, wantStatus: 200},
		{name: "no queue keeps whole budget", queue: 0, deadline: 100 * time.Millisecond, wantLeft: 100 * time.Millisecond, wantStatus: 200},
		{name: "deadline off adds no deadline", queue: 40 * time.Millisecond, deadline: 0, wantStatus: 200, wantNoDL: true},
		{name: "deadline expires in queue", queue: 500 * time.Millisecond, deadline: 100 * time.Millisecond, wantStatus: 503},
	}
	for _, mode := range ssrModes {
		for _, tc := range tests {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var left time.Duration
					var hasDL bool
					mux := timedLoaderMux(0, &left, &hasDL)
					opts := []Option{WithSSRAdmission(waitAdmission{wait: tc.queue})}
					if tc.deadline > 0 {
						opts = append(opts, WithSSRDeadline(tc.deadline))
					}
					hnd := New(mux, opts...).Handler(WithSSRMode(mode.mode))
					rec := httptest.NewRecorder()
					hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/slow", nil))

					if rec.Code != tc.wantStatus {
						t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
					}
					if tc.wantStatus != 200 {
						if hasDL {
							t.Error("loader ran although the deadline expired in the queue")
						}
						return
					}
					if hasDL == tc.wantNoDL {
						t.Fatalf("loader saw a deadline = %v, want %v", hasDL, !tc.wantNoDL)
					}
					if left != tc.wantLeft {
						t.Errorf("deadline left for loader = %v, want %v", left, tc.wantLeft)
					}
				})
			})
		}
	}
}

func TestSSRObserver(t *testing.T) {
	const (
		queue  = 40 * time.Millisecond
		loader = 25 * time.Millisecond
	)
	tests := []struct {
		name        string
		admission   SSRAdmission
		cancelAfter time.Duration
		wantOutcome SSRAdmissionOutcome
		wantStatus  int
		wantQueue   time.Duration
		wantLoader  time.Duration
	}{
		{name: "admitted", admission: waitAdmission{wait: queue}, wantOutcome: SSRAdmitted, wantStatus: 200, wantQueue: queue, wantLoader: loader},
		{name: "rejected", admission: rejectAfter{wait: queue}, wantOutcome: SSRRejected, wantStatus: 503, wantQueue: queue},
		{name: "cancelled while waiting", admission: waitAdmission{wait: time.Hour}, cancelAfter: queue, wantOutcome: SSRCancelled, wantStatus: 503, wantQueue: queue},
	}
	for _, mode := range ssrModes {
		for _, tc := range tests {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var left time.Duration
					var hasDL bool
					rec := &recordedEvents{}
					a := New(timedLoaderMux(loader, &left, &hasDL), WithSSRAdmission(tc.admission), WithSSRObserver(rec.add))
					hnd := a.Handler(WithSSRMode(mode.mode))

					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					if tc.cancelAfter > 0 {
						time.AfterFunc(tc.cancelAfter, cancel)
					}
					req := httptest.NewRequest(http.MethodGet, "/slow", nil).WithContext(ctx)
					w := httptest.NewRecorder()
					hnd.ServeHTTP(w, req)

					if w.Code != tc.wantStatus {
						t.Errorf("status = %d, want %d", w.Code, tc.wantStatus)
					}
					evs := rec.all()
					if len(evs) != 1 {
						t.Fatalf("got %d events, want 1: %+v", len(evs), evs)
					}
					ev := evs[0]
					if ev.Pattern != "/slow" || ev.Outcome != tc.wantOutcome || ev.Streamed != (mode.mode == SSRStream) {
						t.Errorf("event = %+v, want pattern /slow outcome %q streamed %v", ev, tc.wantOutcome, mode.mode == SSRStream)
					}
					if ev.Queue != tc.wantQueue {
						t.Errorf("queue = %v, want %v", ev.Queue, tc.wantQueue)
					}
					if ev.Loader != tc.wantLoader {
						t.Errorf("loader = %v, want %v", ev.Loader, tc.wantLoader)
					}
					if want := tc.wantQueue + tc.wantLoader; ev.FirstByte != want {
						t.Errorf("first byte = %v, want %v", ev.FirstByte, want)
					}
				})
			})
		}
	}
}

// rejectAfter waits then refuses admission.
type rejectAfter struct{ wait time.Duration }

func (r rejectAfter) Acquire(ctx context.Context, _ string) (func(), error) {
	select {
	case <-time.After(r.wait):
		return nil, errors.New("full")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
