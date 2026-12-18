//go:build !js || !wasm

package graphics

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestClampDeltaMs(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{-10, 0},
		{0, 0},
		{16.67, 16.67},
		{50, 50},
		{1200, MaxFrameDeltaMs},
	}
	for _, tc := range cases {
		if got := ClampDeltaMs(tc.in); got != tc.want {
			t.Errorf("ClampDeltaMs(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFrameSchedulerLifecycle(t *testing.T) {
	before := runtime.NumGoroutine()
	raf := NewRAF()
	defer raf.Close()

	// Nil callback is a safe no-op.
	noop := raf.Subscribe(nil)
	noop()
	if got := raf.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after nil subscribe = %d, want 0", got)
	}

	// Stepping with 0 subscribers is a no-op.
	raf.Step(16)

	var deltas []float64
	var cancelSelf func()
	cancelSelf = raf.Subscribe(func(dtMs float64) bool {
		deltas = append(deltas, dtMs)
		cancelSelf()
		return true
	})

	calls := 0
	raf.Subscribe(func(dtMs float64) bool {
		calls++
		return calls < 2
	})

	if got := raf.ActiveCount(); got != 2 {
		t.Fatalf("ActiveCount = %d, want 2", got)
	}

	// Step 1: dt=200ms should be clamped to 50ms; first sub cancels itself, second stays alive.
	raf.Step(200)
	if len(deltas) != 1 || deltas[0] != MaxFrameDeltaMs {
		t.Fatalf("deltas = %v, want [%v]", deltas, MaxFrameDeltaMs)
	}
	if got := raf.ActiveCount(); got != 1 {
		t.Fatalf("ActiveCount after step 1 = %d, want 1", got)
	}

	// Step 2: second sub returns false and is removed.
	raf.Step(16)
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if got := raf.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after step 2 = %d, want 0", got)
	}

	raf.Close()
	cAfter := raf.Subscribe(func(float64) bool { return true })
	cAfter()
	if got := raf.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after Close = %d, want 0", got)
	}

	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines leaked: before=%d, after=%d", before, after)
	}
}

func TestWAAPIAnimationHandle(t *testing.T) {
	h := Animate(nil, []Keyframe{
		{"opacity": "0"},
		{"opacity": "1"},
	}, AnimOptions{
		Duration:  250 * time.Millisecond,
		Easing:    "ease-out",
		Fill:      "forwards",
		Composite: "add",
	})

	finished := 0
	h.OnFinish(func() { finished++ })
	h.Reverse()
	if !h.Reversed() {
		t.Fatalf("Reversed() = false, want true")
	}
	h.Finish()
	if !h.Finished() || finished != 1 {
		t.Fatalf("Finished=%v finished=%d, want true, 1", h.Finished(), finished)
	}

	// Registering OnFinish after already finished invokes immediately.
	h.OnFinish(func() { finished++ })
	if finished != 2 {
		t.Fatalf("finished after late OnFinish = %d, want 2", finished)
	}

	h2 := Animate(nil, nil, AnimOptions{})
	canceledFinish := 0
	h2.OnFinish(func() { canceledFinish++ })
	h2.Cancel()
	h2.Finish()
	if !h2.Canceled() || canceledFinish != 0 {
		t.Fatalf("Canceled=%v canceledFinish=%d, want true, 0", h2.Canceled(), canceledFinish)
	}
}

func TestStartViewTransition(t *testing.T) {
	ran := false
	StartViewTransition(context.Background(), func() { ran = true })
	if !ran {
		t.Fatalf("StartViewTransition did not run updateDOM")
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	ranCanceled := false
	StartViewTransition(canceled, func() { ranCanceled = true })
	if ranCanceled {
		t.Fatalf("StartViewTransition ran updateDOM on canceled context")
	}
}

func TestCanvas2D(t *testing.T) {
	if _, err := NewCanvas2D("invalid"); !errors.Is(err, ErrInvalidCanvas) {
		t.Fatalf("NewCanvas2D(\"invalid\") err = %v, want ErrInvalidCanvas", err)
	}

	c, err := NewCanvas2D(nil)
	if err != nil {
		t.Fatalf("NewCanvas2D(nil) err = %v, want nil", err)
	}

	c.Save()
	c.ClearRect(0, 0, 100, 100)
	c.SetFillStyle("#ff0000")
	c.FillRect(10, 10, 20, 20)
	c.SetStrokeStyle("#00ff00")
	c.StrokeRect(5, 5, 30, 30)
	c.BeginPath()
	c.MoveTo(0, 0)
	c.LineTo(10, 10)
	c.Arc(20, 20, 5, 0, 3.14, false)
	c.Fill()
	c.Stroke()
	c.Translate(2, 3)
	c.Scale(1.5, 1.5)
	c.DrawText("hi", 10, 20)
	c.Restore()

	wantOps := []string{
		"save", "clearRect", "fillStyle", "fillRect",
		"strokeStyle", "strokeRect", "beginPath", "moveTo",
		"lineTo", "arc", "fill", "stroke",
		"translate", "scale", "fillText", "restore",
	}
	if !reflect.DeepEqual(c.Ops, wantOps) {
		t.Fatalf("Ops = %v, want %v", c.Ops, wantOps)
	}
	if c.FillStyle != "#ff0000" || c.StrokeStyle != "#00ff00" {
		t.Fatalf("styles = (%q, %q), want (#ff0000, #00ff00)", c.FillStyle, c.StrokeStyle)
	}
}
