package anim

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestApplyRubberBand(t *testing.T) {
	// Inside bounds: unchanged.
	if got := ApplyRubberBand(50, 0, 100, 0.55); got != 50 {
		t.Fatalf("inside bounds: got %v, want 50", got)
	}
	if got := ApplyRubberBand(0, 0, 100, 0.55); got != 0 {
		t.Fatalf("at min: got %v, want 0", got)
	}
	if got := ApplyRubberBand(100, 0, 100, 0.55); got != 100 {
		t.Fatalf("at max: got %v, want 100", got)
	}

	// Past bounds with 0.55 resistance factor.
	if got := ApplyRubberBand(-100, 0, 100, 0.55); !almostEqual(got, -55, 1e-9) {
		t.Fatalf("below min (0.55): got %v, want -55", got)
	}
	if got := ApplyRubberBand(200, 0, 100, 0.55); !almostEqual(got, 155, 1e-9) {
		t.Fatalf("above max (0.55): got %v, want 155", got)
	}

	// Factor 0 hard-clamps; factor 1 is linear passthrough.
	if got := ApplyRubberBand(-40, 0, 100, 0); got != 0 {
		t.Fatalf("factor 0 below min: got %v, want 0", got)
	}
	if got := ApplyRubberBand(140, 0, 100, 0); got != 100 {
		t.Fatalf("factor 0 above max: got %v, want 100", got)
	}
	if got := ApplyRubberBand(140, 0, 100, 1); got != 140 {
		t.Fatalf("factor 1 above max: got %v, want 140", got)
	}

	// Reversed bounds (min > max) are normalized.
	if got := ApplyRubberBand(200, 100, 0, 0.5); !almostEqual(got, 150, 1e-9) {
		t.Fatalf("reversed bounds: got %v, want 150", got)
	}

	// Non-finite inputs never produce NaN or Inf.
	for _, nf := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := ApplyRubberBand(nf, 0, 100, 0.55); !isFinite(got) {
			t.Fatalf("ApplyRubberBand(%v, ...) returned non-finite %v", nf, got)
		}
		if got := ApplyRubberBand(150, 0, 100, nf); got != 100 {
			t.Fatalf("ApplyRubberBand(..., factor=%v) = %v, want 100 (hard clamp)", nf, got)
		}
		if got := ApplyRubberBand(50, nf, 100, 0.55); got != 50 {
			t.Fatalf("ApplyRubberBand(50, min=%v, ...) = %v, want 50", nf, got)
		}
	}
}

func TestNearestSnapPoint(t *testing.T) {
	points := []float64{0, 100, 200, 300}

	// Stationary picks closest point.
	if got := NearestSnapPoint(40, 0, 0.15, points); got != 0 {
		t.Fatalf("stationary at 40: got %v, want 0", got)
	}
	if got := NearestSnapPoint(60, 0, 0.15, points); got != 100 {
		t.Fatalf("stationary at 60: got %v, want 100", got)
	}

	// Positive velocity projects forward to next snap point: 30 + 600*0.15 = 120 -> 100.
	if got := NearestSnapPoint(30, 600, 0.15, points); got != 100 {
		t.Fatalf("rightward flick: got %v, want 100", got)
	}

	// Negative velocity projects backward: 170 + (-800)*0.15 = 50 -> 0 or 100; use -900 -> 35 -> 0.
	if got := NearestSnapPoint(170, -900, 0.15, points); got != 0 {
		t.Fatalf("leftward flick: got %v, want 0", got)
	}

	// Empty or all-non-finite snap points return pos.
	if got := NearestSnapPoint(42, 100, 0.15, nil); got != 42 {
		t.Fatalf("nil points: got %v, want 42", got)
	}
	if got := NearestSnapPoint(42, 100, 0.15, []float64{math.NaN(), math.Inf(1)}); got != 42 {
		t.Fatalf("non-finite points: got %v, want 42", got)
	}

	// Non-finite inputs are handled cleanly.
	if got := NearestSnapPoint(math.NaN(), math.Inf(1), math.NaN(), points); got != 0 {
		t.Fatalf("non-finite args: got %v, want 0", got)
	}
}

