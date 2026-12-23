package router

import (
	"context"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/routerbridge"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func init() {
	routerbridge.Register(routerbridge.Hooks{
		SharedLayoutDepth: func(res any) int {
			r, _ := res.(*MatchResult)
			if r == nil {
				return 0
			}
			return r.sharedLayoutDepth
		},
		OuterLayoutOwner: func(res any) (*rx.Owner, bool) {
			r, _ := res.(*MatchResult)
			if r == nil {
				return nil, false
			}
			if r.outerLayoutOwner != nil {
				return r.outerLayoutOwner, true
			}
			if r.mountOwner != nil {
				return r.mountOwner, false
			}
			return nil, false
		},
		ApplyLayoutSlot: func(res any) bool {
			r, _ := res.(*MatchResult)
			return r.applyLayoutSlot()
		},
		RebuildFullLayout: func(res any, ctx context.Context) h.Node {
			r, _ := res.(*MatchResult)
			return r.rebuildFullLayout(ctx)
		},
		EnableLayoutOutlets: func(res any) {
			r, _ := res.(*MatchResult)
			if r != nil {
				r.wrapLayoutOutlets = true
			}
		},
		ResetLayouts: func(rc any) {
			c, _ := rc.(*Context)
			c.resetLayouts()
		},
		DisposeNewLayouts: func(res any) {
			r, _ := res.(*MatchResult)
			if r == nil || len(r.newLayoutFrames) == 0 {
				return
			}
			frames := r.newLayoutFrames
			r.newLayoutFrames = nil
			r.outerLayoutOwner = nil
			disposeLayoutFrames(frames)
		},
		SetOnReuseFocus: func(rc any, fn func()) {
			c, _ := rc.(*Context)
			c.setOnReuseFocus(fn)
		},
		ActiveGuard:                 activeGuard,
		WithPersistentLayoutContext: withPersistentLayoutContext,
	})
}

type inPersistentLayoutKey struct{}

type layoutSlotState struct {
	seq      uint64
	node     h.Node
	isLayout bool
}

type layoutFrame struct {
	id           uint64
	owner        *rx.Owner
	domOwner     *rx.Owner
	slot         *rx.Signal[layoutSlotState]
	outlet       h.Node
	outletMounts *atomic.Int32
	nextSeq      uint64
}

func makeLayoutOutlet(slot *rx.Signal[layoutSlotState], mounted *atomic.Int32) h.Node {
	return &view.SwitchNode{
		Outlet: true,
		OnOutletMount: func() func() {
			if mounted == nil {
				return nil
			}
			mounted.Add(1)
			return func() {
				mounted.Add(-1)
			}
		},
		OutletBranchContext: func(ctx context.Context) context.Context {
			if slot.Peek().isLayout {
				return withPersistentLayoutContext(ctx)
			}
			return withoutPersistentLayoutContext(ctx)
		},
		Eval: func(t view.TrackToken) (int, func(context.Context) view.Node) {
			tr, _ := t.(*rx.Track)
			st := slot.Get(tr)
			node := st.node
			if node == nil {
				node = h.None()
			}
			return int(st.seq), func(context.Context) view.Node {
				return node
			}
		},
	}
}

func makeStaticLayoutOutlet(node h.Node) h.Node {
	if node == nil {
		node = h.None()
	}
	return &view.SwitchNode{
		Outlet: true,
		Eval: func(_ view.TrackToken) (int, func(context.Context) view.Node) {
			return 1, func(context.Context) view.Node {
				return node
			}
		},
	}
}

// isPersistentLayoutContext reports whether ctx belongs to a persistent layout
// shell rather than a leaf route page.
func isPersistentLayoutContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(inPersistentLayoutKey{}).(bool)
	return v
}

func withPersistentLayoutContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, inPersistentLayoutKey{}, true)
}

func withoutPersistentLayoutContext(ctx context.Context) context.Context {
	if !isPersistentLayoutContext(ctx) {
		return ctx
	}
	return context.WithValue(ctx, inPersistentLayoutKey{}, false)
}

func commonLayoutPrefix(active []layoutFrame, nextIDs []uint64) int {
	n := len(active)
	if len(nextIDs) < n {
		n = len(nextIDs)
	}
	k := 0
	for k < n {
		if active[k].id == 0 || active[k].id != nextIDs[k] || active[k].owner == nil || active[k].owner.Disposed() {
			break
		}
		k++
	}
	return k
}

func disposeLayoutFrames(frames []layoutFrame) {
	for i := len(frames) - 1; i >= 0; i-- {
		if frames[i].domOwner != nil {
			frames[i].domOwner.Dispose()
		}
		if frames[i].owner != nil {
			frames[i].owner.Dispose()
		}
	}
}

