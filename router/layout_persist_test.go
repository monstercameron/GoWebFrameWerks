package router

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/routerbridge"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestLayoutPersistBridgeHooksAndNilGuards(t *testing.T) {
	if got := routerbridge.SharedLayoutDepth(nil); got != 0 {
		t.Fatalf("SharedLayoutDepth(nil) = %d, want 0", got)
	}
	if owner, isLayout := routerbridge.OuterLayoutOwner(nil); owner != nil || isLayout {
		t.Fatalf("OuterLayoutOwner(nil) = (%v, %v), want (nil, false)", owner, isLayout)
	}
	if routerbridge.ApplyLayoutSlot(nil) {
		t.Fatalf("ApplyLayoutSlot(nil) = true, want false")
	}
	if got := routerbridge.RebuildFullLayout(nil, context.Background()); got == nil {
		t.Fatalf("RebuildFullLayout(nil) returned nil, want h.None()")
	}
	routerbridge.EnableLayoutOutlets(nil)
	routerbridge.ResetLayouts(nil)
	routerbridge.DisposeNewLayouts(nil)
	routerbridge.SetOnReuseFocus(nil, nil)
	if routerbridge.ActiveGuard(context.Background()) != nil {
		t.Fatalf("ActiveGuard(bg) != nil")
	}

	// OuterLayoutOwner distinguishes layout owner from leaf mount owner.
	ctx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()
	layoutOwn := rootOwner.NewChild()
	mountOwn := rootOwner.NewChild()

	res := &MatchResult{
		sharedLayoutDepth: 2,
		outerLayoutOwner:  layoutOwn,
		mountOwner:        mountOwn,
	}
	if got := routerbridge.SharedLayoutDepth(res); got != 2 {
		t.Fatalf("SharedLayoutDepth = %d, want 2", got)
	}
	if got, isLayout := routerbridge.OuterLayoutOwner(res); got != layoutOwn || !isLayout {
		t.Fatalf("OuterLayoutOwner(layout) = (%v, %v), want (%v, true)", got, isLayout, layoutOwn)
	}
	res.outerLayoutOwner = nil
	if got, isLayout := routerbridge.OuterLayoutOwner(res); got != mountOwn || isLayout {
		t.Fatalf("OuterLayoutOwner(mount) = (%v, %v), want (%v, false)", got, isLayout, mountOwn)
	}
	res.mountOwner = nil
	if got, isLayout := routerbridge.OuterLayoutOwner(res); got != nil || isLayout {
		t.Fatalf("OuterLayoutOwner(none) = (%v, %v), want (nil, false)", got, isLayout)
	}

	// EnableLayoutOutlets sets wrapLayoutOutlets.
	routerbridge.EnableLayoutOutlets(res)
	if !res.wrapLayoutOutlets {
		t.Fatalf("EnableLayoutOutlets did not set wrapLayoutOutlets")
	}

	// DisposeNewLayouts disposes uncommitted frames and clears fields.
	fOwn := rootOwner.NewChild()
	fDom := fOwn.NewChild()
	disposed := 0
	fOwn.OnCleanup(func() { disposed++ })
	fDom.OnCleanup(func() { disposed++ })
	res.newLayoutFrames = []layoutFrame{{id: 1, owner: fOwn, domOwner: fDom}}
	res.outerLayoutOwner = fDom
	routerbridge.DisposeNewLayouts(res)
	if disposed != 2 || len(res.newLayoutFrames) != 0 || res.outerLayoutOwner != nil {
		t.Fatalf("DisposeNewLayouts: disposed=%d frames=%d outer=%v", disposed, len(res.newLayoutFrames), res.outerLayoutOwner)
	}
	// Calling again is a no-op.
	routerbridge.DisposeNewLayouts(res)

	// Persistent layout context helpers.
	if isPersistentLayoutContext(nil) {
		t.Fatalf("isPersistentLayoutContext(nil) = true")
	}
	if isPersistentLayoutContext(ctx) {
		t.Fatalf("plain ctx should not be persistent layout context")
	}
	if withoutPersistentLayoutContext(ctx) != ctx {
		t.Fatalf("withoutPersistentLayoutContext on plain ctx should return ctx unchanged")
	}
	lCtx := routerbridge.WithPersistentLayoutContext(ctx)
	if !isPersistentLayoutContext(lCtx) {
		t.Fatalf("WithPersistentLayoutContext did not set marker")
	}
	if isPersistentLayoutContext(withoutPersistentLayoutContext(lCtx)) {
		t.Fatalf("withoutPersistentLayoutContext did not clear marker")
	}
}