func TestDragSpringStartMoveEndAndVelocityProjection(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sched := graphics.NewFrameScheduler()
	ctx = WithFrameScheduler(ctx, sched)

	ds := NewDragSpring(ctx, 0, DragConfig{
		HasBounds:  true,
		Min:        0,
		Max:        300,
		RubberBand: 0.55,
		SnapPoints: []float64{0, 150, 300},
		Spring:     SpringDefault,
		// VelocityProjection left 0 to test default 0.15s.
	})

	var (
		observedPos      float64
		observedDragging bool
		observedVel      float64
	)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedPos = ds.Position()(tr)
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedDragging = ds.Dragging()(tr)
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedVel = ds.Velocity()(tr)
	})

	if observedPos != 0 || observedDragging || observedVel != 0 {
		t.Fatalf("initial state: pos=%v drag=%v vel=%v", observedPos, observedDragging, observedVel)
	}

	// Move before Start is ignored.
	t0 := time.Unix(1000, 0)
	ds.Move(50, t0)
	if observedPos != 0 {
		t.Fatalf("Move before Start changed pos to %v", observedPos)
	}

	// Start with arbitrary pointer offset (e.g. pointer at 500px while element is at 0).
	ds.Start(500, t0)
	if !observedDragging {
		t.Fatalf("after Start: Dragging() = false, want true")
	}
	if observedPos != 0 {
		t.Fatalf("Start should not jump position: got %v, want 0", observedPos)
	}

	// Fast rightward flick: +60px in 60ms (1000 px/s).
	// Position is 60 (closer to 0 than 150), but projected = 60 + 1000*0.15 = 210 -> snaps to 150!
	ds.Move(530, t0.Add(30*time.Millisecond))
	ds.Move(560, t0.Add(60*time.Millisecond))

	if !almostEqual(observedPos, 60, 1e-9) {
		t.Fatalf("during Move: pos=%v, want 60", observedPos)
	}
	if !almostEqual(observedVel, 1000, 1e-6) {
		t.Fatalf("during Move: vel=%v, want 1000", observedVel)
	}

	ds.End()
	if observedDragging {
		t.Fatalf("after End: Dragging() = true, want false")
	}
	if ds.Settled()(rx.Untracked()) {
		t.Fatalf("after End with flick: expected unsettled spring")
	}
	if got := sched.ActiveCount(); got != 1 {
		t.Fatalf("after End: scheduler ActiveCount=%d, want 1", got)
	}

	// Verify release velocity carried momentum forward on first step.
	ds.Step(16.67)
	if observedPos <= 60 {
		t.Fatalf("first step after positive flick should advance past 60, got %v", observedPos)
	}

	// Step to convergence at snap point 150.
	for i := 0; i < 400 && !ds.Settled()(rx.Untracked()); i++ {
		ds.Step(16.67)
	}
	if !ds.Settled()(rx.Untracked()) {
		t.Fatalf("DragSpring did not settle (pos=%v)", observedPos)
	}
	if !almostEqual(observedPos, 150, 1e-6) {
		t.Fatalf("settled pos = %v, want 150 (projected snap point)", observedPos)
	}
	if observedVel != 0 {
		t.Fatalf("settled vel = %v, want 0", observedVel)
	}
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("after settle ActiveCount=%d, want 0", got)
	}
}

