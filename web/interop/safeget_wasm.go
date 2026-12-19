//go:build js && wasm

package interop

import (
	"errors"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

type interopError string

func (e interopError) Error() string { return string(e) }

// ErrUnavailable indicates that a browser JavaScript runtime or target object
// is unavailable for guarded property access.
var ErrUnavailable error = interopError("interop: browser JS runtime is unavailable")

func resolveSafeTarget(target any) (js.Value, bool) {
	if target == nil {
		g := js.Global()
		if g.IsUndefined() || g.IsNull() {
			return js.Undefined(), false
		}
		return g, true
	}
	switch v := target.(type) {
	case js.Value:
		if v.IsUndefined() || v.IsNull() {
			return js.Undefined(), false
		}
		return v, true
	case *h.ElRef:
		if v == nil {
			return js.Undefined(), false
		}
		if jsEl, ok := v.JS(); ok && !jsEl.IsUndefined() && !jsEl.IsNull() {
			return jsEl, true
		}
		return js.Undefined(), false
	default:
		return js.Undefined(), false
	}
}

func panicValToError(r any) error {
	if r == nil {
		return nil
	}
	switch v := r.(type) {
	case error:
		return v
	case js.Value:
		return js.Error{Value: v}
	case string:
		return errors.New("interop: js exception: " + v)
	default:
		return errors.New("interop: js exception")
	}
}

func safeSetValue(v any) any {
	switch x := v.(type) {
	case js.Func:
		return x
	case nil, js.Value, string, bool,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return x
	default:
		return toJSValue(x)
	}
}

// SafeGet reads target[prop] through Reflect.get so browser property getters
// that throw (for example window.localStorage, window.indexedDB, or
// document.cookie in sandboxed iframes) return an error instead of crashing
// the Go Wasm runtime.
//
// Passing a nil target reads from js.Global(). Passing a js.Value (or mounted
// *h.ElRef) reads from that object.
func SafeGet(target any, prop string) (any, error) {
	tv, ok := resolveSafeTarget(target)
	if !ok {
		return nil, ErrUnavailable
	}
	val, panicVal := jsutil.SafeGet(tv, prop)
	if panicVal != nil {
		return nil, panicValToError(panicVal)
	}
	return val, nil
}

// SafeSet writes target[prop] = value through Reflect.set so throwing browser
// property setters return an error instead of crashing the Go Wasm runtime.
//
// Passing a nil target writes to js.Global(). Passing a js.Value (or mounted
// *h.ElRef) writes to that object.
func SafeSet(target any, prop string, value any) error {
	tv, ok := resolveSafeTarget(target)
	if !ok {
		return ErrUnavailable
	}
	if panicVal := jsutil.SafeSet(tv, prop, safeSetValue(value)); panicVal != nil {
		return panicValToError(panicVal)
	}
	return nil
}
