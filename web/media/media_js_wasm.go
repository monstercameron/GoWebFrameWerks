//go:build js && wasm

package media

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

// --- Safe JS / Promise / Error Helpers ---

func getNavigatorJS() (js.Value, bool) {
	nav, err := safeGetJS(nil, "navigator")
	if err != nil || nav.IsUndefined() || nav.IsNull() {
		return js.Undefined(), false
	}
	return nav, true
}

func safeGetJS(target any, prop string) (val js.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToMediaError(r)
		}
	}()
	raw, getErr := interop.SafeGet(target, prop)
	if getErr != nil {
		return js.Undefined(), classifyMediaError(getErr)
	}
	v, ok := raw.(js.Value)
	if !ok {
		return js.Undefined(), ErrUnavailable
	}
	return v, nil
}

func safeSetJS(target any, prop string, value any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicValToMediaError(r)
		}
	}()
	if setErr := interop.SafeSet(target, prop, value); setErr != nil {
		return classifyMediaError(setErr)
	}
	return nil
}

func hasJSFunction(target js.Value, prop string) bool {
	if target.IsUndefined() || target.IsNull() {
		return false
	}
	v, err := safeGetJS(target, prop)
	return err == nil && v.Type() == js.TypeFunction
}

func safeCallJS(target js.Value, method string, args ...any) (val js.Value, err error) {
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	fn, getErr := safeGetJS(target, method)
	if getErr != nil {
		return js.Undefined(), getErr
	}
	if fn.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToMediaError(r)
		}
	}()
	return target.Call(method, args...), nil
}

func safeNewJS(ctor js.Value, args ...any) (val js.Value, err error) {
	if ctor.IsUndefined() || ctor.IsNull() || ctor.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToMediaError(r)
		}
	}()
	return ctor.New(args...), nil
}

func safeIndexJS(arr js.Value, idx int) (val js.Value, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	return arr.Index(idx), true
}

func safeSetIndexJS(arr js.Value, idx int, v any) {
	defer func() {
		_ = recover()
	}()
	arr.SetIndex(idx, v)
}

func safeCopyBytesToGo(dst []byte, src js.Value) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicValToMediaError(r)
		}
	}()
	js.CopyBytesToGo(dst, src)
	return nil
}