func TestLayoutOutletsAndHelpers(t *testing.T) {
	// makeStaticLayoutOutlet with nil and non-nil node.
	staticNil := makeStaticLayoutOutlet(nil).(*view.SwitchNode)
	if !staticNil.Outlet {
		t.Fatalf("static outlet should mark Outlet=true")
	}
	k, build := staticNil.Eval(nil)
	if k != 1 || build == nil || build(context.Background()) == nil {
		t.Fatalf("staticNil.Eval returned k=%d buildNil=%v", k, build == nil)
	}
	inner := h.Span(h.T("ok"))
	staticVal := makeStaticLayoutOutlet(inner).(*view.SwitchNode)
	_, build = staticVal.Eval(nil)
	if build(context.Background()) != inner {
		t.Fatalf("staticVal.Eval did not return inner node")
	}

	// makeLayoutOutlet mount/unmount, OutletBranchContext, and Eval.
	slot := rx.New(layoutSlotState{seq: 1, node: nil, isLayout: true})
	var mounted atomic.Int32
	sw := makeLayoutOutlet(slot, &mounted).(*view.SwitchNode)
	if !sw.Outlet {
		t.Fatalf("dynamic outlet should mark Outlet=true")
	}
	unmount := sw.OnOutletMount()
	if mounted.Load() != 1 {
		t.Fatalf("mounted = %d, want 1", mounted.Load())
	}
	branchCtx := sw.OutletBranchContext(context.Background())
	if !isPersistentLayoutContext(branchCtx) {
		t.Fatalf("OutletBranchContext with isLayout=true should mark layout context")
	}
	slot.Set(layoutSlotState{seq: 2, node: inner, isLayout: false})
	branchCtx = sw.OutletBranchContext(withPersistentLayoutContext(context.Background()))
	if isPersistentLayoutContext(branchCtx) {
		t.Fatalf("OutletBranchContext with isLayout=false should clear layout context")
	}
	seq, build := sw.Eval(rx.Untracked())
	if seq != 2 || build(context.Background()) != inner {
		t.Fatalf("outlet Eval got seq=%d", seq)
	}
	slot.Set(layoutSlotState{seq: 3, node: nil, isLayout: false})
	seq, build = sw.Eval(rx.Untracked())
	if seq != 3 || build(context.Background()) == nil {
		t.Fatalf("outlet Eval nil node should yield h.None()")
	}
	unmount()
	if mounted.Load() != 0 {
		t.Fatalf("mounted after unmount = %d, want 0", mounted.Load())
	}

	// Nil mounted counter path.
	swNilMounted := makeLayoutOutlet(slot, nil).(*view.SwitchNode)
	if fn := swNilMounted.OnOutletMount(); fn != nil {
		t.Fatalf("expected nil unmount func when mounted counter is nil")
	}

	// commonLayoutPrefix edge cases.
	_, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()
	liveOwn := rootOwner.NewChild()
	deadOwn := rootOwner.NewChild()
	deadOwn.Dispose()
	if got := commonLayoutPrefix([]layoutFrame{{id: 0, owner: liveOwn}}, []uint64{0}); got != 0 {
		t.Fatalf("id=0 should not match, got %d", got)
	}
	if got := commonLayoutPrefix([]layoutFrame{{id: 1, owner: liveOwn}, {id: 2, owner: deadOwn}}, []uint64{1, 2}); got != 1 {
		t.Fatalf("disposed owner should stop prefix, got %d", got)
	}
	if got := commonLayoutPrefix([]layoutFrame{{id: 1, owner: liveOwn}, {id: 2, owner: liveOwn}}, []uint64{1}); got != 1 {
		t.Fatalf("shorter nextIDs should bound prefix, got %d", got)
	}
	if got := commonLayoutPrefix([]layoutFrame{{id: 1, owner: liveOwn}}, []uint64{1, 2}); got != 1 {
		t.Fatalf("shorter active should bound prefix, got %d", got)
	}
	if got := commonLayoutPrefix([]layoutFrame{{id: 1, owner: liveOwn}}, []uint64{9}); got != 0 {
		t.Fatalf("mismatch should return 0, got %d", got)
	}

	// Context nil receivers for layout helpers.
	var nilCtx *Context
	if nilCtx.persistentLayoutsEnabled() {
		t.Fatalf("nilCtx.persistentLayoutsEnabled() = true")
	}
	nilCtx.setOnReuseFocus(func() {})
	nilCtx.runReuseFocus()
	nilCtx.resetLayouts()
}

