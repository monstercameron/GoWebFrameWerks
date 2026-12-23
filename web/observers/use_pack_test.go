package observers

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestMatchMedia(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)

	m.SetMediaQuery("(orientation: landscape)", true)
	landscape := MatchMedia(ctx, "(orientation: landscape)")

	var got bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		got = landscape(tr)
	})

	if isWasmTarget() {
		owner.Dispose()
		return
	}

	if !got {
		t.Fatal("initial MatchMedia = false, want true")
	}
	m.SetMediaQuery("(orientation: landscape)", false)
	if got {
		t.Fatal("updated MatchMedia = true, want false")
	}

	owner.Dispose()
	m.SetMediaQuery("(orientation: landscape)", true)
	if got {
		t.Fatal("expected no MatchMedia updates after owner dispose")
	}
}

func TestBreakpointsDefaultAndCustom(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)

	bp := Breakpoints(ctx, nil) // DefaultBreakpoints
	smUp := rx.At(bp.IsAtLeast, "sm")
	mdUp := rx.At(bp.IsAtLeast, "md")
	lgUp := rx.At(bp.IsAtLeast, "lg")
	belowMd := rx.At(bp.IsBelow, "md")
	unknownUp := rx.At(bp.IsAtLeast, "ultra")
	unknownBelow := rx.At(bp.IsBelow, "ultra")

	if unknownUp(rx.Untracked()) || unknownBelow(rx.Untracked()) {
		t.Fatal("expected unknown breakpoints to return false")
	}
	// A repeated lookup reads the cached query and so agrees with the first.
	if bp.IsAtLeast(rx.Untracked(), "md") != mdUp(rx.Untracked()) || bp.IsBelow(rx.Untracked(), "md") != belowMd(rx.Untracked()) {
		t.Fatal("expected a repeated BreakpointSet lookup to agree with the first")
	}

	var active string
	var isSm, isLg, isBelowMd bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		active = bp.Active(tr)
		isSm = smUp(tr)
		isLg = lgUp(tr)
		isBelowMd = belowMd(tr)
	})

	if isWasmTarget() {
		owner.Dispose()
		return
	}

	if active != "" || isSm || isLg || isBelowMd {
		t.Fatalf("initial breakpoint state: active=%q sm=%v lg=%v belowMd=%v", active, isSm, isLg, isBelowMd)
	}

	// Simulate 700px viewport: sm matches, below md matches, active == "sm".
	m.SetMediaQuery("(min-width: 640px)", true)
	m.SetMediaQuery("(max-width: 767px)", true)
	if active != "sm" || !isSm || isLg || !isBelowMd {
		t.Fatalf("at 700px: active=%q sm=%v lg=%v belowMd=%v", active, isSm, isLg, isBelowMd)
	}

	// Simulate 1100px viewport: sm, md, lg match, active == "lg".
	m.SetMediaQuery("(min-width: 768px)", true)
	m.SetMediaQuery("(min-width: 1024px)", true)
	m.SetMediaQuery("(max-width: 767px)", false)
	if active != "lg" || !isLg || isBelowMd {
		t.Fatalf("at 1100px: active=%q lg=%v belowMd=%v", active, isLg, isBelowMd)
	}

	// Custom breakpoints including 0px edge case for Below.
	custom := Breakpoints(ctx, map[string]int{"xs": 0, "wide": 1000})
	if custom.IsBelow(rx.Untracked(), "xs") {
		t.Fatal("expected Below(0px) to return false")
	}
	m.SetMediaQuery("(min-width: 0px)", true)
	if got := custom.Active(nil); got != "xs" {
		t.Fatalf("custom active = %q, want xs", got)
	}
}

func TestIdleTimeoutResetAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, _, owner := testObserverCtx(t)

		idle := Idle(ctx, 40*time.Millisecond)
		startActive := idle.LastActive(nil)
		if idle.IsIdle(nil) {
			t.Fatal("expected initially not idle")
		}
		if startActive.IsZero() {
			t.Fatal("expected non-zero initial LastActive")
		}

		// Reset before timeout keeps user active and advances LastActive.
		time.Sleep(15 * time.Millisecond)
		idle.Reset()
		afterReset := idle.LastActive(nil)
		if afterReset.Before(startActive) {
			t.Fatal("expected LastActive to advance on Reset")
		}
		if idle.IsIdle(nil) {
			t.Fatal("expected not idle immediately after Reset")
		}

		// Wait past timeout: transitions to idle.
		time.Sleep(70 * time.Millisecond)
		if !idle.IsIdle(nil) {
			t.Fatal("expected IsIdle=true after timeout")
		}

		// Reset while idle clears idle state.
		idle.Reset()
		if idle.IsIdle(nil) {
			t.Fatal("expected IsIdle=false after Reset")
		}

		// Disposing owner stops timer cleanly; Reset after dispose is a no-op.
		owner.Dispose()
		time.Sleep(70 * time.Millisecond)
		if idle.IsIdle(nil) {
			t.Fatal("expected idle timer to stop after owner dispose")
		}
		idle.Reset()

		// Context cancellation cleanup path (without Owner).
		cctx, cancel := context.WithCancel(context.Background())
		cIdle := Idle(cctx, 40*time.Millisecond)
		cancel()
		time.Sleep(60 * time.Millisecond)
		if cIdle.IsIdle(nil) {
			t.Fatal("expected idle timer to stop after context cancel")
		}
	})
}

func TestElementSize(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)
	el := new(h.ElRef)

	size := ElementSize(ctx, el)
	var got SizeEntry
	rx.WatchSync(ctx, func(tr *rx.Track) {
		got = size(tr)
	})

	if got != (SizeEntry{}) {
		t.Fatalf("initial ElementSize = %+v, want zero", got)
	}

	m.TriggerResize(el, SizeEntry{Width: 640, Height: 480})
	if !isWasmTarget() && got != (SizeEntry{Width: 640, Height: 480}) {
		t.Fatalf("updated ElementSize = %+v, want {640 480}", got)
	}

	// Nil element is safe.
	if ElementSize(ctx, nil)(rx.Untracked()) != (SizeEntry{}) {
		t.Fatal("expected zero SizeEntry for nil element")
	}

	// Cleanup unsubscribes.
	owner.Dispose()
	m.TriggerResize(el, SizeEntry{Width: 10, Height: 20})
	if !isWasmTarget() && got != (SizeEntry{Width: 640, Height: 480}) {
		t.Fatalf("expected no ElementSize updates after owner dispose, got %+v", got)
	}
}

func TestResizeGroup(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)
	var got []ResizeGroupEntry
	g := ObserveResizeGroup(ctx, func(changes []ResizeGroupEntry) { got = append(got, changes...) })
	if id := g.Observe(nil); id != 0 {
		t.Fatalf("Observe(nil): got %d, want 0", id)
	}
	if isWasmTarget() {
		return // Real elements are covered by tests/browser/virtual-measure.test.mjs.
	}
	refA, refB := new(h.ElRef), new(h.ElRef)
	a, b := g.Observe(refA), g.Observe(refB)
	if a == 0 || a == b {
		t.Fatalf("IDs: got %d and %d, want two different ones", a, b)
	}
	m.TriggerResize(refB, SizeEntry{Width: 3, Height: 4})
	g.Unobserve(b)
	g.Unobserve(b)
	m.TriggerResize(refB, SizeEntry{Width: 5, Height: 6})
	if len(got) != 1 || got[0] != (ResizeGroupEntry{ID: b, Size: SizeEntry{Width: 3, Height: 4}}) {
		t.Fatalf("changes: got %+v, want one for ID %d", got, b)
	}

	owner.Dispose()
	m.TriggerResize(refA, SizeEntry{Width: 1, Height: 1})
	if len(got) != 1 {
		t.Fatalf("changes after disposal: got %+v", got)
	}
	if id := g.Observe(new(h.ElRef)); id != 0 {
		t.Fatalf("Observe after disposal: got %d, want 0", id)
	}
}
