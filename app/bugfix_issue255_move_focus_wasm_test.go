//go:build js && wasm

package app

import (
	"syscall/js"
	"testing"
)

func TestBugfixIssue255MoveConnectedNode(t *testing.T) {
	t.Run("uses moveBefore when available", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		parent := env.newNode(1, "ul", "")
		a := env.newNode(1, "li", "")
		b := env.newNode(1, "li", "")
		parent.appendChild(a)
		parent.appendChild(b)
		env.body.appendChild(parent)

		objCtor := js.Global().Get("Object")
		connDesc := objCtor.New()
		connDesc.Set("value", true)
		connDesc.Set("configurable", true)
		objCtor.Call("defineProperty", a.jsVal, "isConnected", connDesc)
		objCtor.Call("defineProperty", b.jsVal, "isConnected", connDesc)

		var moveCalls int
		var lastBeforeWasNull bool
		moveFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
			moveCalls++
			lastBeforeWasNull = args[1].IsNull()
			return nil
		})
		parent.jsVal.Set("moveBefore", moveFn)

		insertBeforeOrAppend(parent.jsVal, b.jsVal, a.jsVal)
		if moveCalls != 1 {
			t.Fatalf("moveCalls = %d, want 1", moveCalls)
		}
		if lastBeforeWasNull {
			t.Fatalf("lastBeforeWasNull = true, want false")
		}

		// Appending a connected node passes null to moveBefore.
		insertBeforeOrAppend(parent.jsVal, b.jsVal, js.Null())
		if moveCalls != 2 {
			t.Fatalf("moveCalls after append = %d, want 2", moveCalls)
		}
		if !lastBeforeWasNull {
			t.Fatalf("lastBeforeWasNull after append = false, want true")
		}
	})

	t.Run("fallback restores focus with preventScroll when insertBefore drops it", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		parent := env.newNode(1, "ul", "")
		rowA := env.newNode(1, "li", "")
		btnA := env.newNode(1, "button", "")
		rowB := env.newNode(1, "li", "")
		rowA.appendChild(btnA)
		parent.appendChild(rowA)
		parent.appendChild(rowB)
		env.body.appendChild(parent)

		objCtor := js.Global().Get("Object")
		connDesc := objCtor.New()
		connDesc.Set("value", true)
		connDesc.Set("configurable", true)
		objCtor.Call("defineProperty", rowA.jsVal, "isConnected", connDesc)
		objCtor.Call("defineProperty", rowB.jsVal, "isConnected", connDesc)
		objCtor.Call("defineProperty", btnA.jsVal, "isConnected", connDesc)

		containsFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
			return args[0].Equal(rowA.jsVal) || args[0].Equal(btnA.jsVal)
		})
		rowA.jsVal.Set("contains", containsFn)

		var focusCalls int
		var preventScroll bool
		focusFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
			focusCalls++
			if len(args) > 0 && args[0].Type() == js.TypeObject {
				preventScroll = args[0].Get("preventScroll").Bool()
			}
			env.doc.Set("activeElement", btnA.jsVal)
			return nil
		})
		btnA.jsVal.Set("focus", focusFn)

		origInsert := parent.jsVal.Get("insertBefore").Call("bind", parent.jsVal)
		insertFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
			if args[0].Equal(rowA.jsVal) {
				env.doc.Set("activeElement", env.body.jsVal)
			}
			return origInsert.Invoke(args[0], args[1])
		})
		parent.jsVal.Set("insertBefore", insertFn)
		env.doc.Set("activeElement", btnA.jsVal)

		insertBeforeOrAppend(parent.jsVal, rowA.jsVal, rowB.jsVal)
		if focusCalls != 1 {
			t.Fatalf("focusCalls = %d, want 1", focusCalls)
		}
		if !preventScroll {
			t.Fatalf("preventScroll = false, want true")
		}
		if !env.doc.Get("activeElement").Equal(btnA.jsVal) {
			t.Fatalf("activeElement was not restored to btnA")
		}
	})

	t.Run("falls back cleanly when moveBefore throws", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		parent := env.newNode(1, "ul", "")
		rowA := env.newNode(1, "li", "")
		btnA := env.newNode(1, "button", "")
		rowB := env.newNode(1, "li", "")
		rowA.appendChild(btnA)
		parent.appendChild(rowA)
		parent.appendChild(rowB)
		env.body.appendChild(parent)

		objCtor := js.Global().Get("Object")
		connDesc := objCtor.New()
		connDesc.Set("value", true)
		connDesc.Set("configurable", true)
		objCtor.Call("defineProperty", rowA.jsVal, "isConnected", connDesc)
		objCtor.Call("defineProperty", btnA.jsVal, "isConnected", connDesc)

		containsFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
			return args[0].Equal(rowA.jsVal) || args[0].Equal(btnA.jsVal)
		})
		rowA.jsVal.Set("contains", containsFn)

		// Use native JSON.parse as a pure-JS throwing moveBefore (no Go->JS->Go
		// re-entrancy and no eval/Function): parsing an element object throws SyntaxError.
		parent.jsVal.Set("moveBefore", js.Global().Get("JSON").Get("parse"))

		var focusCalls int
		var preventScroll bool
		focusFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
			focusCalls++
			if len(args) > 0 && args[0].Type() == js.TypeObject {
				preventScroll = args[0].Get("preventScroll").Bool()
			}
			env.doc.Set("activeElement", btnA.jsVal)
			return nil
		})
		btnA.jsVal.Set("focus", focusFn)

		origInsert := parent.jsVal.Get("insertBefore").Call("bind", parent.jsVal)
		insertFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
			if args[0].Equal(rowA.jsVal) {
				env.doc.Set("activeElement", env.body.jsVal)
			}
			return origInsert.Invoke(args[0], args[1])
		})
		parent.jsVal.Set("insertBefore", insertFn)
		env.doc.Set("activeElement", btnA.jsVal)

		insertBeforeOrAppend(parent.jsVal, rowA.jsVal, rowB.jsVal)
		if focusCalls != 1 {
			t.Fatalf("focusCalls after moveBefore throw = %d, want 1", focusCalls)
		}
		if !preventScroll {
			t.Fatalf("preventScroll after moveBefore throw = false, want true")
		}
	})
}
