//go:build js && wasm

package observers

import (
	"context"
	"sync"
	"syscall/js"
)

type elementState uint8

const (
	elementInvalid   elementState = iota // no element now or later
	elementUnmounted                     // a reference that has no element yet
	elementReady
)

// resolveElement finds the DOM element behind el, without importing package h.
func resolveElement(el any) (js.Value, elementState) {
	var v js.Value
	var ok bool
	switch ref := el.(type) {
	case js.Value:
		if !isJSObject(ref) {
			return js.Undefined(), elementInvalid
		}
		return ref, elementReady
	case interface{ JS() js.Value }:
		v = ref.JS()
		ok = true
	case interface{ JS() (js.Value, bool) }: // *h.ElRef
		v, ok = ref.JS()
	case interface{ RawJS() (any, bool) }: // the runtime's element handles
		if raw, found := ref.RawJS(); found {
			v, ok = raw.(js.Value)
		}
	default:
		return js.Undefined(), elementInvalid
	}
	if !ok || !isJSObject(v) {
		return js.Undefined(), elementUnmounted
	}
	return v, elementReady
}

func isJSObject(v js.Value) bool {
	return v.Type() == js.TypeObject || v.Type() == js.TypeFunction
}

func warnConsole(msg string) {
	console := js.Global().Get("console")
	if isJSObject(console) && console.Get("warn").Type() == js.TypeFunction {
		console.Call("warn", msg)
	}
}

func warnInvalid(name string) {
	warnConsole("observers." + name + ": the browser cannot observe this value; " + elementHelp)
}

// observeElement calls start with the elements behind el and root, and returns
// a function that undoes it once. The end of ctx undoes it too. A nil root is
// passed on as undefined.
//
// A component body runs before its elements are mounted, in the same browser
// task. So when a reference has no element yet, observeElement looks again right
// after that task. It warns once when there is nothing to observe.
func observeElement(ctx context.Context, name string, el, root any, start func(el, root js.Value) (stop func())) func() {
	target, state := resolveElement(el)
	if state == elementInvalid {
		warnInvalid(name)
		return func() {}
	}
	rootEl, rootState := js.Undefined(), elementReady
	if root != nil {
		if rootEl, rootState = resolveElement(root); rootState == elementInvalid {
			warnConsole("observers." + name + ": the browser cannot use this value as Root; the viewport is used instead")
			root, rootState = nil, elementReady
		}
	}

	undo := func() {}
	var once sync.Once
	stop := func() { once.Do(func() { undo() }) }
	if state == elementReady && rootState == elementReady {
		undo = start(target, rootEl)
		registerCleanup(ctx, stop)
		return stop
	}

	undo = afterTask(func() {
		undo = func() {}
		if target, state = resolveElement(el); state != elementReady {
			warnConsole("observers." + name + ": the element reference has no mounted element; call " + name + " from h.OnMount. Nothing is observed")
			return
		}
		if root != nil {
			if rootEl, rootState = resolveElement(root); rootState != elementReady {
				warnConsole("observers." + name + ": Root has no mounted element; the viewport is used instead")
			}
		}
		undo = start(target, rootEl)
	})
	registerCleanup(ctx, stop)
	return stop
}

// afterTask runs fn after the current browser task, unless the returned
// function is called before.
func afterTask(fn func()) (cancel func()) {
	var cb js.Func
	cb = js.FuncOf(func(js.Value, []js.Value) any {
		cb.Release()
		fn()
		return nil
	})
	timer := js.Global().Call("setTimeout", cb, 0)
	return func() {
		js.Global().Call("clearTimeout", timer)
		cb.Release()
	}
}