func TestApplyLayoutSlotRebuildAndResetLayouts(t *testing.T) {
	ctx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	var shellBuilds, shellDisposed int
	shell := func(lctx context.Context, _ *Context, outlet h.Node) h.Node {
		shellBuilds++
		rx.OnCleanup(lctx, func() { shellDisposed++ })
		return h.Div(h.ID("shell"), outlet)
	}

	mux := New()
	mux.Layout(shell, func(r *Mux) {
		r.Handle("/a", func(context.Context, *Context) h.Node {
			return h.P(h.T("a"))
		})
		r.Handle("/b", func(context.Context, *Context) h.Node {
			return h.P(h.T("b"))
		})
	})

	rc := mux.Bind(ctx, "/a", nil)
	resA, err := mux.Resolve(ctx, "/a")
	if err != nil {
		t.Fatalf("resolve /a: %v", err)
	}
	resA.Context = rc.newRequestScope(resA.Location)
	if _, err := resA.Render(rx.WithOwner(ctx, resA.pageOwner)); err != nil {
		t.Fatalf("render /a: %v", err)
	}
	// Commit /a via Bind context so activeLayouts is populated.
	rc.CommitMatch(resA)
	if len(rc.activeLayouts) != 1 {
		t.Fatalf("activeLayouts len = %d, want 1", len(rc.activeLayouts))
	}

	// Simulate /b sharing layout with /a.
	resB, err := mux.Resolve(ctx, "/b")
	if err != nil {
		t.Fatalf("resolve /b: %v", err)
	}
	resB.Context = rc.newRequestScope(resB.Location)
	rc.mu.Lock()
	resB.sharedLayoutDepth = rc.sharedLayoutPrefixLocked(resB.layoutIDs)
	rc.mu.Unlock()
	if resB.sharedLayoutDepth != 1 {
		t.Fatalf("sharedLayoutDepth = %d, want 1", resB.sharedLayoutDepth)
	}
	if _, err := resB.Render(ctx); err != nil {
		t.Fatalf("render /b: %v", err)
	}
	rc.CommitMatch(resB)

	// Unmounted outlet causes ApplyLayoutSlot to return false.
	if routerbridge.ApplyLayoutSlot(resB) {
		t.Fatalf("ApplyLayoutSlot should return false when outletMounts == 0")
	}
	// Mount outlet and verify slot swaps.
	frame := resB.slotFrame
	unmount := frame.outlet.(*view.SwitchNode).OnOutletMount()
	defer unmount()
	if !routerbridge.ApplyLayoutSlot(resB) {
		t.Fatalf("ApplyLayoutSlot should return true when outlet is mounted")
	}
	if got := frame.slot.Peek().seq; got != 2 {
		t.Fatalf("slot seq = %d, want 2", got)
	}

	// RebuildFullLayout disposes stale layout and builds a fresh shell without re-running page.
	rebuilt := routerbridge.RebuildFullLayout(resB, ctx)
	if rebuilt == nil {
		t.Fatalf("RebuildFullLayout returned nil")
	}
	if shellDisposed != 1 || shellBuilds != 2 {
		t.Fatalf("after RebuildFullLayout: shellDisposed=%d shellBuilds=%d, want 1,2", shellDisposed, shellBuilds)
	}

	// RebuildFullLayout fallback chain: slotNode, node, h.None().
	rSlot := &MatchResult{Context: rc, slotNode: h.Span(h.T("slot"))}
	if routerbridge.RebuildFullLayout(rSlot, ctx) == nil {
		t.Fatalf("RebuildFullLayout(slotNode) returned nil")
	}
	rNode := &MatchResult{Context: rc, node: h.Span(h.T("node"))}
	if routerbridge.RebuildFullLayout(rNode, ctx) == nil {
		t.Fatalf("RebuildFullLayout(node) returned nil")
	}
	rEmpty := &MatchResult{Context: rc}
	if routerbridge.RebuildFullLayout(rEmpty, ctx) == nil {
		t.Fatalf("RebuildFullLayout(empty) returned nil")
	}

	// ResetLayouts disposes active layouts and clears activeRootNode.
	resReset, err := mux.Resolve(ctx, "/a")
	if err != nil {
		t.Fatalf("resolve reset: %v", err)
	}
	resReset.Context = rc.newRequestScope(resReset.Location)
	if _, err := resReset.Render(ctx); err != nil {
		t.Fatalf("render reset: %v", err)
	}
	rc.CommitMatch(resReset)
	beforeReset := shellDisposed
	routerbridge.ResetLayouts(rc)
	if shellDisposed != beforeReset+1 || len(rc.activeLayouts) != 0 || rc.activeRootNode != nil {
		t.Fatalf("ResetLayouts failed: disposed=%d (before %d) activeLayouts=%d rootNode=%v",
			shellDisposed, beforeReset, len(rc.activeLayouts), rc.activeRootNode)
	}
}