func TestDragSpringRubberBandAndBoundsClamping(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// Rubber-banding with factor 0.55 and no snap points -> springs back to clamped bound on End.
	ds := NewDragSpring(ctx, 100, DragConfig{
		HasBounds:  true,
		Min:        0,
		Max:        100,
		RubberBand: 0.55,
		Spring:     SpringSnappy,
	})

	t0 := time.Unix(2000, 0)
	ds.Start(100, t0)
	// Pull 100px past max=100 -> raw=200, rubber-banded=155.
	ds.Move(200, t0.Add(50*time.Millisecond))
	if got := ds.Position()(rx.Untracked()); !almostEqual(got, 155, 1e-9) {
		t.Fatalf("rubber-banded max overshoot: got %v, want 155", got)
	}
	// Pause so release velocity decays near 0, then release.
	ds.Move(200, t0.Add(500*time.Millisecond))
	ds.End()

	for i := 0; i < 400 && !ds.Settled()(rx.Untracked()); i++ {
		ds.Step(16.67)
	}
	if got := ds.Position()(rx.Untracked()); !almostEqual(got, 100, 1e-6) {
		t.Fatalf("after overscroll release: got %v, want 100", got)
	}

	// Hard clamping when RubberBand == 0.
	hard := NewDragSpring(ctx, 50, DragConfig{
		HasBounds:  true,
		Min:        0,
		Max:        100,
		RubberBand: 0,
	})
	hard.Start(0, t0)
	hard.Move(-200, t0.Add(20*time.Millisecond))
	if got := hard.Position()(rx.Untracked()); got != 0 {
		t.Fatalf("hard clamp min: got %v, want 0", got)
	}
	hard.Move(500, t0.Add(40*time.Millisecond))
	if got := hard.Position()(rx.Untracked()); got != 100 {
		t.Fatalf("hard clamp max: got %v, want 100", got)
	}
}

func TestDragSpringSnapToInterruptReducedMotionAndNonFinite(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	sched := graphics.NewFrameScheduler()
	ctx = WithFrameScheduler(ctx, sched)

	reduced := rx.New(false)
	ctx = WithReducedMotion(ctx, reduced)

	ds := NewDragSpring(ctx, 10, DragConfig{
		HasBounds: true,
		Min:       0,
		Max:       200,
		Spring:    SpringDefault,
	})

	// Reject NaN and ±Inf in SnapTo, Start, Move.
	for _, nf := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		ds.SnapTo(nf)
		if got := ds.Position()(rx.Untracked()); got != 10 {
			t.Fatalf("SnapTo(%v) mutated position to %v", nf, got)
		}
		ds.Start(nf, time.Unix(100, 0))
		if ds.Dragging()(rx.Untracked()) {
			t.Fatalf("Start(%v) should not enter dragging state", nf)
		}
	}

	// Programmatic SnapTo clamps to bounds (500 -> 200) and smoothly animates.
	ds.SnapTo(500)
	if ds.Settled()(rx.Untracked()) {
		t.Fatalf("SnapTo(500) should animate")
	}
	ds.Step(16.67)
	mid := ds.Position()(rx.Untracked())
	if mid <= 10 || mid >= 200 {
		t.Fatalf("mid-flight SnapTo position out of range: %v", mid)
	}

	// Grabbing mid-flight via Start freezes at current position cleanly.
	t0 := time.Unix(3000, 0)
	ds.Start(0, t0)
	if got := ds.Position()(rx.Untracked()); !almostEqual(got, mid, 1e-9) {
		t.Fatalf("mid-flight Start jumped from %v to %v", mid, got)
	}
	// Non-finite Move during active drag is ignored.
	ds.Move(math.NaN(), t0.Add(10*time.Millisecond))
	if got := ds.Position()(rx.Untracked()); !almostEqual(got, mid, 1e-9) {
		t.Fatalf("Move(NaN) corrupted position to %v", got)
	}

	// Reduced motion snaps immediately on SnapTo and End with 0 scheduler subscriptions.
	reduced.Set(true)
	ds.SnapTo(75)
	if ds.Dragging()(rx.Untracked()) {
		t.Fatalf("SnapTo during drag should clear Dragging()")
	}
	if got := ds.Position()(rx.Untracked()); got != 75 {
		t.Fatalf("reduced motion SnapTo(75): got %v, want 75", got)
	}
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("reduced motion ActiveCount=%d, want 0", got)
	}

	// Dispose cleans up scheduler cleanly.
	reduced.Set(false)
	ds.SnapTo(180)
	if got := sched.ActiveCount(); got != 1 {
		t.Fatalf("expected active subscription before dispose, got %d", got)
	}
	owner.Dispose()
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("expected 0 subscriptions after owner.Dispose(), got %d", got)
	}
}

