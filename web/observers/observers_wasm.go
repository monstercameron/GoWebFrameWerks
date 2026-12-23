//go:build js && wasm

package observers

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Mocks is a no-op handle on js/wasm where real browser observers are used.
type Mocks struct{}

// NewMocks returns a Mocks handle for API parity with native builds.
func NewMocks() *Mocks {
	return &Mocks{}
}

// WithMocks returns ctx unchanged on js/wasm.
func WithMocks(ctx context.Context, _ *Mocks) context.Context {
	return ctx
}

// TriggerIntersection is a no-op on js/wasm.
func (m *Mocks) TriggerIntersection(_ any, _ IntersectionEntry) {}

// TriggerResize is a no-op on js/wasm.
func (m *Mocks) TriggerResize(_ any, _ SizeEntry) {}

// TriggerMutation is a no-op on js/wasm.
func (m *Mocks) TriggerMutation(_ any) {}

// SetMediaQuery is a no-op on js/wasm.
func (m *Mocks) SetMediaQuery(_ string, _ bool) {}

// SetReducedMotion is a no-op on js/wasm.
func (m *Mocks) SetReducedMotion(_ bool) {}

// SetPrefersDark is a no-op on js/wasm.
func (m *Mocks) SetPrefersDark(_ bool) {}

// SetPrefersHighContrast is a no-op on js/wasm.
func (m *Mocks) SetPrefersHighContrast(_ bool) {}

// SetViewportSize is a no-op on js/wasm.
func (m *Mocks) SetViewportSize(_ SizeEntry) {}

// SetWindowFocused is a no-op on js/wasm.
func (m *Mocks) SetWindowFocused(_ bool) {}

// SetPageVisible is a no-op on js/wasm.
func (m *Mocks) SetPageVisible(_ bool) {}

// ObserveIntersection observes el with browser IntersectionObserver. el is the
// *h.ElRef from h.OnMount, a js.Value, or a value with a JS method that returns
// js.Value or (js.Value, bool); opts.Root takes the same values. A reference
// whose element is mounted right after this call works too. For a value that
// cannot be observed, the browser console gets a warning and the getter keeps
// its zero value.
func ObserveIntersection(ctx context.Context, el any, opts IntersectionOpts) rx.Getter[IntersectionEntry] {
	sig := rx.New(IntersectionEntry{})
	observeElement(ctx, "ObserveIntersection", el, opts.Root, func(el, root js.Value) func() {
		ctor := js.Global().Get("IntersectionObserver")
		if ctor.Type() != js.TypeFunction {
			return func() {}
		}
		cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) == 0 {
				return nil
			}
			entries := args[0]
			n := entries.Length()
			if n == 0 {
				return nil
			}
			last := entries.Index(n - 1)
			sig.Set(IntersectionEntry{
				IsIntersecting: last.Get("isIntersecting").Bool(),
				Ratio:          last.Get("intersectionRatio").Float(),
			})
			return nil
		})

		jsOpts := js.Global().Get("Object").New()
		if !root.IsUndefined() {
			jsOpts.Set("root", root)
		}
		if opts.RootMargin != "" {
			jsOpts.Set("rootMargin", opts.RootMargin)
		}
		if len(opts.Thresholds) > 0 {
			arr := js.Global().Get("Array").New(len(opts.Thresholds))
			for i, th := range opts.Thresholds {
				arr.SetIndex(i, th)
			}
			jsOpts.Set("threshold", arr)
		}

		obs := ctor.New(cb, jsOpts)
		obs.Call("observe", el)
		return func() {
			obs.Call("disconnect")
			cb.Release()
		}
	})
	return sig.Get
}

// ObserveResize observes el with browser ResizeObserver. It accepts the same
// values as ObserveIntersection and warns in the same way.
func ObserveResize(ctx context.Context, el any) rx.Getter[SizeEntry] {
	sig := rx.New(SizeEntry{})
	observeElement(ctx, "ObserveResize", el, nil, func(el, _ js.Value) func() {
		ctor := js.Global().Get("ResizeObserver")
		if ctor.Type() != js.TypeFunction {
			return func() {}
		}
		cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) == 0 {
				return nil
			}
			entries := args[0]
			n := entries.Length()
			if n == 0 {
				return nil
			}
			rect := entries.Index(n - 1).Get("contentRect")
			if rect.IsUndefined() || rect.IsNull() {
				return nil
			}
			sig.Set(SizeEntry{
				Width:  rect.Get("width").Float(),
				Height: rect.Get("height").Float(),
			})
			return nil
		})

		obs := ctor.New(cb)
		obs.Call("observe", el)
		return func() {
			obs.Call("disconnect")
			cb.Release()
		}
	})
	return sig.Get
}