func TestBuildLayoutChainBranchesAndPanicCleanup(t *testing.T) {
	ctx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	// Non-persistent mode with wrapLayoutOutlets, nil layout, and layout returning nil.
	rcPlain := NewContext(New(), Location{Path: "/"})
	rNonPersist := &MatchResult{
		Context: rcPlain,
		Layouts: []LayoutFunc{
			nil,
			func(_ context.Context, _ *Context, outlet h.Node) h.Node {
				sw, ok := outlet.(*view.SwitchNode)
				if !ok || !sw.Outlet {
					t.Fatalf("expected static layout outlet when wrapLayoutOutlets=true")
				}
				return nil
			},
		},
		wrapLayoutOutlets: true,
	}
	if got := rNonPersist.buildLayoutChain(ctx, rcPlain, h.T("leaf")); got == nil {
		t.Fatalf("expected h.None() when layout returns nil")
	}

	// Persistent mode with all nil layouts returns inner unchanged.
	mux := New()
	rcPersist := mux.Bind(ctx, "/", nil)
	leaf := h.Span(h.T("leaf"))
	rAllNil := &MatchResult{Context: rcPersist, Layouts: []LayoutFunc{nil, nil}}
	if got := rAllNil.buildLayoutChain(ctx, rcPersist, leaf); got != leaf {
		t.Fatalf("all-nil persistent layouts should return inner unchanged")
	}

	// Persistent mode with mixed nil/non-nil, short layoutIDs, nested layouts,
	// nil return, and fallback baseOwner from ctx (no history.ctx).
	rcNoHist := NewContext(mux, Location{Path: "/"})
	rcNoHist.persistLayouts = true
	var l1Disposed, l2Disposed int
	rMixed := &MatchResult{
		Context:   rcNoHist,
		layoutIDs: []uint64{10}, // intentionally shorter than non-nil count (2)
		Layouts: []LayoutFunc{
			nil,
			func(lctx context.Context, _ *Context, outlet h.Node) h.Node {
				rx.OnCleanup(lctx, func() { l1Disposed++ })
				return h.Div(outlet)
			},
			func(lctx context.Context, _ *Context, _ h.Node) h.Node {
				rx.OnCleanup(lctx, func() { l2Disposed++ })
				return nil
			},
		},
	}
	if got := rMixed.buildLayoutChain(ctx, rcNoHist, leaf); got == nil {
		t.Fatalf("expected h.None() when outer layout returns nil")
	}
	if len(rMixed.newLayoutFrames) != 2 || rMixed.newLayoutFrames[1].id != 0 {
		t.Fatalf("unexpected frames: %+v", rMixed.newLayoutFrames)
	}
	disposeLayoutFrames(rMixed.newLayoutFrames)
	if l1Disposed != 1 || l2Disposed != 1 {
		t.Fatalf("expected both frames disposed, got %d,%d", l1Disposed, l2Disposed)
	}

	// Shared layout prefix with nested new layout sets slotIsLayout=true.
	rOuter := &MatchResult{
		Context:   rcPersist,
		layoutIDs: []uint64{100},
		Layouts: []LayoutFunc{
			func(_ context.Context, _ *Context, outlet h.Node) h.Node { return h.Div(outlet) },
		},
	}
	_ = rOuter.buildLayoutChain(ctx, rcPersist, leaf)
	rcPersist.CommitMatch(rOuter)
	rInner := &MatchResult{
		Context:           rcPersist,
		layoutIDs:         []uint64{100, 200},
		sharedLayoutDepth: 5, // intentionally > len(layoutFns) to cover clamping
		Layouts: []LayoutFunc{
			func(_ context.Context, _ *Context, outlet h.Node) h.Node { return h.Div(outlet) },
			func(_ context.Context, _ *Context, outlet h.Node) h.Node { return h.Section(outlet) },
		},
	}
	_ = rInner.buildLayoutChain(ctx, rcPersist, leaf)
	if rInner.sharedLayoutDepth != 2 || rInner.slotIsLayout {
		// Clamped to 2, count=0.
		t.Fatalf("clamped sharedLayoutDepth=%d slotIsLayout=%v, want 2,false", rInner.sharedLayoutDepth, rInner.slotIsLayout)
	}

	// Layout panic disposes all newly built frames via defer.
	var panickedFrameDisposed int
	rPanic := &MatchResult{
		Context:   rcNoHist,
		layoutIDs: []uint64{11, 12},
		Layouts: []LayoutFunc{
			func(lctx context.Context, _ *Context, outlet h.Node) h.Node {
				rx.OnCleanup(lctx, func() { panickedFrameDisposed++ })
				panic("layout-boom")
			},
			func(lctx context.Context, _ *Context, outlet h.Node) h.Node {
				rx.OnCleanup(lctx, func() { panickedFrameDisposed++ })
				return h.Div(outlet)
			},
		},
	}
	func() {
		defer func() { _ = recover() }()
		_ = rPanic.buildLayoutChain(ctx, rcNoHist, leaf)
	}()
	if panickedFrameDisposed != 2 {
		t.Fatalf("panicked buildLayoutChain disposed %d frames, want 2", panickedFrameDisposed)
	}

	// preparePersistentLayoutCommitLocked when persistLayouts=false or empty.
	if got := rNonPersist.preparePersistentLayoutCommitLocked(rcPlain); got != nil {
		t.Fatalf("expected nil diverging when persistLayouts=false")
	}
	rcPersist.mu.Lock()
	rClear := &MatchResult{sharedLayoutDepth: 0}
	div := rClear.preparePersistentLayoutCommitLocked(rcPersist)
	rcPersist.mu.Unlock()
	if len(div) != 1 || rcPersist.activeLayouts != nil || rClear.slotFrame != nil {
		t.Fatalf("expected diverging=[1] and cleared activeLayouts")
	}
	disposeLayoutFrames(div)
}

