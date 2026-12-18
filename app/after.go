//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const defaultAfterMaxConcurrent = 16

type afterQueueCtxKey struct{}

type afterQueue struct {
	runner     *AfterRunner
	mu         sync.Mutex
	tasks      []func(context.Context)
	dispatched bool
}

func (q *afterQueue) enqueue(fn func(context.Context)) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.dispatched {
		return false
	}
	q.tasks = append(q.tasks, fn)
	return true
}

func (q *afterQueue) drainTasks() []func(context.Context) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.dispatched = true
	if len(q.tasks) == 0 {
		return nil
	}
	tasks := q.tasks
	q.tasks = nil
	return tasks
}

// AfterRunner schedules post-response background tasks queued via After(ctx, fn).
// Queued callbacks execute only after the HTTP handler finishes writing its
// response, using a detached context, bounded concurrency, panic recovery, and
// WaitGroup tracking for graceful shutdown via Drain.
type AfterRunner struct {
	sem     chan struct{}
	wg      sync.WaitGroup
	Timeout time.Duration
	OnPanic func(ctx context.Context, recovered any)
}

// NewAfterRunner creates an AfterRunner limiting concurrent post-response tasks
// to maxConcurrent (defaulting to 16 when maxConcurrent <= 0).
func NewAfterRunner(maxConcurrent int) *AfterRunner {
	if maxConcurrent <= 0 {
		maxConcurrent = defaultAfterMaxConcurrent
	}
	return &AfterRunner{
		sem: make(chan struct{}, maxConcurrent),
	}
}

// Middleware attaches a per-request after-queue to r.Context(), invokes next,
// and dispatches all queued After callbacks asynchronously after next returns.
func (r *AfterRunner) Middleware(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	if r == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		q := &afterQueue{runner: r}
		reqWithAfter := req.WithContext(context.WithValue(req.Context(), afterQueueCtxKey{}, q))
		defer func() {
			tasks := q.drainTasks()
			if len(tasks) > 0 {
				r.dispatch(tasks)
			}
		}()
		next.ServeHTTP(w, reqWithAfter)
	})
}

// After queues fn to run asynchronously after the current HTTP response has
// been sent. If ctx has no active AfterRunner middleware, fn runs safely in a
// detached panic-recovered goroutine.
func After(ctx context.Context, fn func(context.Context)) {
	if fn == nil {
		return
	}
	if ctx != nil {
		if q, ok := ctx.Value(afterQueueCtxKey{}).(*afterQueue); ok && q != nil {
			if q.enqueue(fn) {
				return
			}
			if q.runner != nil {
				q.runner.dispatch([]func(context.Context){fn})
				return
			}
		}
	}
	go func() {
		defer func() {
			_ = recover()
		}()
		fn(context.Background())
	}()
}

// Drain waits for all queued and in-flight post-response tasks to complete,
// returning an error if ctx expires first.
func (r *AfterRunner) Drain(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errcode.New(
			errcode.ConcLeak,
			"after runner drain timed out before in-flight tasks finished",
			ctx.Err(),
		)
	}
}

func (r *AfterRunner) dispatch(tasks []func(context.Context)) {
	r.wg.Add(len(tasks))
	for _, fn := range tasks {
		go r.runTask(fn)
	}
}

func (r *AfterRunner) runTask(fn func(context.Context)) {
	defer r.wg.Done()

	r.sem <- struct{}{}
	defer func() { <-r.sem }()

	taskCtx := context.Background()
	var cancel context.CancelFunc
	if r.Timeout > 0 {
		taskCtx, cancel = context.WithTimeout(taskCtx, r.Timeout)
		defer cancel()
	}

	defer func() {
		if rec := recover(); rec != nil && r.OnPanic != nil {
			r.OnPanic(taskCtx, rec)
		}
	}()

	fn(taskCtx)
}
