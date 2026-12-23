package observers

import (
	"context"
	"runtime"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func isWasmTarget() bool {
	return runtime.GOOS == "js" && runtime.GOARCH == "wasm"
}

func testObserverCtx(t *testing.T) (context.Context, *Mocks, *rx.Owner) {
	t.Helper()
	m := NewMocks()
	ctx, owner := rx.NewRootContext(WithMocks(context.Background(), m))
	t.Cleanup(owner.Dispose)
	return ctx, m, owner
}

func TestObserveIntersectionAndResize(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)
	el := new(h.ElRef)

	inter := ObserveIntersection(ctx, el, IntersectionOpts{Thresholds: []float64{0, 0.5, 1}})
	size := ObserveResize(ctx, el)

	var gotInter IntersectionEntry
	var gotSize SizeEntry
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotInter = inter(tr)
		gotSize = size(tr)
	})

	if gotInter.IsIntersecting || gotInter.Ratio != 0 {
		t.Fatalf("unexpected initial intersection: %+v", gotInter)
	}
	if gotSize.Width != 0 || gotSize.Height != 0 {
		t.Fatalf("unexpected initial size: %+v", gotSize)
	}

	m.TriggerIntersection(el, IntersectionEntry{IsIntersecting: true, Ratio: 0.75})
	if !isWasmTarget() {
		if !gotInter.IsIntersecting || gotInter.Ratio != 0.75 {
			t.Fatalf("got %+v, want {true 0.75}", gotInter)
		}
	}

	m.TriggerResize(el, SizeEntry{Width: 320, Height: 240})
	if !isWasmTarget() {
		if gotSize.Width != 320 || gotSize.Height != 240 {
			t.Fatalf("got %+v, want {320 240}", gotSize)
		}
	}

	// Nil element returns inert signal without panicking.
	nilInter := ObserveIntersection(ctx, nil, IntersectionOpts{})
	if nilInter(rx.Untracked()).IsIntersecting {
		t.Fatal("expected inert false for nil element")
	}
	nilSize := ObserveResize(ctx, nil)
	if nilSize(rx.Untracked()).Width != 0 {
		t.Fatal("expected inert zero size for nil element")
	}

	// Disposing owner unregisters observers cleanly.
	owner.Dispose()
	m.TriggerIntersection(el, IntersectionEntry{IsIntersecting: false, Ratio: 0})
	m.TriggerResize(el, SizeEntry{Width: 0, Height: 0})
	if !isWasmTarget() {
		if !gotInter.IsIntersecting || gotSize.Width != 320 {
			t.Fatal("expected observers to stop updating after owner disposal")
		}
	}
}

func TestObserveMutation(t *testing.T) {
	ctx, m, _ := testObserverCtx(t)
	el := new(h.ElRef)

	calls := 0
	stop := ObserveMutation(ctx, el, MutationOpts{ChildList: true, Subtree: true}, func() {
		calls++
	})

	m.TriggerMutation(el)
	m.TriggerMutation(el)
	if !isWasmTarget() && calls != 2 {
		t.Fatalf("got %d calls, want 2", calls)
	}

	stop()
	stop() // idempotent
	m.TriggerMutation(el)
	if !isWasmTarget() && calls != 2 {
		t.Fatalf("expected no calls after stop, got %d", calls)
	}

	nilStop := ObserveMutation(ctx, nil, MutationOpts{}, nil)
	nilStop()
}

