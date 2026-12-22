//go:build js && wasm

package graphics

import (
	"context"
	"sync"
	"syscall/js"
)

// RAF is an alias for FrameScheduler.
type RAF = FrameScheduler

// FrameScheduler multiplexes animation subscribers onto a single shared
// requestAnimationFrame callback and idles at 0% CPU when no subscribers are active.
type FrameScheduler struct {
	mu        sync.Mutex
	subs      []*subscriber
	nextID    uint64
	scheduled bool
	rafID     js.Value
	prevTs    float64
	rafFunc   js.Func
	hasFunc   bool
	closed    bool
}

// NewFrameScheduler creates a new RequestAnimationFrame scheduler.
func NewFrameScheduler() *FrameScheduler {
	return &FrameScheduler{}
}

// NewRAF creates a new RequestAnimationFrame scheduler.
func NewRAF() *FrameScheduler {
	return NewFrameScheduler()
}

// Subscribe registers fn to be called on each animation frame with the clamped
// delta time (dtMs <= 50ms). Returning false from fn unsubscribes automatically.
// Calling the returned cancel function removes the subscriber immediately.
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
	if !s.scheduled {
		s.ensureFuncLocked()
		s.scheduled = true
		s.prevTs = 0
		s.scheduleRAFLocked()
	}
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
		shouldCancel := len(s.subs) == 0 && s.scheduled
		rafID := s.rafID
		if shouldCancel {
			s.scheduled = false
			s.rafID = js.Undefined()
			s.prevTs = 0
		}
		s.mu.Unlock()

		if shouldCancel && !rafID.IsUndefined() && !rafID.IsNull() {
			js.Global().Call("cancelAnimationFrame", rafID)
		}
	}
}

// ActiveCount returns the number of active frame subscribers.
func (s *FrameScheduler) ActiveCount() int {
	s.mu.Lock()
	n := len(s.subs)
	s.mu.Unlock()
	return n
}

// Close cancels any pending animation frame, drops all subscribers, and releases
// the shared js.Func callback.
func (s *FrameScheduler) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	for _, sub := range s.subs {
		sub.canceled = true
	}
	s.subs = nil
	scheduled := s.scheduled
	s.scheduled = false
	rafID := s.rafID
	s.rafID = js.Undefined()
	hasFunc := s.hasFunc
	rafFunc := s.rafFunc
	s.hasFunc = false
	s.mu.Unlock()

	if scheduled && !rafID.IsUndefined() && !rafID.IsNull() {
		js.Global().Call("cancelAnimationFrame", rafID)
	}
	if hasFunc {
		rafFunc.Release()
	}
}

func (s *FrameScheduler) ensureFuncLocked() {
	if s.hasFunc {
		return
	}
	s.hasFunc = true
	s.rafFunc = js.FuncOf(func(_ js.Value, args []js.Value) any {
		ts := 0.0
		if len(args) > 0 && args[0].Type() == js.TypeNumber {
			ts = args[0].Float()
		}
		s.tick(ts)
		return nil
	})
}

func (s *FrameScheduler) scheduleRAFLocked() {
	if s.closed || !s.scheduled {
		return
	}
	rafFn := js.Global().Get("requestAnimationFrame")
	if rafFn.Type() != js.TypeFunction {
		return
	}
	s.rafID = rafFn.Invoke(s.rafFunc)
}