// ObserveMutation observes DOM mutations on el and invokes fn on each batch. It
// accepts the same values as ObserveIntersection and warns in the same way.
func ObserveMutation(ctx context.Context, el any, opts MutationOpts, fn func()) func() {
	if fn == nil {
		return func() {}
	}
	return observeElement(ctx, "ObserveMutation", el, nil, func(el, _ js.Value) func() {
		ctor := js.Global().Get("MutationObserver")
		if ctor.Type() != js.TypeFunction {
			return func() {}
		}
		cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			fn()
			return nil
		})

		jsOpts := js.Global().Get("Object").New()
		jsOpts.Set("childList", opts.ChildList)
		jsOpts.Set("attributes", opts.Attributes)
		jsOpts.Set("characterData", opts.CharacterData)
		jsOpts.Set("subtree", opts.Subtree)
		if len(opts.AttributeFilter) > 0 {
			arr := js.Global().Get("Array").New(len(opts.AttributeFilter))
			for i, a := range opts.AttributeFilter {
				arr.SetIndex(i, a)
			}
			jsOpts.Set("attributeFilter", arr)
		}

		obs := ctor.New(cb)
		obs.Call("observe", el, jsOpts)
		return func() {
			obs.Call("disconnect")
			cb.Release()
		}
	})
}

// MediaQuery returns a getter backed by window.matchMedia.
func MediaQuery(ctx context.Context, query string) rx.Getter[bool] {
	win := js.Global()
	if win.IsUndefined() || win.IsNull() || query == "" {
		return rx.New(false).Get
	}
	mm := win.Get("matchMedia")
	if mm.Type() != js.TypeFunction {
		return rx.New(false).Get
	}
	mql := win.Call("matchMedia", query)
	sig := rx.New(mql.Get("matches").Bool())
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			sig.Set(args[0].Get("matches").Bool())
		}
		return nil
	})
	mql.Call("addEventListener", "change", cb)
	registerCleanup(ctx, func() {
		mql.Call("removeEventListener", "change", cb)
		cb.Release()
	})
	return sig.Get
}

// PageVisibility returns a getter tracking document.visibilityState.
func PageVisibility(ctx context.Context) rx.Getter[bool] {
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return rx.New(true).Get
	}
	initial := doc.Get("visibilityState").String() != "hidden"
	sig := rx.New(initial)
	cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sig.Set(doc.Get("visibilityState").String() != "hidden")
		return nil
	})
	doc.Call("addEventListener", "visibilitychange", cb)
	registerCleanup(ctx, func() {
		doc.Call("removeEventListener", "visibilitychange", cb)
		cb.Release()
	})
	return sig.Get
}

// ViewportSize returns a getter tracking window.innerWidth
// and window.innerHeight via the window resize event.
func ViewportSize(ctx context.Context) rx.Getter[SizeEntry] {
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return rx.New(SizeEntry{}).Get
	}
	readSize := func() SizeEntry {
		var s SizeEntry
		if w := win.Get("innerWidth"); w.Type() == js.TypeNumber {
			s.Width = w.Float()
		}
		if h := win.Get("innerHeight"); h.Type() == js.TypeNumber {
			s.Height = h.Float()
		}
		return s
	}
	sig := rx.New(readSize())
	if win.Get("addEventListener").Type() != js.TypeFunction {
		return sig.Get
	}
	cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sig.Set(readSize())
		return nil
	})
	win.Call("addEventListener", "resize", cb)
	registerCleanup(ctx, func() {
		if win.Get("removeEventListener").Type() == js.TypeFunction {
			win.Call("removeEventListener", "resize", cb)
		}
		cb.Release()
	})
	return sig.Get
}

// WindowFocused returns a getter tracking document.hasFocus()
// and window focus/blur events.
func WindowFocused(ctx context.Context) rx.Getter[bool] {
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return rx.New(true).Get
	}
	initial := true
	doc := win.Get("document")
	if !doc.IsUndefined() && !doc.IsNull() && doc.Get("hasFocus").Type() == js.TypeFunction {
		initial = doc.Call("hasFocus").Bool()
	}
	sig := rx.New(initial)
	if win.Get("addEventListener").Type() != js.TypeFunction {
		return sig.Get
	}
	onFocus := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sig.Set(true)
		return nil
	})
	onBlur := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sig.Set(false)
		return nil
	})
	win.Call("addEventListener", "focus", onFocus)
	win.Call("addEventListener", "blur", onBlur)
	registerCleanup(ctx, func() {
		if win.Get("removeEventListener").Type() == js.TypeFunction {
			win.Call("removeEventListener", "focus", onFocus)
			win.Call("removeEventListener", "blur", onBlur)
		}
		onFocus.Release()
		onBlur.Release()
	})
	return sig.Get
}