// applyLayoutSlot swaps the innermost shared layout's outlet slot to display
// this MatchResult's rendered inner subtree. It returns false when no shared
// layout is active or when the target layout's outlet is no longer mounted
// (for example after an ErrorBoundary inside the layout caught a mount panic).
func (r *MatchResult) applyLayoutSlot() bool {
	if r == nil || r.slotFrame == nil || r.slotNode == nil {
		return false
	}
	frame := r.slotFrame
	if frame.outletMounts != nil && frame.outletMounts.Load() <= 0 {
		return false
	}
	node := r.slotNode
	frame.nextSeq++
	seq := frame.nextSeq
	frame.slot.Set(layoutSlotState{seq: seq, node: node, isLayout: r.slotIsLayout})
	return true
}

// rebuildFullLayout disposes any stale active layouts on r.Context and wraps
// r's already-rendered inner node in a fresh full layout chain without
// re-running the page function or loaders.
func (r *MatchResult) rebuildFullLayout(ctx context.Context) h.Node {
	if r == nil {
		return h.None()
	}
	live := r.Context.target()
	if live != nil {
		live.mu.Lock()
		old := live.activeLayouts
		live.activeLayouts = nil
		live.mu.Unlock()
		disposeLayoutFrames(old)
	}
	r.sharedLayoutDepth = 0
	r.slotFrame = nil
	r.slotIsLayout = false
	r.newLayoutFrames = nil
	r.outerLayoutOwner = nil
	inner := r.innerNode
	if inner == nil {
		inner = r.slotNode
	}
	if inner == nil {
		inner = r.node
	}
	if inner == nil {
		inner = h.None()
	}
	node := r.buildLayoutChain(ctx, r.Context, inner)
	r.slotNode = nil
	r.node = node
	if live != nil {
		live.mu.Lock()
		_ = r.preparePersistentLayoutCommitLocked(live)
		live.activeRootNode = node
		live.mu.Unlock()
	}
	return node
}

// setOnReuseFocus registers a callback run on same-pattern KeepAlive
// navigations that reuse the mounted view without calling onCommit, so
// WithA11yFocus still moves focus and announces the new page title.
func (c *Context) setOnReuseFocus(fn func()) {
	if c == nil {
		return
	}
	c = c.target()
	c.mu.Lock()
	c.onReuseFocus = fn
	c.mu.Unlock()
}