func TestDragSpringWithoutOwner(t *testing.T) {
	// Works safely even with plain context.Background() (no rx.Owner).
	ds := NewDragSpring(context.Background(), math.NaN(), DragConfig{
		SnapPoints: []float64{0, 100},
	})
	if got := ds.Position()(rx.Untracked()); got != 0 {
		t.Fatalf("non-finite initial should default to 0, got %v", got)
	}
	ds.SnapTo(100)
	for i := 0; i < 400 && !ds.Settled()(rx.Untracked()); i++ {
		ds.Step(16.67)
	}
	if got := ds.Position()(rx.Untracked()); !almostEqual(got, 100, 1e-6) {
		t.Fatalf("no-owner SnapTo settled at %v, want 100", got)
	}
}

func TestScrollTimelineProgressClampingAndEasing(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	scroll := rx.New(100.0)
	tl := NewScrollTimeline(ctx, scroll.Get, DefaultScrollTimelineConfig(100, 500))

	var (
		observedProgress float64
		watchRuns        int
	)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedProgress = tl.Progress()(tr)
		watchRuns++
	})

	if observedProgress != 0 || watchRuns != 1 {
		t.Fatalf("at StartPx: progress=%v runs=%d, want 0, 1", observedProgress, watchRuns)
	}

	// Midpoint -> 0.5.
	scroll.Set(300)
	if !almostEqual(observedProgress, 0.5, 1e-9) {
		t.Fatalf("at 300px: got %v, want 0.5", observedProgress)
	}

	// Past EndPx -> clamped to 1.0.
	scroll.Set(600)
	if observedProgress != 1 {
		t.Fatalf("at 600px (clamped): got %v, want 1", observedProgress)
	}
	runsAt600 := watchRuns

	// Scrolling further past EndPx while clamped stays 1.0 and Memo deduplicates notifications.
	scroll.Set(900)
	if observedProgress != 1 {
		t.Fatalf("at 900px (clamped): got %v, want 1", observedProgress)
	}
	if watchRuns != runsAt600 {
		t.Fatalf("expected Memo deduplication when clamped value unchanged: runs=%d, want %d", watchRuns, runsAt600)
	}

	// Before StartPx -> clamped to 0.0.
	scroll.Set(-50)
	if observedProgress != 0 {
		t.Fatalf("at -50px (clamped): got %v, want 0", observedProgress)
	}

	// Unclamped mode (Clamp: false).
	unclamped := NewScrollTimeline(ctx, scroll.Get, ScrollTimelineConfig{
		StartPx: 100,
		EndPx:   500,
		Clamp:   false,
	})
	scroll.Set(0)
	if got := unclamped.Progress()(rx.Untracked()); !almostEqual(got, -0.25, 1e-9) {
		t.Fatalf("unclamped at 0px: got %v, want -0.25", got)
	}
	scroll.Set(700)
	if got := unclamped.Progress()(rx.Untracked()); !almostEqual(got, 1.5, 1e-9) {
		t.Fatalf("unclamped at 700px: got %v, want 1.5", got)
	}

	// Easing curve applied to progress.
	eased := NewScrollTimeline(ctx, scroll.Get, ScrollTimelineConfig{
		StartPx: 0,
		EndPx:   100,
		Clamp:   true,
		Ease:    EaseInQuad,
	})
	scroll.Set(50)
	if got := eased.Progress()(rx.Untracked()); !almostEqual(got, 0.25, 1e-9) {
		t.Fatalf("EaseInQuad at 0.5: got %v, want 0.25", got)
	}

	// Sanity-check built-in easing helpers at endpoints and midpoint.
	easings := []EasingFunc{
		EaseLinear, EaseInQuad, EaseOutQuad, EaseInOutQuad,
		EaseInCubic, EaseOutCubic, EaseInOutCubic,
	}
	for i, fn := range easings {
		if !almostEqual(fn(0), 0, 1e-9) || !almostEqual(fn(1), 1, 1e-9) {
			t.Fatalf("easing[%d] endpoints: f(0)=%v f(1)=%v, want 0, 1", i, fn(0), fn(1))
		}
		if mid := fn(0.5); !isFinite(mid) || mid <= 0 || mid >= 1 {
			t.Fatalf("easing[%d] midpoint out of (0,1): %v", i, mid)
		}
	}
}

