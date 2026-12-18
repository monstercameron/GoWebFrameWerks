//go:build js && wasm

package app

import "syscall/js"

const invariantGlobalHookName = "__FW_CHECK_INVARIANTS__"

var (
	invariantHookInstalled bool
	invariantHookFunc      js.Func
	invariantHookTarget    js.Value
)

// syncInvariantGlobalHookLocked lazily installs or removes
// window.__FW_CHECK_INVARIANTS__(). Caller must hold invariantMu.
func syncInvariantGlobalHookLocked(active bool) {
	defer func() {
		_ = recover()
	}()

	if active {
		if invariantHookInstalled {
			return
		}
		target := invariantGlobalTarget()
		if target.IsUndefined() || target.IsNull() {
			return
		}
		fn := js.FuncOf(checkInvariantsJS)
		target.Set(invariantGlobalHookName, fn)
		invariantHookFunc = fn
		invariantHookTarget = target
		invariantHookInstalled = true
		return
	}

	if !invariantHookInstalled {
		return
	}
	if !invariantHookTarget.IsUndefined() && !invariantHookTarget.IsNull() {
		invariantHookTarget.Delete(invariantGlobalHookName)
	}
	invariantHookFunc.Release()
	invariantHookTarget = js.Undefined()
	invariantHookInstalled = false
}

func invariantGlobalTarget() js.Value {
	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return js.Undefined()
	}
	win := g.Get("window")
	if !win.IsUndefined() && !win.IsNull() {
		return win
	}
	return g
}

func checkInvariantsJS(_ js.Value, _ []js.Value) (ret any) {
	g := js.Global()
	arrCtor := g.Get("Array")
	objCtor := g.Get("Object")
	arr := arrCtor.New()

	defer func() {
		if r := recover(); r != nil {
			errArr := arrCtor.New()
			errObj := objCtor.New()
			errObj.Set("name", "runtime")
			errObj.Set("error", formatInvariantPanic(r))
			errArr.Call("push", errObj)
			ret = errArr
		}
	}()

	failures := CheckInvariants()
	for i := range failures {
		item := objCtor.New()
		item.Set("name", failures[i].Name)
		item.Set("error", failures[i].Err)
		arr.Call("push", item)
	}
	return arr
}
