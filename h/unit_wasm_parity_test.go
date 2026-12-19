//go:build js && wasm

package h

import (
	"context"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func saveAndRestoreGlobal(t *testing.T, name string) {
	t.Helper()
	g := js.Global()
	had := g.Get(name)
	t.Cleanup(func() {
		g.Set(name, had)
	})
}

func TestWasmElRefJSAndEventRaw(t *testing.T) {
	t.Run("nil and unmounted ElRef", func(t *testing.T) {
		var nilRef *ElRef
		if _, ok := nilRef.JS(); ok {
			t.Fatalf("nil ElRef.JS() ok = %v, want %v", true, false)
		}
		empty := &ElRef{}
		if _, ok := empty.JS(); ok {
			t.Fatalf("unmounted ElRef.JS() ok = %v, want %v", true, false)
		}
	})

	t.Run("bound to js.Value and cleared on unbind", func(t *testing.T) {
		obj := js.Global().Get("Object").New()
		obj.Set("tagName", "DIV")
		ref := newElRef(wasmel.New(obj))
		got, ok := ref.JS()
		if !ok {
			t.Fatalf("ElRef.JS() ok = %v, want %v", false, true)
		}
		if !got.Equal(obj) {
			t.Fatalf("ElRef.JS() returned unexpected value: got %v, want %v", got, obj)
		}
		ref.Bind(nil)
		if _, ok := ref.JS(); ok {
			t.Fatalf("ElRef.JS() after Bind(nil) ok = %v, want %v", true, false)
		}
	})

	t.Run("bound to null js.Value returns false", func(t *testing.T) {
		ref := newElRef(wasmel.New(js.Null()))
		if _, ok := ref.JS(); ok {
			t.Fatalf("ElRef.JS() on null js.Value ok = %v, want %v", true, false)
		}
	})

	t.Run("bound to non-js handle returns false", func(t *testing.T) {
		ref := newElRef(newFakeDOMNode("div", nil))
		if _, ok := ref.JS(); ok {
			t.Fatalf("ElRef.JS() on fake handle ok = %v, want %v", true, false)
		}
	})

	t.Run("Event.Raw variants", func(t *testing.T) {
		if _, ok := (Event{}).Raw(); ok {
			t.Fatalf("zero Event.Raw() ok = %v, want %v", true, false)
		}
		nonJS := NewEvent(view.EventData{Type: "click", RawVal: "not-js"})
		if _, ok := nonJS.Raw(); ok {
			t.Fatalf("non-js Event.Raw() ok = %v, want %v", true, false)
		}
		rawObj := js.Global().Get("Object").New()
		rawObj.Set("type", "click")
		ev := NewEvent(view.EventData{Type: "click", RawVal: rawObj})
		got, ok := ev.Raw()
		if !ok || !got.Equal(rawObj) {
			t.Fatalf("Event.Raw() = (%v, %v), want (%v, true)", got, ok, rawObj)
		}
	})
}

func TestWasmObserveDeferViewport(t *testing.T) {
	t.Run("nil args and non-JS el are safe no-ops", func(t *testing.T) {
		observeDeferViewport(context.Background(), nil, func() { t.Fatal("should not fire") })()
		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		observeDeferViewport(context.Background(), el, nil)()
		fake := newElRef(newFakeDOMNode("div", nil))
		observeDeferViewport(context.Background(), fake, func() { t.Fatal("should not fire") })()
		nullEl := newElRef(wasmel.New(js.Null()))
		observeDeferViewport(context.Background(), nullEl, func() { t.Fatal("should not fire") })()
	})

	t.Run("fallback fires immediately when IntersectionObserver missing", func(t *testing.T) {
		saveAndRestoreGlobal(t, "IntersectionObserver")
		js.Global().Set("IntersectionObserver", js.Undefined())

		fired := 0
		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		cleanup := observeDeferViewport(context.Background(), el, func() { fired++ })
		cleanup()
		cleanup()
		if fired != 1 {
			t.Fatalf("fired = %v, want %v", fired, 1)
		}
	})

	t.Run("mock IntersectionObserver intersectionRatio and disconnect", func(t *testing.T) {
		saveAndRestoreGlobal(t, "IntersectionObserver")
		var (
			capturedCB   js.Value
			observedEl   js.Value
			disconnected int
		)
		obsCtor := js.Global().Get("Function").New("cb", `
			globalThis.__testObsCb = cb;
			this.observe = function(el) { globalThis.__testObsEl = el; };
			this.disconnect = function() { globalThis.__testObsDisc = (globalThis.__testObsDisc || 0) + 1; };
		`)
		js.Global().Set("IntersectionObserver", obsCtor)
		js.Global().Set("__testObsDisc", 0)
		t.Cleanup(func() {
			js.Global().Delete("__testObsCb")
			js.Global().Delete("__testObsEl")
			js.Global().Delete("__testObsDisc")
		})

		target := js.Global().Get("Object").New()
		el := newElRef(wasmel.New(target))
		fired := 0
		cleanup := observeDeferViewport(context.Background(), el, func() { fired++ })
		capturedCB = js.Global().Get("__testObsCb")
		observedEl = js.Global().Get("__testObsEl")
		if !observedEl.Equal(target) {
			t.Fatalf("observed element mismatch: got %v, want %v", observedEl, target)
		}

		// Non-intersecting entry must not fire.
		nonInt := js.Global().Get("Object").New()
		nonInt.Set("isIntersecting", false)
		nonInt.Set("intersectionRatio", 0.0)
		arr := js.Global().Get("Array").New(nonInt)
		capturedCB.Invoke(arr)
		if fired != 0 {
			t.Fatalf("fired on non-intersecting entry = %v, want %v", fired, 0)
		}

		// Entry with intersectionRatio > 0 must fire once and disconnect.
		ratioInt := js.Global().Get("Object").New()
		ratioInt.Set("isIntersecting", false)
		ratioInt.Set("intersectionRatio", 0.25)
		arr2 := js.Global().Get("Array").New(nonInt, ratioInt)
		capturedCB.Invoke(arr2)
		if fired != 1 {
			t.Fatalf("fired after intersectionRatio > 0 = %v, want %v", fired, 1)
		}
		disconnected = js.Global().Get("__testObsDisc").Int()
		if disconnected != 1 {
			t.Fatalf("disconnect calls = %v, want %v", disconnected, 1)
		}

		// Double cleanup after auto-disconnect is idempotent.
		cleanup()
		cleanup()
		if got := js.Global().Get("__testObsDisc").Int(); got != 1 {
			t.Fatalf("disconnect calls after double cleanup = %v, want %v", got, 1)
		}
	})

	t.Run("cleanup before intersect disconnects once", func(t *testing.T) {
		saveAndRestoreGlobal(t, "IntersectionObserver")
		obsCtor := js.Global().Get("Function").New("cb", `
			this.observe = function() {};
			this.disconnect = function() { globalThis.__testObsDisc2 = (globalThis.__testObsDisc2 || 0) + 1; };
		`)
		js.Global().Set("IntersectionObserver", obsCtor)
		js.Global().Set("__testObsDisc2", 0)
		t.Cleanup(func() { js.Global().Delete("__testObsDisc2") })

		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		fired := 0
		cleanup := observeDeferViewport(context.Background(), el, func() { fired++ })
		cleanup()
		cleanup()
		if fired != 0 {
			t.Fatalf("fired = %v, want %v", fired, 0)
		}
		if got := js.Global().Get("__testObsDisc2").Int(); got != 1 {
			t.Fatalf("disconnect calls = %v, want %v", got, 1)
		}
	})

	t.Run("constructor throwing recovers cleanly", func(t *testing.T) {
		saveAndRestoreGlobal(t, "IntersectionObserver")
		js.Global().Set("IntersectionObserver", js.Global().Get("Function").New(`throw new Error("no observer")`))

		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		cleanup := observeDeferViewport(context.Background(), el, func() {})
		if cleanup == nil {
			t.Fatal("observeDeferViewport returned nil cleanup after constructor throw")
		}
		cleanup()
	})
}

func TestWasmScheduleDeferIdle(t *testing.T) {
	t.Run("nil callback", func(t *testing.T) {
		scheduleDeferIdle(context.Background(), nil)()
	})

	t.Run("requestIdleCallback cancel and fire", func(t *testing.T) {
		saveAndRestoreGlobal(t, "requestIdleCallback")
		saveAndRestoreGlobal(t, "cancelIdleCallback")

		var (
			idleCB    js.Value
			cancelled int
			cancelID  int
		)
		ric := js.FuncOf(func(_ js.Value, args []js.Value) any {
			idleCB = args[0]
			return 42
		})
		cic := js.FuncOf(func(_ js.Value, args []js.Value) any {
			cancelled++
			cancelID = args[0].Int()
			return nil
		})
		t.Cleanup(func() {
			ric.Release()
			cic.Release()
		})
		js.Global().Set("requestIdleCallback", ric)
		js.Global().Set("cancelIdleCallback", cic)

		// Cancel before fire calls cancelIdleCallback with exact ID.
		fired := 0
		cleanup := scheduleDeferIdle(context.Background(), func() { fired++ })
		cleanup()
		cleanup()
		if cancelled != 1 || cancelID != 42 || fired != 0 {
			t.Fatalf("cancel path got cancelled=%v id=%v fired=%v, want 1, 42, 0", cancelled, cancelID, fired)
		}

		// Firing invokes callback and does not cancel afterward.
		cleanup2 := scheduleDeferIdle(context.Background(), func() { fired++ })
		idleCB.Invoke()
		cleanup2()
		if fired != 1 || cancelled != 1 {
			t.Fatalf("fire path got fired=%v cancelled=%v, want 1, 1", fired, cancelled)
		}
	})

	t.Run("setTimeout fallback when requestIdleCallback absent", func(t *testing.T) {
		saveAndRestoreGlobal(t, "requestIdleCallback")
		saveAndRestoreGlobal(t, "setTimeout")
		saveAndRestoreGlobal(t, "clearTimeout")
		js.Global().Set("requestIdleCallback", js.Undefined())

		var (
			toCB    js.Value
			cleared int
			clearID int
			delay   int
		)
		setTO := js.FuncOf(func(_ js.Value, args []js.Value) any {
			toCB = args[0]
			delay = args[1].Int()
			return 7
		})
		clearTO := js.FuncOf(func(_ js.Value, args []js.Value) any {
			cleared++
			clearID = args[0].Int()
			return nil
		})
		t.Cleanup(func() {
			setTO.Release()
			clearTO.Release()
		})
		js.Global().Set("setTimeout", setTO)
		js.Global().Set("clearTimeout", clearTO)

		fired := 0
		cleanup := scheduleDeferIdle(context.Background(), func() { fired++ })
		if delay != 0 {
			t.Fatalf("setTimeout delay = %v, want %v", delay, 0)
		}
		cleanup()
		cleanup()
		if cleared != 1 || clearID != 7 || fired != 0 {
			t.Fatalf("clearTimeout path got cleared=%v id=%v fired=%v, want 1, 7, 0", cleared, clearID, fired)
		}

		cleanup2 := scheduleDeferIdle(context.Background(), func() { fired++ })
		toCB.Invoke()
		cleanup2()
		if fired != 1 || cleared != 1 {
			t.Fatalf("fire path got fired=%v cleared=%v, want 1, 1", fired, cleared)
		}
	})

	t.Run("neither API available returns safe no-op", func(t *testing.T) {
		saveAndRestoreGlobal(t, "requestIdleCallback")
		saveAndRestoreGlobal(t, "setTimeout")
		js.Global().Set("requestIdleCallback", js.Undefined())
		js.Global().Set("setTimeout", js.Undefined())

		fired := 0
		cleanup := scheduleDeferIdle(context.Background(), func() { fired++ })
		cleanup()
		if fired != 0 {
			t.Fatalf("fired = %v, want %v", fired, 0)
		}
	})

	t.Run("requestIdleCallback throwing recovers cleanly", func(t *testing.T) {
		saveAndRestoreGlobal(t, "requestIdleCallback")
		js.Global().Set("requestIdleCallback", js.Global().Get("Function").New(`throw new Error("blocked")`))

		cleanup := scheduleDeferIdle(context.Background(), func() {})
		if cleanup == nil {
			t.Fatal("scheduleDeferIdle returned nil cleanup after requestIdleCallback throw")
		}
		cleanup()
	})
}

func TestWasmDelegateDocument(t *testing.T) {
	t.Run("empty params and missing document are safe no-ops", func(t *testing.T) {
		saveAndRestoreGlobal(t, "document")
		js.Global().Set("document", js.Undefined())

		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		DelegateDocument(ctx, "", ".btn", func(Event) {})
		DelegateDocument(ctx, "click", "", func(Event) {})
		DelegateDocument(ctx, "click", ".btn", nil)
		DelegateDocument(ctx, "click", ".btn", func(Event) {})
	})

	t.Run("matches selector via closest, handles text node, and removes on dispose", func(t *testing.T) {
		saveAndRestoreGlobal(t, "document")
		var (
			listener js.Value
			removed  int
		)
		addFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			listener = args[1]
			return nil
		})
		remFn := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			removed++
			return nil
		})
		doc := js.Global().Get("Object").New()
		doc.Set("addEventListener", addFn)
		doc.Set("removeEventListener", remFn)
		t.Cleanup(func() {
			addFn.Release()
			remFn.Release()
		})
		js.Global().Set("document", doc)

		matched := js.Global().Get("Object").New()
		attrs := js.Global().Get("Array").New()
		attrItem := js.Global().Get("Object").New()
		attrItem.Set("name", "data-item")
		attrItem.Set("value", "123")
		attrs.Call("push", attrItem)
		matched.Set("attributes", attrs)
		matched.Set("value", "btn-val")
		matched.Set("checked", false)

		containsFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			return args[0].Equal(matched)
		})
		closestFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if args[0].String() == ".item" {
				return matched
			}
			return js.Null()
		})
		t.Cleanup(func() {
			containsFn.Release()
			closestFn.Release()
		})
		doc.Set("contains", containsFn)

		parentEl := js.Global().Get("Object").New()
		parentEl.Set("nodeType", 1)
		parentEl.Set("closest", closestFn)

		// Text node (nodeType=3) must walk to parentElement.
		textTarget := js.Global().Get("Object").New()
		textTarget.Set("nodeType", 3)
		textTarget.Set("parentElement", parentEl)

		ctx, owner := rx.NewRootContext(context.Background())
		var (
			calls   int
			gotData int
			gotOK   bool
		)
		DelegateDocument(ctx, "click", ".item", func(e Event) {
			calls++
			gotData, gotOK = e.DataInt("item")
		})

		ev := js.Global().Get("Object").New()
		ev.Set("type", "click")
		ev.Set("target", textTarget)
		ev.Set("preventDefault", js.Global().Get("Function").New(""))
		ev.Set("stopPropagation", js.Global().Get("Function").New(""))
		listener.Invoke(ev)

		if calls != 1 || !gotOK || gotData != 123 {
			t.Fatalf("delegated event got calls=%v ok=%v data=%v, want 1, true, 123", calls, gotOK, gotData)
		}

		owner.Dispose()
		owner.Dispose() // double dispose safe
		if removed != 1 {
			t.Fatalf("removeEventListener calls = %v, want %v", removed, 1)
		}
	})
}