func TestKeepAliveCommitMatchReuseEvictionAndFocus(t *testing.T) {
	ctx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	var (
		reuseFocusCalls int
		aBuilds         int
		bBuilds         int
		allowA          atomic.Bool
		disposedA       atomic.Int32
		disposedC       atomic.Int32
	)
	allowA.Store(true)

	shell := func(_ context.Context, _ *Context, outlet h.Node) h.Node {
		return h.Div(h.ID("shell"), outlet)
	}

	mux := New(WithKeepAliveCache(KeepAliveMax(1), KeepAliveInclude("/a/{id}", "/c", "/d")))
	mux.Layout(shell, func(r *Mux) {
		r.Handle("/a/{id}", func(pctx context.Context, _ *Context) h.Node {
			aBuilds++
			rx.OnCleanup(pctx, func() { disposedA.Add(1) })
			if g := routerbridge.ActiveGuard(pctx); g == nil {
				t.Errorf("ActiveGuard during /a render should be non-nil")
			}
			return h.Main(h.ID("a"))
		}, KeepAlive(), WithGuard(func(context.Context, *Context) GuardResult {
			if allowA.Load() {
				return Allow()
			}
			return Deny(errors.New("denied"))
		}))
		r.Handle("/b", func(pctx context.Context, _ *Context) h.Node {
			bBuilds++
			if g := routerbridge.ActiveGuard(pctx); g != nil {
				t.Errorf("ActiveGuard on non-KeepAlive route should be nil")
			}
			return h.Main(h.ID("b"))
		})
	})
	mux.Handle("/c", func(pctx context.Context, _ *Context) h.Node {
		rx.OnCleanup(pctx, func() { disposedC.Add(1) })
		return h.Main(h.ID("c"))
	}, KeepAlive())
	mux.Handle("/d", func(context.Context, *Context) h.Node {
		return h.Main(h.ID("d"))
	}, KeepAlive())
	mux.Handle("/e", func(context.Context, *Context) h.Node {
		return h.Main(h.ID("e"))
	})

	rc := mux.Bind(ctx, "/a/1", nil)
	routerbridge.SetOnReuseFocus(rc, func() { reuseFocusCalls++ })

	// Commit /a/1 via CommitMatch (covers kaCommitMatch with layout).
	resA, err := mux.Resolve(ctx, "/a/1")
	if err != nil {
		t.Fatalf("resolve /a/1: %v", err)
	}
	resA.Context = rc.newRequestScope(resA.Location)
	resA.pageOwner = rootOwner.NewChild()
	if _, err := resA.Render(rx.WithOwner(ctx, resA.pageOwner)); err != nil {
		t.Fatalf("render /a/1: %v", err)
	}
	rc.CommitMatch(resA)
	if g := routerbridge.ActiveGuard(WithContext(ctx, rc)); g == nil || !g() {
		t.Fatalf("ActiveGuard after committing /a/1 should be active")
	}

	// Same-pattern KeepAlive reuse triggers onReuseFocus.
	rc.Navigate("/a/2")
	if reuseFocusCalls != 1 {
		t.Fatalf("reuseFocusCalls = %d, want 1", reuseFocusCalls)
	}
	if aBuilds != 1 {
		t.Fatalf("aBuilds = %d, want 1 (reused)", aBuilds)
	}

	// Navigate to /b inside same layout: /a stays cached and inactive.
	rc.Navigate("/b")
	if g := routerbridge.ActiveGuard(WithContext(ctx, rc)); g != nil {
		t.Fatalf("ActiveGuard on /b should be nil")
	}

	// Guard denial evicts cached /a and falls through to denied navigation.
	allowA.Store(false)
	rc.Navigate("/a/3")
	if disposedA.Load() != 1 {
		t.Fatalf("disposedA after guard deny = %d, want 1", disposedA.Load())
	}

	// Re-allow /a, enter /a/4, then leave layout to /c (layout-less KeepAlive).
	// Diverging layout evicts /a.
	allowA.Store(true)
	rc.Navigate("/a/4")
	rc.Navigate("/c")
	if disposedA.Load() != 2 {
		t.Fatalf("disposedA after leaving layout to /c = %d, want 2", disposedA.Load())
	}

	// /c -> /d -> /e exercises KeepAlive cache LRU eviction (KeepAliveMax(1)).
	rc.Navigate("/d")
	rc.Navigate("/e")
	if disposedC.Load() != 1 {
		t.Fatalf("disposedC after LRU eviction = %d, want 1", disposedC.Load())
	}

	// Direct kaCommitMatch for layout-less KeepAlive (domOwner creation) and non-KeepAlive.
	resC, err := mux.Resolve(ctx, "/c")
	if err != nil {
		t.Fatalf("resolve /c: %v", err)
	}
	resC.Context = rc.newRequestScope(resC.Location)
	resC.pageOwner = rootOwner.NewChild()
	if _, err := resC.Render(rx.WithOwner(ctx, resC.pageOwner)); err != nil {
		t.Fatalf("render /c: %v", err)
	}
	rc.CommitMatch(resC)
	resE, err := mux.Resolve(ctx, "/e")
	if err != nil {
		t.Fatalf("resolve /e: %v", err)
	}
	resE.Context = rc.newRequestScope(resE.Location)
	resE.pageOwner = rootOwner.NewChild()
	if _, err := resE.Render(rx.WithOwner(ctx, resE.pageOwner)); err != nil {
		t.Fatalf("render /e: %v", err)
	}
	rc.CommitMatch(resE)

	// Direct kaCommitMatch with nil owner/lc branches.
	kaCommitMatch(rc, &MatchResult{KeepAlive: true, Location: Location{Pattern: "/ka-nil"}}, nil, nil)
	kaCommitMatch(rc, &MatchResult{KeepAlive: false, Location: Location{Pattern: "/plain"}}, nil, nil)

	// Verify routeLifecycle.isActive on nil receiver and across lifecycle states.
	var nilLC *routeLifecycle
	if !nilLC.isActive() {
		t.Fatalf("nilLC.isActive() = false, want true")
	}
	lc := newRouteLifecycle(rootOwner.NewChild(), true)
	if lc.isActive() {
		t.Fatalf("new lc should start inactive")
	}
	lc.activate()
	if !lc.isActive() {
		t.Fatalf("activated lc should be active")
	}
	lc.clear()
	if lc.isActive() {
		t.Fatalf("cleared lc should be inactive")
	}

	// Verify matchDoubleStar and saveScrollBeforeSwap.
	if !matchDoubleStar("**", "/a/b") || !matchDoubleStar("/a/**/d", "/a/b/c/d") || !matchDoubleStar("/a/**", "/a/b") || !matchDoubleStar("/a/b", "/a/b") || matchDoubleStar("/x/**", "/a/b") || !matchDoubleStar("/a/**/b", "/a/b") {
		t.Fatalf("matchDoubleStar failed expectations")
	}
	if !matchGlob("/a/**/c", "/a/b/c") {
		t.Fatalf("matchGlob double-star failed")
	}
	var hc historyController
	hc.saveScrollBeforeSwap()
}

