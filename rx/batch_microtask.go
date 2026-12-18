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
	rt         *Runtime
	mu         mutex
	items      []*microtaskItem
	head       int
	scheduled  bool
	draining   bool
	removed    bool
	drainDone  chan struct{}
	timer      *time.Timer
	cleanedSet map[*Owner]bool
}

var (
	microtaskMapMu  mutex
	microtaskQueues map[*Runtime]*microtaskQueue
)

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

func getOrCreateMicrotaskQueue(rt *Runtime) *microtaskQueue {
	microtaskMapMu.Lock()
	if microtaskQueues == nil {
		microtaskQueues = make(map[*Runtime]*microtaskQueue)
	}
	q := microtaskQueues[rt]
	if q == nil {
		q = &microtaskQueue{rt: rt}
		microtaskQueues[rt] = q
	}
	microtaskMapMu.Unlock()
	return q
}

func lookupMicrotaskQueue(rt *Runtime) *microtaskQueue {
	microtaskMapMu.Lock()
	q := microtaskQueues[rt]
	microtaskMapMu.Unlock()
	return q
}

func removeMicrotaskQueueIfIdle(rt *Runtime, q *microtaskQueue) {
	microtaskMapMu.Lock()
	q.mu.Lock()
	if !q.draining && !q.scheduled && q.head >= len(q.items) {
		if microtaskQueues[rt] == q {
			delete(microtaskQueues, rt)
		}
		q.removed = true
		q.items = nil
		q.head = 0
		q.cleanedSet = nil
	}
	q.mu.Unlock()
	microtaskMapMu.Unlock()
}

func cancelMicrotasksForOwner(q *microtaskQueue, o *Owner) {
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
	if q.cleanedSet != nil {
		delete(q.cleanedSet, o)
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
			q.cleanedSet = nil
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
			q.cleanedSet = nil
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
					q.cleanedSet = nil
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

	needCleanup := false
	if (hasOwner && owner.Disposed()) || (ctx != nil && ctx.Err() != nil) {
		q.mu.Unlock()
		return
	}
	q.items = append(q.items, &microtaskItem{
		ctx:   ctx,
		owner: owner,
		fn:    fn,
	})
	if hasOwner {
		if q.cleanedSet == nil {
			q.cleanedSet = make(map[*Owner]bool)
		}
		if !q.cleanedSet[owner] {
			q.cleanedSet[owner] = true
			needCleanup = true
		}
	}
	if !q.draining && !q.scheduled {
		q.scheduled = true
		q.timer = time.AfterFunc(microtaskAutoDelay(), func() {
			q.drain(false)
		})
	}
	q.mu.Unlock()

	if needCleanup {
		o := owner
		o.OnCleanup(func() {
			cancelMicrotasksForOwner(q, o)
		})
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
