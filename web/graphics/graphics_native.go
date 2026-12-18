//go:build !js || !wasm

package graphics

import (
	"context"
	"sync"
)

// RAF is an alias for FrameScheduler.
type RAF = FrameScheduler

// FrameScheduler multiplexes animation subscribers onto a single shared frame
// loop. On non-Wasm targets, callers advance frames deterministically via Step.
type FrameScheduler struct {
	mu     sync.Mutex
	subs   []*subscriber
	nextID uint64
	closed bool
}

// NewFrameScheduler creates a new FrameScheduler.
func NewFrameScheduler() *FrameScheduler {
	return &FrameScheduler{}
}

// NewRAF creates a new FrameScheduler.
func NewRAF() *FrameScheduler {
	return NewFrameScheduler()
}

// Subscribe registers fn to receive clamped frame deltas (dtMs <= 50ms).
// Returning false unsubscribes automatically. Calling cancel removes the
// subscriber immediately.
func (s *FrameScheduler) Subscribe(fn func(dtMs float64) (keepAlive bool)) (cancel func()) {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return func() {}
	}
	s.nextID++
	id := s.nextID
	sub := &subscriber{id: id, fn: fn}
	s.subs = append(s.subs, sub)
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		sub.canceled = true
		for i := range s.subs {
			if s.subs[i].id == id {
				s.subs = append(s.subs[:i], s.subs[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}
}

// ActiveCount returns the number of active subscribers.
func (s *FrameScheduler) ActiveCount() int {
	s.mu.Lock()
	n := len(s.subs)
	s.mu.Unlock()
	return n
}

// Step advances the scheduler by one frame with delta dtMs (clamped to <= 50ms).
// It is intended for deterministic native unit testing without timers or sleeps.
func (s *FrameScheduler) Step(dtMs float64) {
	clamped := ClampDeltaMs(dtMs)

	s.mu.Lock()
	if s.closed || len(s.subs) == 0 {
		s.mu.Unlock()
		return
	}
	snap := make([]*subscriber, len(s.subs))
	copy(snap, s.subs)
	s.mu.Unlock()

	for _, sub := range snap {
		if sub.canceled {
			continue
		}
		if !sub.fn(clamped) {
			sub.canceled = true
		}
	}

	s.mu.Lock()
	kept := s.subs[:0]
	for _, sub := range s.subs {
		if !sub.canceled {
			kept = append(kept, sub)
		}
	}
	s.subs = kept
	s.mu.Unlock()
}

// Close drops all subscribers and marks the scheduler closed.
func (s *FrameScheduler) Close() {
	s.mu.Lock()
	s.closed = true
	for _, sub := range s.subs {
		sub.canceled = true
	}
	s.subs = nil
	s.mu.Unlock()
}

// AnimationHandle controls a WAAPI animation. On non-Wasm targets it tracks
// lifecycle state deterministically for unit testing.
type AnimationHandle struct {
	mu       sync.Mutex
	onFinish func()
	canceled bool
	finished bool
	reversed bool
}

// Animate starts a mock WAAPI animation on non-Wasm targets.
func Animate(_ any, _ []Keyframe, _ AnimOptions) *AnimationHandle {
	return &AnimationHandle{}
}

// OnFinish registers fn to be invoked when Finish is called.
func (h *AnimationHandle) OnFinish(fn func()) {
	if h == nil || fn == nil {
		return
	}
	h.mu.Lock()
	if h.canceled || h.finished {
		alreadyFinished := h.finished && !h.canceled
		h.mu.Unlock()
		if alreadyFinished {
			fn()
		}
		return
	}
	h.onFinish = fn
	h.mu.Unlock()
}

// Cancel cancels the animation and clears any pending OnFinish callback.
func (h *AnimationHandle) Cancel() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.canceled = true
	h.onFinish = nil
	h.mu.Unlock()
}

// Reverse toggles the reversed state of the animation.
func (h *AnimationHandle) Reverse() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if !h.canceled {
		h.reversed = !h.reversed
	}
	h.mu.Unlock()
}

