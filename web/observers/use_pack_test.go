package observers

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestMatchMedia(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)

	m.SetMediaQuery("(orientation: landscape)", true)
	landscape := MatchMedia(ctx, "(orientation: landscape)")

	var got bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		got = landscape.Get(tr)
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
	smUp := bp.AtLeast("sm")
	mdUp := bp.AtLeast("md")
	lgUp := bp.AtLeast("lg")
	belowMd := bp.Below("md")
	unknownUp := bp.AtLeast("ultra")
	unknownBelow := bp.Below("ultra")

	if unknownUp.Peek() || unknownBelow.Peek() {
		t.Fatal("expected unknown breakpoints to return false")
	}
	// Repeated lookup should reuse cached signal.
	if bp.AtLeast("md") != mdUp || bp.Below("md") != belowMd {
		t.Fatal("expected BreakpointSet to reuse cached signals")
	}

	var active string
	var isSm, isLg, isBelowMd bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		active = bp.Active(tr)
		isSm = smUp.Get(tr)
		isLg = lgUp.Get(tr)
		isBelowMd = belowMd.Get(tr)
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
	if custom.Below("xs").Peek() {
		t.Fatal("expected Below(0px) to return false")
	}
	m.SetMediaQuery("(min-width: 0px)", true)
	if got := custom.Active(nil); got != "xs" {
		t.Fatalf("custom active = %q, want xs", got)
	}
}

func TestIdleTimeoutResetAndCleanup(t *testing.T) {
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
}

func TestElementSize(t *testing.T) {
	ctx, m, owner := testObserverCtx(t)
	el := "panel"

	size := ElementSize(ctx, el)
	var got SizeEntry
	rx.WatchSync(ctx, func(tr *rx.Track) {
		got = size.Get(tr)
	})

	if got != (SizeEntry{}) {
		t.Fatalf("initial ElementSize = %+v, want zero", got)
	}

	m.TriggerResize(el, SizeEntry{Width: 640, Height: 480})
	if !isWasmTarget() && got != (SizeEntry{Width: 640, Height: 480}) {
		t.Fatalf("updated ElementSize = %+v, want {640 480}", got)
	}

	// Nil element is safe.
	if ElementSize(ctx, nil).Peek() != (SizeEntry{}) {
		t.Fatal("expected zero SizeEntry for nil element")
	}

	// Cleanup unsubscribes.
	owner.Dispose()
	m.TriggerResize(el, SizeEntry{Width: 10, Height: 20})
	if !isWasmTarget() && got != (SizeEntry{Width: 640, Height: 480}) {
		t.Fatalf("expected no ElementSize updates after owner dispose, got %+v", got)
	}
}
