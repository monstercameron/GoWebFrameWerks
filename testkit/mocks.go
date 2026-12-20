//go:build !js || !wasm

package testkit

import (
	"context"
	"reflect"
	"runtime"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

const frameDurationMs = 1000.0 / 60.0 // 16.666666...ms per 60Hz frame

// FakeClock provides deterministic time and animation frame stepping for tests.
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sched  *graphics.FrameScheduler
	rt     *rx.Runtime
	timers []*fakeTimer
}

// fakeTimer is a callback scheduled on a FakeClock. It runs synchronously
// inside Advance or StepFrames once the simulated clock reaches at.
type fakeTimer struct {
	at time.Time
	fn func()
}

// afterFunc schedules fn to run when the simulated clock reaches Now()+d and
// returns a function that cancels it, reporting whether it was still pending.
func (c *FakeClock) afterFunc(d time.Duration, fn func()) func() bool {
	t := &fakeTimer{fn: fn}
	c.mu.Lock()
	t.at = c.now.Add(d)
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, cur := range c.timers {
			if cur == t {
				c.timers = append(c.timers[:i], c.timers[i+1:]...)
				return true
			}
		}
		return false
	}
}

// advanceTo moves the simulated clock forward to target, firing every timer due
// at or before it in deadline order. Timers run without the clock lock held so
// they may schedule further timers.
func (c *FakeClock) advanceTo(target time.Time) {
	for {
		c.mu.Lock()
		next := -1
		for i, t := range c.timers {
			if !t.at.After(target) && (next < 0 || t.at.Before(c.timers[next].at)) {
				next = i
			}
		}
		if next < 0 {
			if target.After(c.now) {
				c.now = target
			}
			c.mu.Unlock()
			return
		}
		t := c.timers[next]
		c.timers = append(c.timers[:next], c.timers[next+1:]...)
		if t.at.After(c.now) {
			c.now = t.at
		}
		c.mu.Unlock()
		t.fn()
	}
}

// Now returns the current simulated clock time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the simulated clock forward by d, stepping the FrameScheduler
// in <= 16.666ms increments and flushing the reactive runtime.
func (c *FakeClock) Advance(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.advanceTo(c.Now().Add(d))

	remMs := float64(d) / float64(time.Millisecond)
	for remMs > 0 {
		step := remMs
		if step > frameDurationMs {
			step = frameDurationMs
		}
		if c.sched != nil {
			c.sched.Step(step)
		}
		remMs -= step
	}
	if c.rt != nil {
		c.rt.Flush()
	}
}

// StepFrames advances the simulated clock by n 60Hz frames (~16.666ms each),
// stepping the shared FrameScheduler (driving anim.SpringSignal and
// graphics.FrameScheduler subscribers) and flushing reactive updates.
func (c *FakeClock) StepFrames(n int) {
	if c == nil || n <= 0 {
		return
	}
	frameDur := time.Second / 60
	for i := 0; i < n; i++ {
		c.advanceTo(c.Now().Add(frameDur))
		if c.sched != nil {
			c.sched.Step(frameDurationMs)
		}
		if c.rt != nil {
			c.rt.Flush()
		}
	}
}

type rpcMockHandler func(ctx context.Context, kind rpc.ProcedureKind, in any, outPtr any) error

type taskMockHandler func(ctx context.Context, in any) (any, error)

func (e *Env) dispatchRPC(ctx context.Context, procName string, kind rpc.ProcedureKind, _ rpc.Codec, in any, outPtr any) error {
	e.mu.Lock()
	fn, ok := e.rpcMocks[procName]
	e.mu.Unlock()
	if !ok || fn == nil {
		return errcode.New(errcode.RPCUnregistered, "unregistered rpc mock: "+procName, nil)
	}
	return fn(ctx, kind, in, outPtr)
}

func (e *Env) interceptTask(ctx context.Context, name string, in any) (any, error, bool) {
	e.mu.Lock()
	fn, ok := e.taskMocks[name]
	e.mu.Unlock()
	if !ok || fn == nil {
		return nil, nil, false
	}
	out, err := fn(ctx, in)
	return out, err, true
}

func writeOut(outPtr any, val any) {
	if outPtr == nil {
		return
	}
	rv := reflect.ValueOf(outPtr)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return
	}
	if val == nil {
		rv.Elem().SetZero()
		return
	}
	vv := reflect.ValueOf(val)
	if vv.Type().AssignableTo(rv.Elem().Type()) {
		rv.Elem().Set(vv)
	}
}

// MockQuery registers a deterministic handler for proc within env.
func MockQuery[In, Out any](env *Env, proc *rpc.QueryDef[In, Out], fn func(context.Context, In) (Out, error)) {
	if env == nil || proc == nil || fn == nil {
		return
	}
	env.mu.Lock()
	env.rpcMocks[proc.Name()] = func(ctx context.Context, kind rpc.ProcedureKind, in any, outPtr any) error {
		typedIn, _ := in.(In)
		out, err := fn(ctx, typedIn)
		if err != nil {
			return err
		}
		writeOut(outPtr, out)
		return nil
	}
	env.mu.Unlock()
}

// MockTask registers a deterministic handler for task within env.
func MockTask[In, Out any](env *Env, task *parallel.TaskDef[In, Out], fn func(context.Context, In) (Out, error)) {
	if env == nil || task == nil || fn == nil {
		return
	}
	env.mu.Lock()
	env.taskMocks[task.Name()] = func(ctx context.Context, in any) (any, error) {
		typedIn, _ := in.(In)
		return fn(ctx, typedIn)
	}
	env.mu.Unlock()
}

