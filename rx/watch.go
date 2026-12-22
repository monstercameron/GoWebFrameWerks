package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// WatchSync creates an immediate, synchronous reactive computation bound to ctx's Owner.
// Unlike Effect (which runs post-mount with a fresh child effCtx and is skipped during SSR),
// WatchSync executes immediately during render/mount and re-runs synchronously in
// deterministic (ownerDepth, creationID) order whenever its tracked dependencies change.
func WatchSync(ctx context.Context, fn func(t *Track)) {
	if fn == nil {
		return
	}
	watchWithOwner(mustOwner(ctx), fn)
}

func (rt *Runtime) finishWatch(c *compNode) {
	c.gen++
	panicked := !c.watchDone
	rt.mu.Lock()
	rt.evaluating--
	c.executing = false
	if !panicked && c.state == stateClean {
		if rt.evaluating > 0 || rt.batchDepth > 0 || rt.flushing ||
			(rt.queue.len() == 0 && len(rt.inbox) == 0 && len(rt.foreignDirty) == 0 && !rt.didFlush) {
			rt.mu.Unlock()
			return
		}
	}
	defer rt.unlockAndNotify()
	if c.state == stateDisposed {
		c.gen++
		rt.mu.Unlock()
		func() {
			defer rt.mu.Lock()
			c.finishDispose()
		}()
		if rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
			rt.flushLocked()
		}
		return
	}
	if !panicked && c.state != stateClean && !c.inQueue {
		c.inQueue = true
		rt.queue.push(c)
	}
	if rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
		rt.flushLocked()
	}
}

// watchWithOwner creates a synchronous reactive computation bound directly to owner,
// skipping context-chain lookup when the caller already holds *Owner.
func watchWithOwner(owner *Owner, fn func(t *Track)) {
	if fn == nil {
		return
	}
	if owner == nil {
		panic(errcode.New(errcode.RXNoOwner, "", nil))
	}
	if owner.Disposed() {
		return
	}
	rt := owner.rt
	rt.mu.Lock()
	if owner.disposed.Load() {
		rt.mu.Unlock()
		return
	}
	c := rt.allocCompLocked()
	c.rt = rt
	c.owner = owner
	c.ownerDepth = owner.depth
	c.creationID = rt.nextCreationID()
	c.state = stateClean
	c.runFn = fn
	c.nextOwnerComp = owner.compsHead
	owner.compsHead = c
	c.executing = true
	rt.evaluating++
	rt.mu.Unlock()

	c.gen++
	var t *Track
	if isProduction {
		c.inlineTrack = Track{
			node:  c,
			owner: owner,
			rt:    rt,
			gen:   c.gen,
		}
		t = &c.inlineTrack
	} else {
		t = &Track{
			node:  c,
			owner: owner,
			rt:    rt,
			gen:   c.gen,
		}
	}
	c.watchDone = false
	defer rt.finishWatch(c)
	if devhook.Enabled {
		// The first run does not pass through runCompLocked, so the component inspector counts it here.
		startMs := devhook.NowMs()
		fn(t)
		recordCompRun(c, startMs, max(devhook.NowMs()-startMs, 0))
	} else {
		fn(t)
	}
	c.watchDone = true
}

// Effect schedules a post-mount reactive side effect bound to ctx's Owner.
// Unlike WatchSync (which runs immediately and synchronously), Effect is deferred
// until mount completes, skipped during SSR, and receives a fresh child Owner context
// (effCtx) whose previous run is disposed before the next run and upon parent disposal.
func Effect(ctx context.Context, fn func(effCtx context.Context, t *Track)) {
	if fn == nil {
		return
	}
	o := mustOwner(ctx)
	if o.Disposed() {
		return
	}
	rt := o.rt
	var effOwner atomicPointer[Owner]

	rt.mu.Lock()
	defer rt.unlockAndNotify()
	if o.disposed.Load() {
		return
	}
	c := rt.allocCompLocked()
	c.rt = rt
	c.owner = o
	c.ownerDepth = o.depth
	c.creationID = rt.nextCreationID()
	c.state = stateDirty
	if isProduction {
		c.inlineTrack = Track{
			node:  c,
			owner: o,
			rt:    rt,
		}
	}
	c.runFn = func(t *Track) {
		if prev := effOwner.Swap(nil); prev != nil {
			prev.Dispose()
		}
		next := NewChildOwner(o)
		effOwner.Store(next)
		if o.Disposed() {
			if cur := effOwner.Swap(nil); cur != nil {
				cur.Dispose()
			}
			return
		}
		effCtx := WithOwner(ctx, next)
		// The Enabled guard is a constant false without -tags fwdev, so the closure is dead
		// code and production builds keep their bytes; TasksEnabled skips it in fwdev builds
		// that install no runner (native tests).
		if devhook.Enabled && devhook.TasksEnabled() {
			devhook.RunTask("effect", "", func() { fn(effCtx, t) })
		} else {
			fn(effCtx, t)
		}
	}
	o.cleanups = append(o.cleanups, func() {
		if prev := effOwner.Swap(nil); prev != nil {
			prev.Dispose()
		}
	})
	c.nextOwnerComp = o.compsHead
	o.compsHead = c
	if rt.deferEffects {
		rt.deferred = append(rt.deferred, c)
		return
	}
	if rt.batchDepth > 0 || rt.flushing || rt.evaluating > 0 {
		if !c.inQueue {
			c.inQueue = true
			rt.queue.push(c)
		}
		return
	}
	if !c.inQueue {
		c.inQueue = true
		rt.queue.push(c)
	}
	rt.flushLocked()
}