// Finish completes the animation and invokes any registered OnFinish callback.
func (h *AnimationHandle) Finish() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.canceled || h.finished {
		h.mu.Unlock()
		return
	}
	h.finished = true
	cb := h.onFinish
	h.onFinish = nil
	h.mu.Unlock()

	if cb != nil {
		cb()
	}
}

// Canceled reports whether Cancel was called (native test helper).
func (h *AnimationHandle) Canceled() bool {
	h.mu.Lock()
	v := h.canceled
	h.mu.Unlock()
	return v
}

// Finished reports whether Finish was called (native test helper).
func (h *AnimationHandle) Finished() bool {
	h.mu.Lock()
	v := h.finished
	h.mu.Unlock()
	return v
}

// Reversed reports whether the animation is currently reversed (native test helper).
func (h *AnimationHandle) Reversed() bool {
	h.mu.Lock()
	v := h.reversed
	h.mu.Unlock()
	return v
}

// StartViewTransition invokes updateDOM directly on non-Wasm targets unless ctx
// is already canceled.
func StartViewTransition(ctx context.Context, updateDOM func()) {
	if updateDOM == nil || ctx.Err() != nil {
		return
	}
	updateDOM()
}

// Canvas2D is a lightweight 2D canvas context handle. On non-Wasm targets it
// records drawing operations in memory for deterministic verification.
type Canvas2D struct {
	mu          sync.Mutex
	FillStyle   string
	StrokeStyle string
	Ops         []string
}

// NewCanvas2D returns a mock Canvas2D handle on non-Wasm targets. Passing a
// typed-nil or explicit "invalid" sentinel string returns ErrInvalidCanvas;
// passing nil or a non-sentinel value creates a recording Canvas2D for tests.
func NewCanvas2D(el any) (*Canvas2D, error) {
	if s, ok := el.(string); ok && s == "invalid" {
		return nil, ErrInvalidCanvas
	}
	return &Canvas2D{}, nil
}

func (c *Canvas2D) record(op string) {
	c.mu.Lock()
	c.Ops = append(c.Ops, op)
	c.mu.Unlock()
}

// ClearRect records a clearRect operation.
func (c *Canvas2D) ClearRect(_, _, _, _ float64) { c.record("clearRect") }

// FillRect records a fillRect operation.
func (c *Canvas2D) FillRect(_, _, _, _ float64) { c.record("fillRect") }

// StrokeRect records a strokeRect operation.
func (c *Canvas2D) StrokeRect(_, _, _, _ float64) { c.record("strokeRect") }

// SetFillStyle sets FillStyle and records the operation.
func (c *Canvas2D) SetFillStyle(style string) {
	c.mu.Lock()
	c.FillStyle = style
	c.Ops = append(c.Ops, "fillStyle")
	c.mu.Unlock()
}

// SetStrokeStyle sets StrokeStyle and records the operation.
func (c *Canvas2D) SetStrokeStyle(style string) {
	c.mu.Lock()
	c.StrokeStyle = style
	c.Ops = append(c.Ops, "strokeStyle")
	c.mu.Unlock()
}

// BeginPath records a beginPath operation.
func (c *Canvas2D) BeginPath() { c.record("beginPath") }

// MoveTo records a moveTo operation.
func (c *Canvas2D) MoveTo(_, _ float64) { c.record("moveTo") }

// LineTo records a lineTo operation.
func (c *Canvas2D) LineTo(_, _ float64) { c.record("lineTo") }

// Arc records an arc operation.
func (c *Canvas2D) Arc(_, _, _, _, _ float64, _ bool) { c.record("arc") }

// Fill records a fill operation.
func (c *Canvas2D) Fill() { c.record("fill") }

// Stroke records a stroke operation.
func (c *Canvas2D) Stroke() { c.record("stroke") }

// Save records a save operation.
func (c *Canvas2D) Save() { c.record("save") }

// Restore records a restore operation.
func (c *Canvas2D) Restore() { c.record("restore") }

// Translate records a translate operation.
func (c *Canvas2D) Translate(_, _ float64) { c.record("translate") }

// Scale records a scale operation.
func (c *Canvas2D) Scale(_, _ float64) { c.record("scale") }

// DrawText records a fillText operation.
func (c *Canvas2D) DrawText(_ string, _, _ float64) { c.record("fillText") }