type deferredResult[Out any] struct {
	val Out
	err error
	// skipped marks a waiter whose context ended before a result was
	// delivered; deliver hands the result to the next live waiter instead.
	skipped bool
}

type deferredWaiter[Out any] struct {
	ctx context.Context
	ch  chan deferredResult[Out]
}

// DeferredCall controls a pending or future mocked RPC or parallel task call.
type DeferredCall[In, Out any] struct {
	env      *Env
	mu       sync.Mutex
	calls    []In
	waiters  []deferredWaiter[Out]
	outcomes []deferredResult[Out]
}

func newDeferredCall[In, Out any](env *Env) *DeferredCall[In, Out] {
	return &DeferredCall[In, Out]{env: env}
}

func (d *DeferredCall[In, Out]) invoke(ctx context.Context, in In) (Out, error) {
	var zero Out
	d.mu.Lock()
	d.calls = append(d.calls, in)
	if len(d.outcomes) > 0 {
		res := d.outcomes[0]
		d.outcomes = d.outcomes[1:]
		d.mu.Unlock()
		return res.val, res.err
	}
	ch := make(chan deferredResult[Out], 1)
	d.waiters = append(d.waiters, deferredWaiter[Out]{ctx: ctx, ch: ch})
	d.mu.Unlock()

	select {
	case res := <-ch:
		if res.skipped {
			return zero, ctx.Err()
		}
		return res.val, res.err
	case <-ctx.Done():
		d.mu.Lock()
		removed := false
		for i, w := range d.waiters {
			if w.ch == ch {
				d.waiters = append(d.waiters[:i], d.waiters[i+1:]...)
				removed = true
				break
			}
		}
		d.mu.Unlock()
		if !removed {
			// deliver already popped ch from waiters and will send on ch.
			res := <-ch
			if res.skipped {
				return zero, ctx.Err()
			}
			return res.val, res.err
		}
		return zero, ctx.Err()
	}
}

// Resolve completes the oldest pending call (or queues the result for the next
// call) with out and flushes the environment.
func (d *DeferredCall[In, Out]) Resolve(out Out) {
	d.deliver(deferredResult[Out]{val: out})
}

// Reject fails the oldest pending call (or queues the error for the next call)
// with err and flushes the environment.
func (d *DeferredCall[In, Out]) Reject(err error) {
	d.deliver(deferredResult[Out]{err: err})
}

func (d *DeferredCall[In, Out]) deliver(res deferredResult[Out]) {
	d.mu.Lock()
	// A caller whose context ended may not have removed its waiter yet; handing
	// it the result would lose the result for the next live caller.
	var dead []chan deferredResult[Out]
	for len(d.waiters) > 0 {
		w := d.waiters[0]
		d.waiters = d.waiters[1:]
		if w.ctx.Err() != nil {
			dead = append(dead, w.ch)
			continue
		}
		d.mu.Unlock()
		for _, ch := range dead {
			ch <- deferredResult[Out]{skipped: true}
		}
		w.ch <- res
		if d.env != nil {
			runtime.Gosched()
			d.env.Flush()
		}
		return
	}
	d.outcomes = append(d.outcomes, res)
	d.mu.Unlock()
	for _, ch := range dead {
		ch <- deferredResult[Out]{skipped: true}
	}
}

// Calls returns a snapshot of all inputs received by this deferred mock so far.
func (d *DeferredCall[In, Out]) Calls() []In {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]In, len(d.calls))
	copy(out, d.calls)
	return out
}

// DeferredQuery registers a manually-controlled mock for proc within env.
func DeferredQuery[In, Out any](env *Env, proc *rpc.QueryDef[In, Out]) *DeferredCall[In, Out] {
	dc := newDeferredCall[In, Out](env)
	if env == nil || proc == nil {
		return dc
	}
	env.mu.Lock()
	env.rpcMocks[proc.Name()] = func(ctx context.Context, _ rpc.ProcedureKind, in any, outPtr any) error {
		typedIn, _ := in.(In)
		out, err := dc.invoke(ctx, typedIn)
		if err != nil {
			return err
		}
		writeOut(outPtr, out)
		return nil
	}
	env.mu.Unlock()
	return dc
}

// DeferredAction registers a manually-controlled mock for proc within env.
func DeferredAction[In, Out any](env *Env, proc *rpc.ActionDef[In, Out]) *DeferredCall[In, Out] {
	dc := newDeferredCall[In, Out](env)
	if env == nil || proc == nil {
		return dc
	}
	env.mu.Lock()
	env.rpcMocks[proc.Name()] = func(ctx context.Context, _ rpc.ProcedureKind, in any, outPtr any) error {
		typedIn, _ := in.(In)
		out, err := dc.invoke(ctx, typedIn)
		if err != nil {
			return err
		}
		writeOut(outPtr, out)
		return nil
	}
	env.mu.Unlock()
	return dc
}

// DeferredTask registers a manually-controlled mock for task within env.
func DeferredTask[In, Out any](env *Env, task *parallel.TaskDef[In, Out]) *DeferredCall[In, Out] {
	dc := newDeferredCall[In, Out](env)
	if env == nil || task == nil {
		return dc
	}
	env.mu.Lock()
	env.taskMocks[task.Name()] = func(ctx context.Context, in any) (any, error) {
		typedIn, _ := in.(In)
		return dc.invoke(ctx, typedIn)
	}
	env.mu.Unlock()
	return dc
}