func TestMediaQueryReducedMotionAndPageVisibility(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)

	m.SetMediaQuery("(min-width: 768px)", true)
	mq := MediaQuery(ctx, "(min-width: 768px)")
	rm := ReducedMotion(ctx)
	pv := PageVisibility(ctx)

	var isWide, isReduced, isVisible bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		isWide = mq(tr)
		isReduced = rm(tr)
		isVisible = pv(tr)
	})

	if !isWasmTarget() {
		if !isWide || isReduced || !isVisible {
			t.Fatalf("initial states got (wide=%v, reduced=%v, visible=%v)", isWide, isReduced, isVisible)
		}
	}

	m.SetMediaQuery("(min-width: 768px)", false)
	m.SetReducedMotion(true)
	m.SetPageVisible(false)

	if !isWasmTarget() {
		if isWide || !isReduced || isVisible {
			t.Fatalf("updated states got (wide=%v, reduced=%v, visible=%v)", isWide, isReduced, isVisible)
		}
	}

	// Context cancellation cleanup path (without Owner).
	cctx, cancel := context.WithCancel(WithMocks(context.Background(), m))
	_ = MediaQuery(cctx, "(hover: hover)")
	_ = PageVisibility(cctx)
	cancel()
	owner.Dispose()
}

func TestPrefersDarkHighContrastViewportAndWindowFocus(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)

	// Set initial mock states before subscribing.
	m.SetPrefersDark(true)
	m.SetPrefersHighContrast(false)
	m.SetViewportSize(SizeEntry{Width: 1440, Height: 900})

	dark := PrefersDark(ctx)
	hc := PrefersHighContrast(ctx)
	vp := ViewportSize(ctx)
	wf := WindowFocused(ctx)

	var gotDark, gotHC, gotFocus bool
	var gotVP SizeEntry
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotDark = dark(tr)
		gotHC = hc(tr)
		gotVP = vp(tr)
		gotFocus = wf(tr)
	})

	if isWasmTarget() {
		// On Node.js Wasm without browser DOM, verify safe fallback defaults and cleanup.
		if !gotFocus {
			t.Fatalf("expected default WindowFocused=true on Wasm without document, got false")
		}
		if gotVP.Width < 0 || gotVP.Height < 0 {
			t.Fatalf("unexpected negative viewport size on Wasm: %+v", gotVP)
		}
		owner.Dispose()
		return
	}

	// Initial values
	if !gotDark {
		t.Fatal("initial PrefersDark = false, want true")
	}
	if gotHC {
		t.Fatal("initial PrefersHighContrast = true, want false")
	}
	if gotVP != (SizeEntry{Width: 1440, Height: 900}) {
		t.Fatalf("initial ViewportSize = %+v, want {1440 900}", gotVP)
	}
	if !gotFocus {
		t.Fatal("initial WindowFocused = false, want true")
	}

	// Live updates
	m.SetPrefersDark(false)
	m.SetPrefersHighContrast(true)
	m.SetViewportSize(SizeEntry{Width: 390, Height: 844})
	m.SetWindowFocused(false)

	if gotDark {
		t.Fatal("updated PrefersDark = true, want false")
	}
	if !gotHC {
		t.Fatal("updated PrefersHighContrast = false, want true")
	}
	if gotVP != (SizeEntry{Width: 390, Height: 844}) {
		t.Fatalf("updated ViewportSize = %+v, want {390 844}", gotVP)
	}
	if gotFocus {
		t.Fatal("updated WindowFocused = true, want false")
	}

	// Flip back
	m.SetWindowFocused(true)
	if !gotFocus {
		t.Fatal("refocused WindowFocused = false, want true")
	}

	// Owner cleanup stops all 4 observers cleanly.
	owner.Dispose()
	m.SetPrefersDark(true)
	m.SetPrefersHighContrast(false)
	m.SetViewportSize(SizeEntry{Width: 800, Height: 600})
	m.SetWindowFocused(false)

	if gotDark || !gotHC || gotVP != (SizeEntry{Width: 390, Height: 844}) || !gotFocus {
		t.Fatalf("expected no updates after owner disposal, got dark=%v hc=%v vp=%+v focus=%v",
			gotDark, gotHC, gotVP, gotFocus)
	}

	// Context cancellation cleanup path (without Owner).
	cctx, cancel := context.WithCancel(WithMocks(context.Background(), m))
	_ = PrefersDark(cctx)
	_ = PrefersHighContrast(cctx)
	_ = ViewportSize(cctx)
	_ = WindowFocused(cctx)
	cancel()
}