func TestScrollTimelineRangeAndKeyframes(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	scroll := rx.New(0.0)
	tl := NewScrollTimeline(ctx, scroll.Get, DefaultScrollTimelineConfig(0, 1000))

	opacity := tl.Range(ctx, 0.2, 1.0)
	parallaxY := tl.Range(ctx, 50, -50)

	// Unsorted keyframes with per-segment easing on the second segment.
	scale := tl.Keyframes(ctx, []ScrollStop{
		{Offset: 1.0, Value: 1.0},
		{Offset: 0.0, Value: 0.5},
		{Offset: 0.5, Value: 1.5, Ease: EaseInQuad},
		{Offset: math.NaN(), Value: 999}, // ignored
	})

	var gotOpacity, gotY, gotScale float64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotOpacity = opacity(tr)
		gotY = parallaxY(tr)
		gotScale = scale(tr)
	})

	// At 0px (p = 0.0)
	if !almostEqual(gotOpacity, 0.2, 1e-9) || !almostEqual(gotY, 50, 1e-9) || !almostEqual(gotScale, 0.5, 1e-9) {
		t.Fatalf("at 0px: opacity=%v y=%v scale=%v", gotOpacity, gotY, gotScale)
	}

	// At 250px (p = 0.25): linear segment [0.0 -> 0.5] maps 0.5 -> 1.5, midpoint = 1.0.
	scroll.Set(250)
	if !almostEqual(gotOpacity, 0.4, 1e-9) || !almostEqual(gotY, 25, 1e-9) || !almostEqual(gotScale, 1.0, 1e-9) {
		t.Fatalf("at 250px: opacity=%v y=%v scale=%v", gotOpacity, gotY, gotScale)
	}

	// At 750px (p = 0.75): eased segment [0.5 -> 1.0] with EaseInQuad:
	// localT = 0.5 -> EaseInQuad(0.5) = 0.25 -> 1.5 + (1.0 - 1.5)*0.25 = 1.375.
	scroll.Set(750)
	if !almostEqual(gotOpacity, 0.8, 1e-9) || !almostEqual(gotY, -25, 1e-9) || !almostEqual(gotScale, 1.375, 1e-9) {
		t.Fatalf("at 750px: opacity=%v y=%v scale=%v", gotOpacity, gotY, gotScale)
	}

	// At 1000px (p = 1.0)
	scroll.Set(1000)
	if !almostEqual(gotOpacity, 1.0, 1e-9) || !almostEqual(gotY, -50, 1e-9) || !almostEqual(gotScale, 1.0, 1e-9) {
		t.Fatalf("at 1000px: opacity=%v y=%v scale=%v", gotOpacity, gotY, gotScale)
	}

	// Edge cases for Keyframes: empty, single stop, out-of-range offsets.
	emptyKF := tl.Keyframes(ctx, nil)
	if got := emptyKF(rx.Untracked()); got != 0 {
		t.Fatalf("empty Keyframes: got %v, want 0", got)
	}
	singleKF := tl.Keyframes(ctx, []ScrollStop{{Offset: 0.5, Value: 42}})
	if got := singleKF(rx.Untracked()); got != 42 {
		t.Fatalf("single Keyframes: got %v, want 42", got)
	}
	innerKF := tl.Keyframes(ctx, []ScrollStop{{Offset: 0.2, Value: 10}, {Offset: 0.8, Value: 90}})
	scroll.Set(0)
	if got := innerKF(rx.Untracked()); got != 10 {
		t.Fatalf("before first stop: got %v, want 10", got)
	}
	scroll.Set(950)
	if got := innerKF(rx.Untracked()); got != 90 {
		t.Fatalf("after last stop: got %v, want 90", got)
	}
}