func TestKeepAliveStaleLayoutReuseAndModalDomOwners(t *testing.T) {
	ctx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	var (
		shellLive       int
		modalLayoutLive int
		homeDisposed    int
	)
	shell := func(lctx context.Context, _ *Context, outlet h.Node) h.Node {
		shellLive++
		rx.OnCleanup(lctx, func() { shellLive-- })
		return h.Div(h.ID("shell"), outlet)
	}
	modalLayout := func(lctx context.Context, _ *Context, outlet h.Node) h.Node {
		modalLayoutLive++
		rx.OnCleanup(lctx, func() { modalLayoutLive-- })
		return h.Section(h.ID("modal-layout"), outlet)
	}

	mux := New()
	mux.ErrorPage(func(_ context.Context, _ *Context, err error) h.Node {
		return h.Main(h.ID("err"), h.T(err.Error()))
	})
	mux.NotFound(func(_ context.Context, _ *Context) h.Node {
		return h.Main(h.ID("nf"), h.T("nf"))
	})
	mux.Layout(shell, func(r *Mux) {
		r.Handle("/home", func(pctx context.Context, _ *Context) h.Node {
			rx.OnCleanup(pctx, func() { homeDisposed++ })
			return h.Main(h.ID("home"))
		}, KeepAlive())
		r.Handle("/other", func(context.Context, *Context) h.Node {
			return h.Main(h.ID("other"))
		})
		r.Handle("/err", func(context.Context, *Context) h.Node {
			panic(errors.New("layout-err"))
		})
		r.Handle("/nf", func(pctx context.Context, _ *Context) h.Node {
			TriggerNotFound(pctx)
			return h.Main(h.ID("never"))
		})
	})
	mux.Layout(modalLayout, func(r *Mux) {
		r.Handle("/m1", func(context.Context, *Context) h.Node {
			return h.Div(h.ID("m1"))
		}, AsModalFrom("/home", "/other", "/user%20name/{id}"))
		r.Handle("/m2", func(context.Context, *Context) h.Node {
			return h.Div(h.ID("m2"))
		}, AsModalFrom("/home", "/other"))
	})
	mux.Handle("/bare", func(context.Context, *Context) h.Node {
		return h.Main(h.ID("bare"))
	})

	rc := mux.Bind(ctx, "/home", nil)
	resHome, err := mux.Resolve(ctx, "/home")
	if err != nil {
		t.Fatalf("resolve /home: %v", err)
	}
	resHome.Context = rc.newRequestScope(resHome.Location)
	resHome.pageOwner = rootOwner.NewChild()
	if _, err := resHome.Render(rx.WithOwner(ctx, resHome.pageOwner)); err != nil {
		t.Fatalf("render /home: %v", err)
	}
	rc.CommitMatch(resHome)
	if shellLive != 1 {
		t.Fatalf("shellLive = %d, want 1", shellLive)
	}

	// Open modal m1 over KeepAlive /home inside shared layout, replace with m2, then dismiss.
	rc.Navigate("/m1")
	if !rc.IsModal(rx.Untracked()) || rc.ModalBackgroundPath(rx.Untracked()) != "/home" {
		t.Fatalf("expected /m1 modal over /home")
	}
	if shellLive != 1 || modalLayoutLive != 1 {
		t.Fatalf("m1 open: shellLive=%d modalLayoutLive=%d, want 1,1", shellLive, modalLayoutLive)
	}
	rc.Navigate("/m2", WithReplace())
	if modalLayoutLive != 1 {
		t.Fatalf("m2 replace: modalLayoutLive=%d, want 1", modalLayoutLive)
	}
	rc.DismissModal()
	if rc.IsModal(rx.Untracked()) || shellLive != 1 || modalLayoutLive != 0 || homeDisposed != 0 {
		t.Fatalf("after DismissModal: modal=%v shell=%d modalLayout=%d homeDisposed=%d",
			rc.IsModal(rx.Untracked()), shellLive, modalLayoutLive, homeDisposed)
	}

	// Open modal and leave directly to /bare (non-modal, non-layout route).
	rc.Navigate("/m1")
	rc.Navigate("/bare")
	if rc.IsModal(rx.Untracked()) || shellLive != 0 || modalLayoutLive != 0 || homeDisposed != 1 {
		t.Fatalf("after /m1 -> /bare: modal=%v shell=%d modalLayout=%d homeDisposed=%d",
			rc.IsModal(rx.Untracked()), shellLive, modalLayoutLive, homeDisposed)
	}

	// Error and TriggerNotFound under shared layout.
	rc.Navigate("/other")
	rc.Navigate("/err")
	if rc.Path(rx.Untracked()) != "/err" {
		t.Fatalf("path = %q, want /err", rc.Path(rx.Untracked()))
	}
	rc.Navigate("/nf")
	if rc.Path(rx.Untracked()) != "/nf" {
		t.Fatalf("path = %q, want /nf", rc.Path(rx.Untracked()))
	}

	// Test wrapModalOverlay with nil modalNode and nil bgNode, and matchModalFrom percent decoding.
	if wrapModalOverlay("/m", nil, nil) == nil {
		t.Fatalf("wrapModalOverlay(nil, nil) returned nil")
	}
	pats := []parsedPattern{parsePattern("/user%20name/{id}")}
	if !matchModalFrom(pats, "/user%20name/42") {
		t.Fatalf("expected percent-encoded matchModalFrom to match")
	}
	if matchModalFrom(nil, "/a") || matchModalFrom(pats, "") {
		t.Fatalf("expected empty matchModalFrom to return false")
	}

	// Test staleLayout branch in kaTryReuse directly: cached entry whose layoutIDs no longer match activeLayouts.
	rc2 := mux.Bind(ctx, "/home", nil)
	resH2, err := mux.Resolve(ctx, "/home")
	if err != nil {
		t.Fatalf("resolve /home 2: %v", err)
	}
	resH2.Context = rc2.newRequestScope(resH2.Location)
	resH2.pageOwner = rootOwner.NewChild()
	if _, err := resH2.Render(rx.WithOwner(ctx, resH2.pageOwner)); err != nil {
		t.Fatalf("render /home 2: %v", err)
	}
	rc2.CommitMatch(resH2)
	rc2.resetLayouts()
	if kaTryReuse(rc2, "/home", "", "", navConfig{}, rc2.navID, "", ctx, time.Now()) {
		t.Fatalf("expected kaTryReuse to return false when layoutIDs are stale")
	}

	// Modal over layout-less KeepAlive open + restore re-creates domOwner cleanly.
	var kaNoLayoutDisposed int
	muxNoLayout := New()
	muxNoLayout.Handle("/g", func(pctx context.Context, _ *Context) h.Node {
		rx.OnCleanup(pctx, func() { kaNoLayoutDisposed++ })
		return h.Main(h.ID("g"))
	}, KeepAlive())
	muxNoLayout.Handle("/p", func(context.Context, *Context) h.Node {
		return h.Div(h.ID("p"))
	}, AsModalFrom("/g"))
	rc3 := muxNoLayout.Bind(ctx, "/g", nil)
	resG, err := muxNoLayout.Resolve(ctx, "/g")
	if err != nil {
		t.Fatalf("resolve /g: %v", err)
	}
	resG.Context = rc3.newRequestScope(resG.Location)
	resG.pageOwner = rootOwner.NewChild()
	if _, err := resG.Render(rx.WithOwner(ctx, resG.pageOwner)); err != nil {
		t.Fatalf("render /g: %v", err)
	}
	rc3.CommitMatch(resG)
	rc3.Navigate("/p")
	rc3.DismissModal()
	if kaNoLayoutDisposed != 0 {
		t.Fatalf("kaNoLayoutDisposed = %d, want 0", kaNoLayoutDisposed)
	}
}

