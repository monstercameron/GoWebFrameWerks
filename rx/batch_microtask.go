package rx

import (
	"context"
	"runtime"
	"strings"
	"time"
)

type microtaskItem struct {
	ctx       context.Context
	owner     *Owner
	fn        func()
	cancelled bool
}

type microtaskQueue struct {
	rt        *Runtime
	mu        mutex
	items     []*microtaskItem
	head      int
	scheduled bool
	draining  bool
	removed   bool
	drainDone chan struct{}
	timer     *time.Timer
}

// microtaskAutoDelay returns the timer delay for automatic microtask draining.
// On single-threaded js/wasm, 0 yields to the next event-loop turn without
// interrupting the current synchronous call stack. On native multi-threaded Go,
// a small non-zero coalescing window ensures consecutive synchronous calls in
// the same turn coalesce into one drain while FlushMicrotasks drains immediately.
func microtaskAutoDelay() time.Duration {
	if runtime.GOOS == "js" {
		return 0
	}
	return time.Millisecond
}

// getOrCreateMicrotaskQueue returns rt's microtask queue, creating it on first use.
// A nil rt has no Runtime to own a queue, so it gets a private queue that drains on
// its own timer and is never shared.
func getOrCreateMicrotaskQueue(rt *Runtime) *microtaskQueue {
	if rt == nil {
		return &microtaskQueue{}
	}
	rt.microtaskMu.Lock()
	q := rt.microtask
	if q == nil {
		q = &microtaskQueue{rt: rt}
		rt.microtask = q
	}
	rt.microtaskMu.Unlock()
	return q
}

func lookupMicrotaskQueue(rt *Runtime) *microtaskQueue {
	if rt == nil {
		return nil
	}
	rt.microtaskMu.Lock()
	q := rt.microtask
	rt.microtaskMu.Unlock()
	return q
}

func removeMicrotaskQueueIfIdle(rt *Runtime, q *microtaskQueue) {
	if rt != nil {
		rt.microtaskMu.Lock()
	}
	q.mu.Lock()
	if !q.draining && !q.scheduled && q.head >= len(q.items) {
		if rt != nil && rt.microtask == q {
			rt.microtask = nil
		}
		q.removed = true
		q.items = nil
		q.head = 0
	}
	q.mu.Unlock()
	if rt != nil {
		rt.microtaskMu.Unlock()
	}
}

func cancelMicrotasksForOwner(q *microtaskQueue, o *Owner) {
	if q == nil {
		return
	}
	var timerToStop *time.Timer
	empty := false
	q.mu.Lock()
	alive := 0
	for i := q.head; i < len(q.items); i++ {
		it := q.items[i]
		if it == nil {
			continue
		}
		if it.owner == o {
			it.cancelled = true
			it.fn = nil
		}
		if !it.cancelled {
			alive++
		}
	}
	if alive == 0 && !q.draining {
		q.items = nil
		q.head = 0
		q.scheduled = false
		timerToStop = q.timer
		q.timer = nil
		empty = true
	}
	q.mu.Unlock()

	if timerToStop != nil {
		timerToStop.Stop()
	}
	if empty {
		removeMicrotaskQueueIfIdle(q.rt, q)
	}
}

//go:noinline
func (q *microtaskQueue) drainFrame(fn func()) {
	fn()
}

func inMicrotaskDrainStack() bool {
	var pcs [48]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.Function, "(*microtaskQueue).drainFrame") {
			return true
		}
		if !more {
			break
		}
	}
	return false
}

func (q *microtaskQueue) drain(waitIfBusy bool) {
	for {
		q.mu.Lock()
		if q.draining {
			if !waitIfBusy || inMicrotaskDrainStack() {
				q.mu.Unlock()
				return
			}
			done := q.drainDone
			if done == nil {
				done = make(chan struct{})
				q.drainDone = done
			}
			q.mu.Unlock()
			<-done
			continue
		}
		t := q.timer
		q.timer = nil
		q.scheduled = false
		if q.head >= len(q.items) {
			q.items = nil
			q.head = 0
			q.mu.Unlock()
			if t != nil {
				t.Stop()
			}
			removeMicrotaskQueueIfIdle(q.rt, q)
			return
		}
		q.draining = true
		q.mu.Unlock()

		if t != nil {
			t.Stop()
		}

		q.executeDrain()
		return
	}
}

