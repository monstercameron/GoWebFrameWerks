package rx

import (
	"context"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"time"
)

type ownerContextKey struct{}

type ownerContext struct {
	owner  *Owner
	parent context.Context
}

type cancelOwnerContext struct {
	ownerContext
	mu     mutex
	done   chan struct{}
	closed bool
}

func (c *ownerContext) Deadline() (time.Time, bool) {
	if c.parent != nil {
		return c.parent.Deadline()
	}
	return time.Time{}, false
}

func (c *ownerContext) Done() <-chan struct{} {
	return c.owner.doneChan()
}

func (c *ownerContext) Err() error {
	if c.owner.disposed.Load() {
		if c.owner.err != nil {
			return c.owner.err
		}
		return context.Canceled
	}
	if c.parent != nil {
		return c.parent.Err()
	}
	return nil
}

func (c *ownerContext) Value(key any) any {
	if key == (ownerContextKey{}) {
		return c.owner
	}
	if c.parent != nil {
		return c.parent.Value(key)
	}
	return nil
}

func (c *cancelOwnerContext) Done() <-chan struct{} {
	c.mu.Lock()
	if c.done != nil {
		ch := c.done
		c.mu.Unlock()
		return ch
	}
	if c.owner.teardownDone.Load() || c.parent.Err() != nil {
		c.done = closedChan
		c.closed = true
		c.mu.Unlock()
		return closedChan
	}
	ch := make(chan struct{})
	c.done = ch
	c.mu.Unlock()

	closeOnce := func() {
		c.mu.Lock()
		if !c.closed {
			c.closed = true
			close(ch)
		}
		c.mu.Unlock()
	}

	cancelSrc := findUnwiredCancelParent(c.parent, c.owner)
	if cancelSrc == nil {
		cancelSrc = c.parent
	}
	stopParent := context.AfterFunc(cancelSrc, closeOnce)
	c.owner.onTeardown(func() {
		stopParent()
		closeOnce()
	})
	if c.owner.teardownDone.Load() || c.parent.Err() != nil {
		stopParent()
		closeOnce()
	}
	return ch
}

// findUnwiredCancelParent returns the nearest parent context whose cancellation
// is not already wired to dispose o (or an ancestor of o), or nil if no such
// cancellable parent exists.
func findUnwiredCancelParent(ctx context.Context, o *Owner) context.Context {
	for cur := ctx; cur != nil; {
		switch oc := cur.(type) {
		case *ownerContext:
			if oc.owner == o || isAncestorOwner(oc.owner, o) {
				// Root owners from NewRootContext already wire oc.parent.Done() -> oc.owner.Dispose(),
				// which cascades synchronously to o.Dispose().
				if oc.owner != nil && oc.owner.parent == nil {
					return nil
				}
				cur = oc.parent
				continue
			}
			return cur
		case *cancelOwnerContext:
			if oc.owner == o || isAncestorOwner(oc.owner, o) {
				return oc.parent
			}
			return cur
		default:
			if cur.Done() == nil {
				return nil
			}
			return cur
		}
	}
	return nil
}

// WithOwner returns a context.Context backed by o while preserving parent deadlines and values.
// If ctx carries an independent cancellable parent not already wired to o's root Owner,
// the returned context's Done channel closes when either that parent cancels or o disposes.
func WithOwner(ctx context.Context, o *Owner) context.Context {
	if o == nil {
		return ctx
	}
	if findUnwiredCancelParent(ctx, o) != nil {
		return &cancelOwnerContext{
			ownerContext: ownerContext{
				owner:  o,
				parent: ctx,
			},
		}
	}
	if o.inlineCtxUsed.CompareAndSwap(false, true) {
		o.inlineCtx.owner = o
		o.inlineCtx.parent = ctx
		return &o.inlineCtx
	}
	return &ownerContext{
		owner:  o,
		parent: ctx,
	}
}

// OwnerFromContext extracts the active *Owner from ctx, if any.
func OwnerFromContext(ctx context.Context) (*Owner, bool) {
	if ctx == nil {
		return nil, false
	}
	if oc, ok := ctx.(*ownerContext); ok {
		return oc.owner, oc.owner != nil
	}
	if coc, ok := ctx.(*cancelOwnerContext); ok {
		return coc.owner, coc.owner != nil
	}
	o, ok := ctx.Value(ownerContextKey{}).(*Owner)
	return o, ok && o != nil
}

// RuntimeFromContext extracts the active *Runtime from ctx, if any.
func RuntimeFromContext(ctx context.Context) (*Runtime, bool) {
	o, ok := OwnerFromContext(ctx)
	if !ok || o.rt == nil {
		return nil, false
	}
	return o.rt, true
}

func mustOwner(ctx context.Context) *Owner {
	o, ok := OwnerFromContext(ctx)
	if !ok {
		panic(errcode.New(errcode.RXNoOwner, "", nil))
	}
	return o
}

// OnCleanup registers fn to run when the Owner in ctx is disposed.
func OnCleanup(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	o, ok := OwnerFromContext(ctx)
	if !ok {
		panic(errcode.New(errcode.RXNoOwner, "", nil))
	}
	o.OnCleanup(fn)
}

// Batch defers reactive flushes on ctx's *Runtime until the outermost Batch exits.
func Batch(ctx context.Context, fn func()) {
	rt, _ := RuntimeFromContext(ctx)
	rt.Batch(fn)
}

// Flush synchronously drains all pending reactive updates on ctx's *Runtime.
func Flush(ctx context.Context) {
	rt, _ := RuntimeFromContext(ctx)
	rt.Flush()
}