func (c *Context) runReuseFocus() {
	if c == nil {
		return
	}
	c = c.target()
	c.mu.Lock()
	fn := c.onReuseFocus
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// resetLayouts disposes all currently mounted persistent layout frames on c.
// Used when falling back from a failed hydration before remounting fresh.
func (c *Context) resetLayouts() {
	if c == nil {
		return
	}
	c = c.target()
	c.mu.Lock()
	old := c.activeLayouts
	c.activeLayouts = nil
	c.activeRootNode = nil
	c.mu.Unlock()
	disposeLayoutFrames(old)
}

func (c *Context) persistentLayoutsEnabled() bool {
	if c == nil {
		return false
	}
	c = c.target()
	c.mu.Lock()
	on := c.persistLayouts
	c.mu.Unlock()
	return on
}

func (c *Context) sharedLayoutPrefixLocked(nextIDs []uint64) int {
	if !c.persistLayouts || len(c.activeLayouts) == 0 || len(nextIDs) == 0 {
		return 0
	}
	return commonLayoutPrefix(c.activeLayouts, nextIDs)
}

func (r *MatchResult) preparePersistentLayoutCommitLocked(c *Context) (diverging []layoutFrame) {
	if !c.persistLayouts {
		return nil
	}
	shared := r.sharedLayoutDepth
	if shared > len(c.activeLayouts) {
		shared = len(c.activeLayouts)
	}
	if shared < len(c.activeLayouts) {
		diverging = append([]layoutFrame(nil), c.activeLayouts[shared:]...)
	}
	if len(r.newLayoutFrames) == 0 && shared == 0 {
		c.activeLayouts = nil
		r.slotFrame = nil
		return diverging
	}
	next := make([]layoutFrame, 0, shared+len(r.newLayoutFrames))
	next = append(next, c.activeLayouts[:shared]...)
	next = append(next, r.newLayoutFrames...)
	c.activeLayouts = next
	if shared > 0 {
		r.slotFrame = &c.activeLayouts[shared-1]
	} else {
		r.slotFrame = nil
	}
	return diverging
}

func (r *MatchResult) buildLayoutChain(ctx context.Context, rc *Context, inner h.Node) h.Node {
	if len(r.Layouts) == 0 {
		return inner
	}
	live := rc.target()
	persist := live != nil && live.persistentLayoutsEnabled()
	if !persist {
		node := inner
		for i := len(r.Layouts) - 1; i >= 0; i-- {
			if r.Layouts[i] != nil {
				outlet := node
				if r.wrapLayoutOutlets {
					outlet = makeStaticLayoutOutlet(node)
				}
				node = r.Layouts[i](ctx, rc, outlet)
				if node == nil {
					node = h.None()
				}
			}
		}
		return node
	}

	// Exclude nil LayoutFunc layers (e.g. Layout(nil, ..., WithLayoutError(...))
	// or route-level error/not-found slot entries) from the persistent layout
	// chain so they never create id=0 frames that break KeepAlive/prefix matching.
	nonNilCount := 0
	for _, fn := range r.Layouts {
		if fn != nil {
			nonNilCount++
		}
	}
	if nonNilCount == 0 {
		return inner
	}
	var layoutFns []LayoutFunc
	if nonNilCount == len(r.Layouts) {
		layoutFns = r.Layouts
	} else {
		layoutFns = make([]LayoutFunc, 0, nonNilCount)
		for _, fn := range r.Layouts {
			if fn != nil {
				layoutFns = append(layoutFns, fn)
			}
		}
	}

	// Determine how many outer layouts are reused from the currently active chain.
	shared := r.sharedLayoutDepth
	if shared > len(layoutFns) {
		shared = len(layoutFns)
	}
	r.sharedLayoutDepth = shared

	// Build new frames only for the non-shared suffix [shared..len(layoutFns)-1].
	var baseOwner *rx.Owner
	if shared > 0 {
		live.mu.Lock()
		if shared <= len(live.activeLayouts) {
			baseOwner = live.activeLayouts[shared-1].owner
		}
		live.mu.Unlock()
	}
	if baseOwner == nil {
		live.mu.Lock()
		hc := live.history
		live.mu.Unlock()
		if hc != nil && hc.ctx != nil {
			if rootOwner, ok := rx.OwnerFromContext(hc.ctx); ok && rootOwner != nil {
				baseOwner = rootOwner
			}
		}
	}
	if baseOwner == nil {
		if rootOwner, ok := rx.OwnerFromContext(ctx); ok && rootOwner != nil {
			baseOwner = rootOwner
		}
	}

	// Ensure layoutIDs aligns with layoutFns (guard against nil/short slice).
	getID := func(i int) uint64 {
		if i < len(r.layoutIDs) {
			return r.layoutIDs[i]
		}
		return 0
	}

	count := len(layoutFns) - shared
	var newFrames []layoutFrame
	if count > 0 {
		newFrames = make([]layoutFrame, count)
		parentOwner := baseOwner
		for k := 0; k < count; k++ {
			idx := shared + k
			var owner *rx.Owner
			if parentOwner != nil {
				owner = parentOwner.NewChild()
			}
			slot := rx.New(layoutSlotState{seq: 1})
			mounted := &atomic.Int32{}
			newFrames[k] = layoutFrame{
				id:           getID(idx),
				owner:        owner,
				slot:         slot,
				outlet:       makeLayoutOutlet(slot, mounted),
				outletMounts: mounted,
				nextSeq:      1,
			}
			parentOwner = owner
		}
		if newFrames[0].owner != nil {
			newFrames[0].domOwner = newFrames[0].owner.NewChild()
		}
	}

	node := inner
	built := false
	defer func() {
		if !built && len(newFrames) > 0 {
			disposeLayoutFrames(newFrames)
		}
	}()
	for k := count - 1; k >= 0; k-- {
		idx := shared + k
		frame := &newFrames[k]
		isLayoutChild := k < count-1
		frame.slot.Set(layoutSlotState{seq: 1, node: node, isLayout: isLayoutChild})
		fn := layoutFns[idx]
		if fn != nil {
			layoutCtx := withPersistentLayoutContext(ctx)
			if frame.owner != nil {
				layoutCtx = rx.WithOwner(layoutCtx, frame.owner)
			}
			node = fn(layoutCtx, rc, frame.outlet)
			if node == nil {
				node = h.None()
			}
		}
	}
	built = true

	r.newLayoutFrames = newFrames
	if shared == 0 && len(newFrames) > 0 {
		if newFrames[0].domOwner != nil {
			r.outerLayoutOwner = newFrames[0].domOwner
		} else {
			r.outerLayoutOwner = newFrames[0].owner
		}
	}
	if shared > 0 {
		r.slotNode = node
		r.slotIsLayout = count > 0
	}
	return node
}