func (s *FrameScheduler) tick(ts float64) {
	s.mu.Lock()
	if s.closed || !s.scheduled {
		s.mu.Unlock()
		return
	}
	dtMs := 16.666666666666668
	if s.prevTs > 0 && ts >= s.prevTs {
		dtMs = ClampDeltaMs(ts - s.prevTs)
	}
	s.prevTs = ts

	snap := make([]*subscriber, len(s.subs))
	copy(snap, s.subs)
	s.mu.Unlock()

	for _, sub := range snap {
		if sub.canceled {
			continue
		}
		if !sub.fn(dtMs) {
			sub.canceled = true
		}
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	kept := s.subs[:0]
	for _, sub := range s.subs {
		if !sub.canceled {
			kept = append(kept, sub)
		}
	}
	s.subs = kept
	if len(s.subs) == 0 {
		s.scheduled = false
		s.rafID = js.Undefined()
		s.prevTs = 0
		s.mu.Unlock()
		return
	}
	s.scheduleRAFLocked()
	s.mu.Unlock()
}

// AnimationHandle controls a running Web Animations API (WAAPI) animation.
type AnimationHandle struct {
	mu         sync.Mutex
	anim       js.Value
	onFinish   func()
	finishFunc js.Func
	cancelFunc js.Func
	hasFinish  bool
	closed     bool
	canceled   bool
}

// Animate starts a WAAPI animation on el (a js.Value or an object implementing
// JS() js.Value) and returns an AnimationHandle.
func Animate(el any, keyframes []Keyframe, opts AnimOptions) *AnimationHandle {
	target := unwrapJS(el)
	if target.IsUndefined() || target.IsNull() || target.Get("animate").IsUndefined() {
		// The element cannot animate, so its finish event would never arrive.
		// Run the animation on a detached <div> instead: it completes on the
		// next frame, like a real element, and OnFinish stays asynchronous.
		target = detachedAnimTarget()
		if target.IsUndefined() {
			return &AnimationHandle{closed: true}
		}
	}

	kfArr := js.Global().Get("Array").New(len(keyframes))
	objCtor := js.Global().Get("Object")
	for i, kf := range keyframes {
		obj := objCtor.New()
		for k, v := range kf {
			obj.Set(k, v)
		}
		kfArr.SetIndex(i, obj)
	}

	optObj := objCtor.New()
	if opts.Duration > 0 {
		optObj.Set("duration", float64(opts.Duration.Microseconds())/1000.0)
	} else {
		optObj.Set("duration", 0)
	}
	if opts.Delay > 0 {
		optObj.Set("delay", float64(opts.Delay.Microseconds())/1000.0)
	}
	if opts.Easing != "" {
		optObj.Set("easing", opts.Easing)
	}
	if opts.Fill != "" {
		optObj.Set("fill", opts.Fill)
	}
	if opts.Composite != "" {
		optObj.Set("composite", opts.Composite)
	}

	anim := target.Call("animate", kfArr, optObj)
	return &AnimationHandle{anim: anim}
}

// detachedAnimTarget returns a detached <div> that supports animate, or
// undefined when no DOM with the Web Animations API is available.
func detachedAnimTarget() js.Value {
	doc := js.Global().Get("document")
	if doc.IsUndefined() {
		return doc
	}
	return doc.Call("createElement", "div")
}

// OnFinish registers fn to run when the animation finishes. All underlying
// js.Func callbacks are released synchronously on finish or cancel without
// awaiting the .finished Promise.
func (h *AnimationHandle) OnFinish(fn func()) {
	if h == nil || fn == nil {
		return
	}
	h.mu.Lock()
	if h.closed || h.anim.IsUndefined() || h.anim.IsNull() {
		h.mu.Unlock()
		return
	}
	h.onFinish = fn
	if h.hasFinish {
		h.mu.Unlock()
		return
	}
	h.hasFinish = true
	h.finishFunc = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		cb := h.releaseCallbacks(true)
		if cb != nil {
			cb()
		}
		return nil
	})
	h.cancelFunc = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		h.releaseCallbacks(false)
		return nil
	})
	h.anim.Set("onfinish", h.finishFunc)
	h.anim.Set("oncancel", h.cancelFunc)
	h.mu.Unlock()
}

