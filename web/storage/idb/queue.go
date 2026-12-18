package idb

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type writeJob struct {
	fn     func(context.Context) error
	done   chan error
	onDone func(error)
}

func (j writeJob) finish(err error) {
	if j.done != nil {
		j.done <- err
		close(j.done)
	}
	if j.onDone != nil {
		j.onDone(err)
	}
}

// WriteQueue serializes asynchronous writes in strict FIFO order on a single
// worker goroutine bound to its creation context and rx.Owner.
type WriteQueue struct {
	mu        sync.Mutex
	jobs      []writeJob
	closed    bool
	notify    chan struct{}
	stopCh    chan struct{}
	stopped   chan struct{}
	workerCtx context.Context
	cancel    context.CancelFunc
	stopAfter func() bool
}

// NewWriteQueue starts a single serialized FIFO worker bound to ctx and any
// attached rx.Owner. Disposing the Owner or canceling ctx stops the worker
// cleanly with zero goroutine leaks.
func NewWriteQueue(ctx context.Context) *WriteQueue {
	if ctx == nil {
		ctx = context.Background()
	}

	workerCtx, cancel := context.WithCancel(ctx)
	q := &WriteQueue{
		notify:    make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
		stopped:   make(chan struct{}),
		workerCtx: workerCtx,
		cancel:    cancel,
	}

	owner, hasOwner := rx.OwnerFromContext(ctx)
	if ctx.Err() != nil || (hasOwner && owner != nil && owner.Disposed()) {
		q.closed = true
		close(q.stopCh)
		close(q.stopped)
		cancel()
		return q
	}

	if hasOwner && owner != nil {
		owner.OnCleanup(q.Close)
	}
	if ctx.Done() != nil {
		q.mu.Lock()
		if !q.closed {
			q.stopAfter = context.AfterFunc(ctx, q.Close)
		}
		q.mu.Unlock()
	}

	go q.worker()
	return q
}

// Enqueue appends fn to the FIFO queue without blocking the caller and returns
// a channel that receives fn's result error once executed.
func (q *WriteQueue) Enqueue(fn func(context.Context) error) <-chan error {
	ch := make(chan error, 1)
	if q == nil {
		ch <- ErrClosed
		close(ch)
		return ch
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		ch <- ErrClosed
		close(ch)
		return ch
	}
	q.jobs = append(q.jobs, writeJob{fn: fn, done: ch})
	q.signalLocked()
	q.mu.Unlock()
	return ch
}

// EnqueueDone appends op to the FIFO queue without blocking the caller and
// invokes onDone(err) once op finishes (if onDone != nil). If the queue is
// nil or already closed/disposed, ErrClosed is delivered to onDone immediately
// without hanging.
func (q *WriteQueue) EnqueueDone(op func(context.Context) error, onDone func(error)) {
	if q == nil {
		if onDone != nil {
			onDone(ErrClosed)
		}
		return
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		if onDone != nil {
			onDone(ErrClosed)
		}
		return
	}
	q.jobs = append(q.jobs, writeJob{fn: op, onDone: onDone})
	q.signalLocked()
	q.mu.Unlock()
}

// NewAction wraps a serialized WriteQueue operation (or a direct call when
// queue == nil) in an *rx.Action[In, Out], exposing reactive .Pending(),
// .Err(), .Value(), and .Submit(in) signals bound to ctx's Owner.
func NewAction[In, Out any](
	ctx context.Context,
	queue *WriteQueue,
	fn func(context.Context, In) (Out, error),
	opts ...rx.ActionOption,
) *rx.Action[In, Out] {
	if fn == nil {
		return rx.NewAction[In, Out](ctx, nil, opts...)
	}
	if queue == nil {
		return rx.NewAction[In, Out](ctx, fn, opts...)
	}

	allOpts := make([]rx.ActionOption, 0, 1+len(opts))
	allOpts = append(allOpts, rx.WithConcurrency(rx.ActionQueue))
	allOpts = append(allOpts, opts...)

	return rx.NewAction[In, Out](ctx, func(actCtx context.Context, in In) (Out, error) {
		var zero Out
		if err := actCtx.Err(); err != nil {
			return zero, err
		}
		type result struct {
			val Out
			err error
		}
		resCh := make(chan result, 1)
		doneCh := queue.Enqueue(func(qCtx context.Context) error {
			if err := actCtx.Err(); err != nil {
				resCh <- result{err: err}
				return err
			}
			if err := qCtx.Err(); err != nil {
				resCh <- result{err: err}
				return err
			}
			runCtx, cancel := context.WithCancel(actCtx)
			defer cancel()
			stopWatch := context.AfterFunc(qCtx, cancel)
			defer stopWatch()

			val, err := fn(runCtx, in)
			resCh <- result{val: val, err: err}
			return err
		})
		select {
		case err := <-doneCh:
			select {
			case r := <-resCh:
				return r.val, r.err
			default:
				return zero, err
			}
		case <-actCtx.Done():
			return zero, actCtx.Err()
		}
	}, allOpts...)
}

// Flush waits until all previously enqueued writes have completed, or until
// ctx is canceled or the queue closes.
func (q *WriteQueue) Flush(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if q == nil {
		return ErrClosed
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		select {
		case <-q.stopped:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	barrier := writeJob{done: make(chan error, 1)}
	q.jobs = append(q.jobs, barrier)
	q.signalLocked()
	q.mu.Unlock()

	select {
	case err := <-barrier.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops the WriteQueue cleanly and fails any unstarted queued jobs with
// ErrClosed. Close is safe to call concurrently and is idempotent.
func (q *WriteQueue) Close() {
	if q == nil {
		return
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	pending := q.jobs
	q.jobs = nil
	stopAfter := q.stopAfter
	q.stopAfter = nil
	close(q.stopCh)
	q.mu.Unlock()

	if stopAfter != nil {
		stopAfter()
	}
	q.cancel()
	for _, job := range pending {
		job.finish(ErrClosed)
	}
}

func (q *WriteQueue) signalLocked() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *WriteQueue) popJob() (writeJob, bool, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return writeJob{}, false, true
	}
	if len(q.jobs) == 0 {
		return writeJob{}, false, false
	}
	job := q.jobs[0]
	q.jobs[0] = writeJob{}
	q.jobs = q.jobs[1:]
	if len(q.jobs) == 0 {
		q.jobs = q.jobs[:0]
	}
	return job, true, false
}

func (q *WriteQueue) failPending(err error) {
	q.mu.Lock()
	pending := q.jobs
	q.jobs = nil
	q.mu.Unlock()
	for _, job := range pending {
		job.finish(err)
	}
}

func (q *WriteQueue) worker() {
	defer close(q.stopped)
	for {
		job, ok, closed := q.popJob()
		if closed {
			q.failPending(ErrClosed)
			return
		}
		if !ok {
			select {
			case <-q.notify:
				continue
			case <-q.stopCh:
				q.failPending(ErrClosed)
				return
			}
		}
		var err error
		if job.fn != nil {
			err = job.fn(q.workerCtx)
		}
		job.finish(err)
	}
}
