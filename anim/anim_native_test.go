//go:build !js || !wasm

package anim

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

func TestSpringSignalFrameSchedulerStepAndUnsubscribe(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sched := graphics.NewFrameScheduler()
	ctx = WithFrameScheduler(ctx, sched)

	target := rx.New(0.0)
	spring := NewSpringSignal(ctx, SpringDefault, target.Get)

	var trackedVal float64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		trackedVal = spring.Get(tr)
	})
	if trackedVal != 0 {
		t.Fatalf("initial Get: got %v, want 0", trackedVal)
	}
	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("initial Settled: got false, want true")
	}
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("initial ActiveCount: got %d, want 0", got)
	}

	target.Set(100.0)
	if spring.IsSettled(rx.Untracked()) {
		t.Fatalf("after target change Settled: got true, want false")
	}
	if got := sched.ActiveCount(); got != 1 {
		t.Fatalf("active ActiveCount: got %d, want 1", got)
	}

	for i := 0; i < 300 && !spring.IsSettled(rx.Untracked()); i++ {
		sched.Step(16.67)
	}

	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("spring did not settle within 300 frames (pos=%v)", spring.Peek())
	}
	if trackedVal != 100.0 {
		t.Fatalf("tracked Get after settle: got %v, want 100.0", trackedVal)
	}
	if got := sched.ActiveCount(); got != 0 {
		t.Fatalf("settled ActiveCount: got %d, want 0 (0%% idle CPU)", got)
	}
}