func TestScrollTimelineDegenerateAndNonFinite(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	scroll := rx.New(0.0)

	// Degenerate StartPx == EndPx: never divides by zero, always finite in [0, 1].
	eqTL := NewScrollTimeline(ctx, scroll.Get, DefaultScrollTimelineConfig(200, 200))
	scroll.Set(100)
	if got := eqTL.Progress()(rx.Untracked()); got != 0 {
		t.Fatalf("StartPx==EndPx before start: got %v, want 0", got)
	}
	scroll.Set(200)
	if got := eqTL.Progress()(rx.Untracked()); got != 0 {
		t.Fatalf("StartPx==EndPx at start: got %v, want 0", got)
	}
	scroll.Set(250)
	if got := eqTL.Progress()(rx.Untracked()); got != 1 {
		t.Fatalf("StartPx==EndPx past start: got %v, want 1", got)
	}

	// Inverted EndPx < StartPx: also handled cleanly without divide-by-zero or NaN.
	invTL := NewScrollTimeline(ctx, scroll.Get, DefaultScrollTimelineConfig(500, 100))
	scroll.Set(300)
	if got := invTL.Progress()(rx.Untracked()); got != 0 {
		t.Fatalf("EndPx<StartPx before StartPx: got %v, want 0", got)
	}
	scroll.Set(600)
	if got := invTL.Progress()(rx.Untracked()); got != 1 {
		t.Fatalf("EndPx<StartPx past StartPx: got %v, want 1", got)
	}

	// Non-finite scroll positions produce finite 0 progress.
	normalTL := NewScrollTimeline(ctx, scroll.Get, DefaultScrollTimelineConfig(0, 100))
	for _, nf := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		scroll.Set(nf)
		if got := normalTL.Progress()(rx.Untracked()); got != 0 || !isFinite(got) {
			t.Fatalf("scrollPos=%v produced %v, want 0", nf, got)
		}
	}

	// Non-finite Ease return value is safely guarded.
	badEaseTL := NewScrollTimeline(ctx, scroll.Get, ScrollTimelineConfig{
		StartPx: 0,
		EndPx:   100,
		Clamp:   true,
		Ease:    func(float64) float64 { return math.NaN() },
	})
	scroll.Set(50)
	if got := badEaseTL.Progress()(rx.Untracked()); got != 0 {
		t.Fatalf("NaN easing return produced %v, want 0", got)
	}

	// Non-finite Range bounds and stateless (no-Owner) context do not panic.
	if got := normalTL.Range(ctx, math.NaN(), 10)(rx.Untracked()); got != 0 {
		t.Fatalf("NaN Range bound produced %v, want 0", got)
	}
	stateless := NewScrollTimeline(context.Background(), scroll.Get, DefaultScrollTimelineConfig(0, 100))
	scroll.Set(40)
	if got := stateless.Range(context.Background(), 0, 200)(rx.Untracked()); !almostEqual(got, 80, 1e-9) {
		t.Fatalf("stateless ScrollTimeline Range: got %v, want 80", got)
	}
}