func TestWasmHTMLBuilderSecurityParity(t *testing.T) {
	t.Run("javascript href sanitized to about:blank", func(t *testing.T) {
		node := A(Href("java\tscript:alert(1)"), T("link\u2028\u2029</script>\xff"))
		el, ok := node.(*view.ElementNode)
		if !ok {
			t.Fatalf("A() returned %T, want *view.ElementNode", node)
		}
		for _, it := range el.Items {
			if a, ok := it.(view.Attr); ok && a.Name == "href" {
				if a.Value != "about:blank" {
					t.Fatalf("href = %q, want %q", a.Value, "about:blank")
				}
				return
			}
		}
		t.Fatal("missing href attr")
	})

	blockedCases := []struct {
		name string
		attr string
	}{
		{name: "blocked onclick attr panics with FW-SEC-UNSAFE-ATTR", attr: "onclick"},
		{name: "blocked srcdoc attr panics with FW-SEC-UNSAFE-ATTR", attr: "SRCDOC"},
	}
	for _, tc := range blockedCases {
		t.Run(tc.name, func(t *testing.T) {
			if isProduction {
				// Production builds drop blocked attributes silently instead of
				// panicking (see rejectBlockedAttr), so assert the drop.
				if got := Attr(tc.attr, "alert(1)"); got != nil {
					t.Fatalf("Attr(%q) = %#v, want nil (dropped) in production", tc.attr, got)
				}
				return
			}
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("Attr(%q) did not panic, want %q", tc.attr, errcode.SecUnsafeAttr)
				}
				err, ok := r.(error)
				if !ok {
					t.Fatalf("Attr(%q) panic type = %T, want error", tc.attr, r)
				}
				if code, ok := errcode.CodeOf(err); !ok || code != errcode.SecUnsafeAttr {
					t.Fatalf("Attr(%q) panic code = (%q, %v), want (%q, true)", tc.attr, code, ok, errcode.SecUnsafeAttr)
				}
			}()
			_ = Attr(tc.attr, "alert(1)")
		})
	}

	// RawHTML accepts sanitize.SafeHTML only.
	safe := sanitize.HTML("<script>alert(1)</script><p>ok</p>", sanitize.DefaultPolicy())
	rn, ok := RawHTML(safe).(view.RawHTMLNode)
	if !ok {
		t.Fatalf("RawHTML() returned %T, want view.RawHTMLNode", RawHTML(safe))
	}
	if strings.Contains(strings.ToLower(rn.HTML), "<script") {
		t.Fatalf("RawHTML leaked script tag: %q", rn.HTML)
	}
}