func (q *microtaskQueue) executeDrain() {
	defer func() {
		q.mu.Lock()
		q.draining = false
		done := q.drainDone
		q.drainDone = nil
		hasMore := q.head < len(q.items)
		if !hasMore {
			q.items = nil
			q.head = 0
		} else if !q.scheduled {
			q.scheduled = true
			q.timer = time.AfterFunc(microtaskAutoDelay(), func() {
				q.drain(false)
			})
		}
		q.mu.Unlock()

		if done != nil {
			close(done)
		}
		if !hasMore {
			removeMicrotaskQueueIfIdle(q.rt, q)
		}
	}()

	runAll := func() {
		q.drainFrame(func() {
			for {
				q.mu.Lock()
				if q.head >= len(q.items) {
					q.items = q.items[:0]
					q.head = 0
					q.mu.Unlock()
					return
				}
				it := q.items[q.head]
				q.items[q.head] = nil
				q.head++
				if q.head == len(q.items) {
					q.items = q.items[:0]
					q.head = 0
				}
				q.mu.Unlock()

				if it == nil || it.cancelled || it.fn == nil {
					continue
				}
				if it.owner != nil && it.owner.Disposed() {
					continue
				}
				if it.ctx != nil && it.ctx.Err() != nil {
					continue
				}
				it.fn()
			}
		})
	}

	if q.rt != nil {
		q.rt.Batch(runAll)
		return
	}
	runAll()
}

// ScheduleMicrotask queues fn into ctx's per-Runtime FIFO microtask queue.
// Queued tasks drain automatically in deterministic FIFO order inside a single
// rx.Batch so multiple writes in the same turn coalesce into one topological
// flush. Pending tasks bound to an Owner are cancelled if that Owner disposes.
// A nil ctx or one without a Runtime has no queue to flush, so its tasks run only on
// the automatic drain timer; FlushMicrotasks cannot reach them.
func ScheduleMicrotask(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	owner, hasOwner := OwnerFromContext(ctx)
	if hasOwner && owner.Disposed() {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}

	var rt *Runtime
	if hasOwner {
		rt = owner.rt
	}
	var q *microtaskQueue
	for {
		q = getOrCreateMicrotaskQueue(rt)
		q.mu.Lock()
		if !q.removed {
			break
		}
		q.mu.Unlock()
	}

	if (hasOwner && owner.Disposed()) || (ctx != nil && ctx.Err() != nil) {
		q.mu.Unlock()
		return
	}
	q.items = append(q.items, &microtaskItem{
		ctx:   ctx,
		owner: owner,
		fn:    fn,
	})
	if !q.draining && !q.scheduled {
		q.scheduled = true
		q.timer = time.AfterFunc(microtaskAutoDelay(), func() {
			q.drain(false)
		})
	}
	q.mu.Unlock()

	// One cleanup per Owner, not per drain cycle. It looks the queue up when it runs, because
	// the queue may have been removed and recreated since the Owner first queued work.
	if hasOwner && owner.markHooked(hookMicrotask) {
		owner.OnCleanup(func() { cancelMicrotasksForOwner(lookupMicrotaskQueue(owner.rt), owner) })
	}
}

// BatchMicrotask queues fn into ctx's per-Runtime FIFO microtask queue so all
// writes queued in the same turn drain together inside a single rx.Batch flush.
func BatchMicrotask(ctx context.Context, fn func()) {
	ScheduleMicrotask(ctx, fn)
}

// FlushMicrotasks synchronously drains all currently queued microtasks for
// ctx's Runtime in deterministic FIFO order inside a single rx.Batch.
func FlushMicrotasks(ctx context.Context) {
	rt, _ := RuntimeFromContext(ctx)
	q := lookupMicrotaskQueue(rt)
	if q == nil {
		return
	}
	q.drain(true)
}