func TestKeepAliveModalLeaveAndActiveGuardEdgeCases(t *testing.T) {
	ctx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	// activeGuard edge cases.
	if routerbridge.ActiveGuard(withPersistentLayoutContext(ctx)) != nil {
		t.Fatalf("persistent layout ctx should have nil guard")
	}
	rc := NewContext(New(), Location{Path: "/"})
	if routerbridge.ActiveGuard(WithContext(ctx, rc)) != nil {
		t.Fatalf("context with no active lifecycle should have nil guard")
	}
	// Rendering KeepAlive without route lifecycle still works.
	reqScope := rc.newRequestScope(Location{Path: "/k"})
	reqScope.mu.Lock()
	reqScope.rendering = true
	reqScope.renderKeepAlive = true
	reqScope.mu.Unlock()
	if g := routerbridge.ActiveGuard(WithContext(ctx, reqScope)); g == nil {
		t.Fatalf("expected non-nil guard while rendering KeepAlive route")
	}

	// Verify routerbridge.ResetLayouts + kaDisposeLocked cleans modal state and cache.
	mux := New(WithKeepAliveCache(KeepAliveMax(2)))
	var alive int
	mux.Layout(func(lctx context.Context, _ *Context, outlet h.Node) h.Node {
		alive++
		rx.OnCleanup(lctx, func() { alive-- })
		return h.Div(outlet)
	}, func(r *Mux) {
		r.Handle("/k1", func(pctx context.Context, _ *Context) h.Node {
			alive++
			rx.OnCleanup(pctx, func() { alive-- })
			return h.Main(h.T("k1"))
		}, KeepAlive())
		r.Handle("/k2", func(pctx context.Context, _ *Context) h.Node {
			alive++
			rx.OnCleanup(pctx, func() { alive-- })
			return h.Main(h.T("k2"))
		}, KeepAlive())
	})
	mux.Handle("/m", func(pctx context.Context, _ *Context) h.Node {
		alive++
		rx.OnCleanup(pctx, func() { alive-- })
		return h.Div(h.T("m"))
	}, AsModalFrom("/k1", "/k2"))

	subCtx, subOwner := rx.NewRootContext(ctx)
	rcB := mux.Bind(subCtx, "/k1", nil)
	res1, err := mux.Resolve(subCtx, "/k1")
	if err != nil {
		t.Fatalf("resolve /k1: %v", err)
	}
	res1.Context = rcB.newRequestScope(res1.Location)
	res1.pageOwner = subOwner.NewChild()
	if _, err := res1.Render(rx.WithOwner(subCtx, res1.pageOwner)); err != nil {
		t.Fatalf("render /k1: %v", err)
	}
	rcB.CommitMatch(res1)
	rcB.Navigate("/k2")
	rcB.Navigate("/m")
	subOwner.Dispose()
	if alive != 0 {
		t.Fatalf("after owner dispose: alive = %d, want 0", alive)
	}
	_ = rootOwner
}