// Cancel immediately cancels the animation and releases any registered callbacks.
func (h *AnimationHandle) Cancel() {
	if h == nil {
		return
	}
	h.mu.Lock()
	anim := h.anim
	canceled := h.canceled
	h.canceled = true
	h.closed = true
	h.mu.Unlock()

	h.releaseCallbacks(false)
	// A finished animation is closed but still applied when its fill holds the
	// end state, so Cancel must reach the JS animation after a finish too.
	if !canceled && !anim.IsUndefined() && !anim.IsNull() && !anim.Get("cancel").IsUndefined() {
		anim.Call("cancel")
	}
}

// Reverse reverses the playback direction of the animation.
func (h *AnimationHandle) Reverse() {
	if h == nil {
		return
	}
	h.mu.Lock()
	anim := h.anim
	closed := h.closed
	h.mu.Unlock()
	if !closed && !anim.IsUndefined() && !anim.IsNull() && !anim.Get("reverse").IsUndefined() {
		anim.Call("reverse")
	}
}

// Finish jumps the animation to its end state.
func (h *AnimationHandle) Finish() {
	if h == nil {
		return
	}
	h.mu.Lock()
	anim := h.anim
	closed := h.closed
	h.mu.Unlock()
	if !closed && !anim.IsUndefined() && !anim.IsNull() && !anim.Get("finish").IsUndefined() {
		anim.Call("finish")
	}
}

func (h *AnimationHandle) releaseCallbacks(invoke bool) func() {
	h.mu.Lock()
	has := h.hasFinish
	finishFunc := h.finishFunc
	cancelFunc := h.cancelFunc
	anim := h.anim
	cb := h.onFinish
	h.hasFinish = false
	h.onFinish = nil
	h.closed = true
	h.mu.Unlock()

	if !anim.IsUndefined() && !anim.IsNull() && has {
		anim.Set("onfinish", js.Null())
		anim.Set("oncancel", js.Null())
	}
	if has {
		finishFunc.Release()
		cancelFunc.Release()
	}
	if invoke {
		return cb
	}
	return nil
}

var (
	vtMu     sync.Mutex
	activeVT js.Value
)

// StartViewTransition wraps updateDOM in document.startViewTransition when
// supported, canceling any superseded transition via skipTransition() and
// swallowing AbortError rejections. When unsupported, updateDOM runs directly.
func StartViewTransition(ctx context.Context, updateDOM func()) {
	if updateDOM == nil || ctx.Err() != nil {
		return
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() || doc.Get("startViewTransition").IsUndefined() {
		updateDOM()
		return
	}

	vtMu.Lock()
	prev := activeVT
	activeVT = js.Undefined()
	vtMu.Unlock()

	if !prev.IsUndefined() && !prev.IsNull() && !prev.Get("skipTransition").IsUndefined() {
		prev.Call("skipTransition")
	}

	var updateFn js.Func
	updateFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		defer updateFn.Release()
		updateDOM()
		return nil
	})

	vt := doc.Call("startViewTransition", updateFn)
	vtMu.Lock()
	activeVT = vt
	vtMu.Unlock()

	// Swallow AbortError on finished/ready promises and release handlers synchronously.
	swallowAbort := func(promise js.Value) {
		if promise.IsUndefined() || promise.IsNull() || promise.Get("then").IsUndefined() {
			return
		}
		var settleFn js.Func
		var once sync.Once
		settleFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			once.Do(func() {
				settleFn.Release()
			})
			return nil
		})
		promise.Call("then", settleFn, settleFn)
	}
	swallowAbort(vt.Get("ready"))
	finished := vt.Get("finished")
	if !finished.IsUndefined() && !finished.IsNull() && !finished.Get("then").IsUndefined() {
		var finallyFn js.Func
		var once sync.Once
		finallyFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			once.Do(func() {
				finallyFn.Release()
				vtMu.Lock()
				if activeVT.Equal(vt) {
					activeVT = js.Undefined()
				}
				vtMu.Unlock()
			})
			return nil
		})
		finished.Call("then", finallyFn, finallyFn)
	} else {
		swallowAbort(finished)
	}
}

// Canvas2D is a lightweight handle around a 2D canvas rendering context.
type Canvas2D struct {
	ctx js.Value
}

