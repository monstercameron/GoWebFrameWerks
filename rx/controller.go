package rx

import (
	"context"
	"time"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// Controller is a Lit-style reusable reactive lifecycle unit attached to a
// component or scope via UseController.
type Controller interface {
	Connect(ctx context.Context)
}

// DisconnectableController is optionally implemented by Controllers that need
// explicit teardown when their owning scope disposes or context cancels.
type DisconnectableController interface {
	Disconnect()
}

// isNilController reports whether c is untyped nil or a typed nil pointer/ref
// without importing reflect (keeping package rx free of reflect in Wasm core).
func isNilController(c any) bool {
	if c == nil {
		return true
	}
	return (*[2]unsafe.Pointer)(unsafe.Pointer(&c))[1] == nil
}

// UseController attaches c to ctx's reactive Owner (inside a dedicated child
// Owner when present), registers Disconnect automatically when implemented, and
// invokes Connect immediately. When ctx has no Owner, context.AfterFunc is used
// to trigger Disconnect if ctx is cancellable.
func UseController[C Controller](ctx context.Context, c C) C {
	if isNilController(c) {
		return c
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if owner, hasOwner := OwnerFromContext(ctx); hasOwner && owner != nil {
		if owner.Disposed() || ctx.Err() != nil {
			return c
		}
		child := NewChildOwner(owner)
		childCtx := WithOwner(ctx, child)
		if d, ok := any(c).(DisconnectableController); ok && d != nil {
			child.OnCleanup(d.Disconnect)
		}
		if sc := watchContextCancel(ctx, owner, child.Dispose); sc != nil {
			child.OnCleanup(func() { sc() })
		}
		c.Connect(childCtx)
		return c
	}
	if ctx.Err() != nil {
		return c
	}
	if d, ok := any(c).(DisconnectableController); ok && d != nil && ctx.Done() != nil {
		context.AfterFunc(ctx, d.Disconnect)
	}
	c.Connect(ctx)
	return c
}

// ClockController exposes a reactive current timestamp updated on a fixed
// interval via rx.Every and stopped automatically on disconnect.
type ClockController struct {
	interval time.Duration
	now      *Signal[time.Time]

	mu     mutex
	cancel func()
}

// NewClockController returns a ClockController that refreshes Now every
// interval once connected. Non-positive intervals keep the connected timestamp
// without starting a ticker.
func NewClockController(interval time.Duration) *ClockController {
	return &ClockController{
		interval: interval,
		now:      NewEqual(time.Now(), func(a, b time.Time) bool { return a.Equal(b) }),
	}
}

// Connect updates Now immediately and starts the periodic ticker when interval > 0.
func (c *ClockController) Connect(ctx context.Context) {
	if c == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.Disconnect()
	c.now.Set(time.Now())
	if c.interval <= 0 || ctx.Err() != nil {
		return
	}
	cancel := Every(ctx, c.interval, func() {
		c.now.Set(time.Now())
	})
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
}

// Disconnect stops the underlying ticker and is safe to call multiple times.
func (c *ClockController) Disconnect() {
	if c == nil {
		return
	}
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Now returns the latest recorded timestamp and subscribes t to updates.
func (c *ClockController) Now(t *Track) time.Time {
	if c == nil {
		return time.Time{}
	}
	return c.now.Get(t)
}

func sameNilErr(a, b error) bool {
	return a == nil && b == nil
}

// AsyncTaskController is a Lit @lit/task-style reactive controller for managing
// an asynchronous operation with cancellation, stale-result suppression, and
// automatic cancellation on disconnect.
type AsyncTaskController[T any] struct {
	runFn func(context.Context) (T, error)

	mu           mutex
	ctx          context.Context
	rt           *Runtime
	owner        *Owner
	cancelActive context.CancelFunc
	gen          uint64
	// disconnected is set by Disconnect and cleared by Connect; Run is a no-op
	// while it is set so a task cannot start on a cancelled owner.
	disconnected bool

	valSig     *Signal[T]
	loadingSig *Signal[bool]
	errSig     *Signal[error]
}

// NewAsyncTaskController constructs an AsyncTaskController executing run each
// time Run is invoked.
func NewAsyncTaskController[T any](run func(context.Context) (T, error)) *AsyncTaskController[T] {
	var zero T
	return &AsyncTaskController[T]{
		runFn:      run,
		valSig:     NewEqual(zero, func(_, _ T) bool { return false }),
		loadingSig: New(false),
		errSig:     NewEqual[error](nil, sameNilErr),
	}
}

// Connect binds the controller to ctx so subsequent Run calls inherit its
// cancellation, Owner error reporting, and Runtime batching.
func (c *AsyncTaskController[T]) Connect(ctx context.Context) {
	if c == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rt, _ := RuntimeFromContext(ctx)
	owner, _ := OwnerFromContext(ctx)
	c.mu.Lock()
	c.ctx = ctx
	c.disconnected = false
	c.rt = rt
	c.owner = owner
	c.mu.Unlock()
}

// Disconnect cancels any in-flight task run and detaches the connected context.
func (c *AsyncTaskController[T]) Disconnect() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	cancel := c.cancelActive
	c.cancelActive = nil
	c.ctx = nil
	c.disconnected = true
	rt := c.rt
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	batchWithRuntime(rt, func() {
		c.loadingSig.Set(false)
	})
}

// Cancel cancels any in-flight execution and suppresses its result.
func (c *AsyncTaskController[T]) Cancel() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	cancel := c.cancelActive
	c.cancelActive = nil
	rt := c.rt
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	batchWithRuntime(rt, func() {
		c.loadingSig.Set(false)
	})
}

// Run starts a new execution of the task function, cancelling any prior
// in-flight run so only the latest run updates reactive state.
func (c *AsyncTaskController[T]) Run() {
	if c == nil || c.runFn == nil {
		return
	}
	c.mu.Lock()
	if c.disconnected {
		c.mu.Unlock()
		return
	}
	baseCtx := c.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	owner := c.owner
	rt := c.rt
	if baseCtx.Err() != nil || (owner != nil && owner.Disposed()) {
		c.mu.Unlock()
		return
	}
	prevCancel := c.cancelActive
	runCtx, runCancel := context.WithCancel(jsutil.WithoutEventDispatch(baseCtx))
	c.gen++
	myGen := c.gen
	c.cancelActive = runCancel
	c.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}

	batchWithRuntime(rt, func() {
		c.errSig.Set(nil)
		c.loadingSig.Set(true)
	})

	go func() {
		defer func() {
			runCancel()
			if rec := recover(); rec != nil {
				rerr := errcode.FromPanic("panic in rx.AsyncTaskController", rec)
				c.mu.Lock()
				stale := c.gen != myGen
				if !stale {
					c.cancelActive = nil
				}
				c.mu.Unlock()
				if !stale {
					batchWithRuntime(rt, func() {
						c.errSig.Set(rerr)
						c.loadingSig.Set(false)
					})
					if owner != nil {
						owner.ReportError(rerr)
					}
				}
			}
		}()

		val, err := c.runFn(runCtx)

		c.mu.Lock()
		stale := c.gen != myGen || runCtx.Err() != nil
		if !stale {
			c.cancelActive = nil
		}
		c.mu.Unlock()
		if stale {
			return
		}
		batchWithRuntime(rt, func() {
			if err == nil {
				c.valSig.Set(val)
			}
			c.errSig.Set(err)
			c.loadingSig.Set(false)
		})
	}()
}

// Get returns the most recent successful task result and subscribes t.
func (c *AsyncTaskController[T]) Get(t *Track) T {
	if c == nil {
		var zero T
		return zero
	}
	return c.valSig.Get(t)
}

// IsLoading reports whether a task execution is currently in flight and subscribes t.
func (c *AsyncTaskController[T]) IsLoading(t *Track) bool {
	if c == nil {
		return false
	}
	return c.loadingSig.Get(t)
}

// Err returns the most recent task error (if any) and subscribes t.
func (c *AsyncTaskController[T]) Err(t *Track) error {
	if c == nil {
		return nil
	}
	return c.errSig.Get(t)
}

func batchWithRuntime(rt *Runtime, fn func()) {
	if rt != nil {
		rt.Batch(fn)
		return
	}
	fn()
}
