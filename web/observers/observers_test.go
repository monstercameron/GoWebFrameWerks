package observers

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func testObserverCtx(t *testing.T) (context.Context, *Mocks, *rx.Owner) {
	t.Helper()
	m := NewMocks()
	ctx, owner := rx.NewRootContext(WithMocks(context.Background(), m))
	t.Cleanup(owner.Dispose)
	return ctx, m, owner
}

func TestObserveIntersectionAndResize(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)
	el := "hero-card"

	inter := ObserveIntersection(ctx, el, IntersectionOpts{Thresholds: []float64{0, 0.5, 1}})
	size := ObserveResize(ctx, el)

	var gotInter IntersectionEntry
	var gotSize SizeEntry
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotInter = inter.Get(tr)
		gotSize = size.Get(tr)
	})

	if gotInter.IsIntersecting || gotInter.Ratio != 0 {
		t.Fatalf("unexpected initial intersection: %+v", gotInter)
	}
	if gotSize.Width != 0 || gotSize.Height != 0 {
		t.Fatalf("unexpected initial size: %+v", gotSize)
	}

	m.TriggerIntersection(el, IntersectionEntry{IsIntersecting: true, Ratio: 0.75})
	if !gotInter.IsIntersecting || gotInter.Ratio != 0.75 {
		t.Fatalf("got %+v, want {true 0.75}", gotInter)
	}

	m.TriggerResize(el, SizeEntry{Width: 320, Height: 240})
	if gotSize.Width != 320 || gotSize.Height != 240 {
		t.Fatalf("got %+v, want {320 240}", gotSize)
	}

	// Nil element returns inert signal without panicking.
	nilInter := ObserveIntersection(ctx, nil, IntersectionOpts{})
	if nilInter.Peek().IsIntersecting {
		t.Fatal("expected inert false for nil element")
	}
	nilSize := ObserveResize(ctx, nil)
	if nilSize.Peek().Width != 0 {
		t.Fatal("expected inert zero size for nil element")
	}

	// Disposing owner unregisters observers cleanly.
	owner.Dispose()
	m.TriggerIntersection(el, IntersectionEntry{IsIntersecting: false, Ratio: 0})
	m.TriggerResize(el, SizeEntry{Width: 0, Height: 0})
	if !gotInter.IsIntersecting || gotSize.Width != 320 {
		t.Fatal("expected observers to stop updating after owner disposal")
	}
}

func TestObserveMutation(t *testing.T) {
	ctx, m, _ := testObserverCtx(t)
	el := "list"

	calls := 0
	stop := ObserveMutation(ctx, el, MutationOpts{ChildList: true, Subtree: true}, func() {
		calls++
	})

	m.TriggerMutation(el)
	m.TriggerMutation(el)
	if calls != 2 {
		t.Fatalf("got %d calls, want 2", calls)
	}

	stop()
	stop() // idempotent
	m.TriggerMutation(el)
	if calls != 2 {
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
		isWide = mq.Get(tr)
		isReduced = rm.Get(tr)
		isVisible = pv.Get(tr)
	})

	if !isWide || isReduced || !isVisible {
		t.Fatalf("initial states got (wide=%v, reduced=%v, visible=%v)", isWide, isReduced, isVisible)
	}

	m.SetMediaQuery("(min-width: 768px)", false)
	m.SetReducedMotion(true)
	m.SetPageVisible(false)

	if isWide || !isReduced || isVisible {
		t.Fatalf("updated states got (wide=%v, reduced=%v, visible=%v)", isWide, isReduced, isVisible)
	}

	// Context cancellation cleanup path (without Owner).
	cctx, cancel := context.WithCancel(WithMocks(context.Background(), m))
	_ = MediaQuery(cctx, "(hover: hover)")
	_ = PageVisibility(cctx)
	cancel()
	owner.Dispose()
}