// NewCanvas2D obtains a 2D rendering context from an HTMLCanvasElement (js.Value
// or JS() js.Value).
func NewCanvas2D(el any) (*Canvas2D, error) {
	canvas := unwrapJS(el)
	if canvas.IsUndefined() || canvas.IsNull() || canvas.Get("getContext").IsUndefined() {
		return nil, ErrInvalidCanvas
	}
	ctx := canvas.Call("getContext", "2d")
	if ctx.IsUndefined() || ctx.IsNull() {
		return nil, ErrInvalidCanvas
	}
	return &Canvas2D{ctx: ctx}, nil
}

// ClearRect clears the specified rectangular area, making it fully transparent.
func (c *Canvas2D) ClearRect(x, y, w, h float64) { c.ctx.Call("clearRect", x, y, w, h) }

// FillRect draws a filled rectangle at (x, y) with size (w, h).
func (c *Canvas2D) FillRect(x, y, w, h float64) { c.ctx.Call("fillRect", x, y, w, h) }

// StrokeRect strokes a rectangle outline at (x, y) with size (w, h).
func (c *Canvas2D) StrokeRect(x, y, w, h float64) { c.ctx.Call("strokeRect", x, y, w, h) }

// SetFillStyle sets the CSS color or style used to fill shapes.
func (c *Canvas2D) SetFillStyle(style string) { c.ctx.Set("fillStyle", style) }

// SetStrokeStyle sets the CSS color or style used to stroke shapes.
func (c *Canvas2D) SetStrokeStyle(style string) { c.ctx.Set("strokeStyle", style) }

// BeginPath starts a new path by emptying the list of sub-paths.
func (c *Canvas2D) BeginPath() { c.ctx.Call("beginPath") }

// MoveTo begins a new sub-path at (x, y).
func (c *Canvas2D) MoveTo(x, y float64) { c.ctx.Call("moveTo", x, y) }

// LineTo connects the last point in the current sub-path to (x, y).
func (c *Canvas2D) LineTo(x, y float64) { c.ctx.Call("lineTo", x, y) }

// Arc adds a circular arc to the current sub-path.
func (c *Canvas2D) Arc(x, y, radius, startAngle, endAngle float64, counterclockwise bool) {
	c.ctx.Call("arc", x, y, radius, startAngle, endAngle, counterclockwise)
}

// Fill fills the current path with the current fillStyle.
func (c *Canvas2D) Fill() { c.ctx.Call("fill") }

// Stroke strokes the current path with the current strokeStyle.
func (c *Canvas2D) Stroke() { c.ctx.Call("stroke") }

// Save pushes the current drawing state onto the state stack.
func (c *Canvas2D) Save() { c.ctx.Call("save") }

// Restore pops the most recently saved drawing state from the stack.
func (c *Canvas2D) Restore() { c.ctx.Call("restore") }

// Translate adds a translation transformation to the current matrix.
func (c *Canvas2D) Translate(x, y float64) { c.ctx.Call("translate", x, y) }

// Scale adds a scaling transformation to the canvas units.
func (c *Canvas2D) Scale(x, y float64) { c.ctx.Call("scale", x, y) }

// DrawText draws filled text at (x, y) using the current fillStyle and font.
func (c *Canvas2D) DrawText(text string, x, y float64) { c.ctx.Call("fillText", text, x, y) }

func unwrapJS(el any) js.Value {
	switch v := el.(type) {
	case js.Value:
		return v
	case interface{ JS() js.Value }:
		return v.JS()
	case interface{ JS() (js.Value, bool) }:
		if val, ok := v.JS(); ok {
			return val
		}
		return js.Undefined()
	case interface{ RawJS() (any, bool) }:
		if raw, ok := v.RawJS(); ok {
			if val, ok := raw.(js.Value); ok {
				return val
			}
		}
		return js.Undefined()
	default:
		return js.Undefined()
	}
}
