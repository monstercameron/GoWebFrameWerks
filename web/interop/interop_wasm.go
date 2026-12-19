//go:build js && wasm

package interop

import (
	"context"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type scriptEntry struct {
	done chan struct{}
	err  error
}

var (
	scriptMu    sync.Mutex
	scriptCache map[string]*scriptEntry
)

// IsBrowser reports whether code is executing inside a browser DOM environment
// with a usable document object.
func IsBrowser() bool {
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return false
	}
	return doc.Get("createElement").Type() == js.TypeFunction
}

// JSGlobal returns the named property from js.Global() when present and
// non-null, falling back to any mock registered via SetMockGlobal for tests.
func JSGlobal(name string) (any, bool) {
	if name == "" {
		return nil, false
	}
	v := js.Global().Get(name)
	if !v.IsUndefined() && !v.IsNull() {
		return v, true
	}
	return lookupMockGlobal(name)
}

// Call invokes method on target with args. On js/wasm, target may be a js.Value
// object (with zero-reflection conversion for primitives, *h.ElRef, slices, and
// map[string]any) or a Go mock implementing Callable.
func Call(target any, method string, args ...any) (any, bool) {
	if target == nil || method == "" {
		return nil, false
	}
	if tv, ok := target.(js.Value); ok {
		if tv.IsUndefined() || tv.IsNull() {
			return nil, false
		}
		if t := tv.Type(); t != js.TypeObject && t != js.TypeFunction {
			return nil, false
		}
		fn := tv.Get(method)
		if fn.Type() != js.TypeFunction {
			return nil, false
		}
		jsArgs := make([]any, len(args))
		for i, a := range args {
			jsArgs[i] = toJSValue(a)
		}
		res := tv.Call(method, jsArgs...)
		if res.IsUndefined() || res.IsNull() {
			return nil, true
		}
		return res, true
	}
	return callMockTarget(target, method, args...)
}

func toJSValue(v any) js.Value {
	switch x := v.(type) {
	case nil:
		return js.Null()
	case js.Value:
		return x
	case *h.ElRef:
		if x == nil {
			return js.Null()
		}
		if jsEl, ok := x.JS(); ok {
			return jsEl
		}
		return js.Null()
	case string:
		return js.ValueOf(x)
	case bool:
		return js.ValueOf(x)
	case int:
		return js.ValueOf(x)
	case int8:
		return js.ValueOf(x)
	case int16:
		return js.ValueOf(x)
	case int32:
		return js.ValueOf(x)
	case int64:
		return js.ValueOf(x)
	case uint:
		return js.ValueOf(x)
	case uint8:
		return js.ValueOf(x)
	case uint16:
		return js.ValueOf(x)
	case uint32:
		return js.ValueOf(x)
	case uint64:
		return js.ValueOf(x)
	case float32:
		return js.ValueOf(x)
	case float64:
		return js.ValueOf(x)
	case []uint32:
		arr := js.Global().Get("Array").New(len(x))
		for i, item := range x {
			arr.SetIndex(i, item)
		}
		return arr
	case []float64:
		arr := js.Global().Get("Array").New(len(x))
		for i, item := range x {
			arr.SetIndex(i, item)
		}
		return arr
	case []int:
		arr := js.Global().Get("Array").New(len(x))
		for i, item := range x {
			arr.SetIndex(i, item)
		}
		return arr
	case []string:
		arr := js.Global().Get("Array").New(len(x))
		for i, item := range x {
			arr.SetIndex(i, item)
		}
		return arr
	case []any:
		arr := js.Global().Get("Array").New(len(x))
		for i, item := range x {
			arr.SetIndex(i, toJSValue(item))
		}
		return arr
	case map[string]any:
		obj := js.Global().Get("Object").New()
		for k, val := range x {
			obj.Set(k, toJSValue(val))
		}
		return obj
	default:
		return js.Undefined()
	}
}

func shouldLoadScriptSync(ctx context.Context, policy ScriptPolicy) bool {
	if scriptLoaderFromContext(ctx) != nil {
		return true
	}
	if !IsBrowser() {
		return true
	}
	safeSrc, ok := sanitize.URL(policy.Src)
	if !ok || safeSrc == "" {
		return true
	}

	scriptMu.Lock()
	entry, cached := scriptCache[safeSrc]
	scriptMu.Unlock()
	if cached {
		select {
		case <-entry.done:
			return true
		default:
			return false
		}
	}
	return findExistingLoadedScript(js.Global().Get("document"), safeSrc)
}

func loadScriptPlatform(ctx context.Context, policy ScriptPolicy) error {
	safeSrc, _ := sanitize.URL(policy.Src)
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() || doc.Get("createElement").Type() != js.TypeFunction {
		return errcode.New(errcode.SecCSPViolation, "interop: browser document is unavailable", nil)
	}

	scriptMu.Lock()
	if entry, exists := scriptCache[safeSrc]; exists {
		scriptMu.Unlock()
		return awaitScriptEntry(ctx, entry)
	}
	if findExistingLoadedScript(doc, safeSrc) {
		done := make(chan struct{})
		close(done)
		if scriptCache == nil {
			scriptCache = make(map[string]*scriptEntry)
		}
		scriptCache[safeSrc] = &scriptEntry{done: done}
		scriptMu.Unlock()
		return nil
	}
	if jsutil.InEventDispatch() || devhook.InEventDispatch() {
		scriptMu.Unlock()
		devhook.AssertNotInEventDispatch("interop.LoadScript")
		return jsutil.ErrBlockingInEventHandler
	}
	entry := &scriptEntry{done: make(chan struct{})}
	if scriptCache == nil {
		scriptCache = make(map[string]*scriptEntry)
	}
	scriptCache[safeSrc] = entry
	scriptMu.Unlock()

	el := doc.Call("createElement", "script")
	el.Set("async", true)
	if policy.Module {
		el.Call("setAttribute", "type", "module")
	}
	if policy.Integrity != "" {
		el.Call("setAttribute", "integrity", policy.Integrity)
		if strings.HasPrefix(strings.ToLower(safeSrc), "https://") {
			el.Call("setAttribute", "crossorigin", "anonymous")
		}
	}
	if policy.Nonce != "" {
		el.Call("setAttribute", "nonce", policy.Nonce)
		el.Set("nonce", policy.Nonce)
	}

	var once sync.Once
	var onLoad, onError js.Func

	finish := func(loadErr error) {
		once.Do(func() {
			el.Call("removeEventListener", "load", onLoad)
			el.Call("removeEventListener", "error", onError)
			onLoad.Release()
			onError.Release()
			if loadErr != nil {
				scriptMu.Lock()
				if scriptCache[safeSrc] == entry {
					delete(scriptCache, safeSrc)
				}
				scriptMu.Unlock()
				if parent := el.Get("parentNode"); !parent.IsUndefined() && !parent.IsNull() {
					parent.Call("removeChild", el)
				}
			} else {
				el.Call("setAttribute", "data-fw-interop-loaded", "1")
			}
			entry.err = loadErr
			close(entry.done)
		})
	}

	onLoad = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(nil)
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(errcode.New(errcode.SecCSPViolation, "interop: failed to load script: "+safeSrc, nil))
		return nil
	})

	el.Call("addEventListener", "load", onLoad)
	el.Call("addEventListener", "error", onError)
	el.Call("setAttribute", "src", safeSrc)

	parent := doc.Get("head")
	if parent.IsUndefined() || parent.IsNull() {
		parent = doc.Get("documentElement")
	}
	if parent.IsUndefined() || parent.IsNull() {
		parent = doc.Get("body")
	}
	if parent.IsUndefined() || parent.IsNull() {
		finish(errcode.New(errcode.SecCSPViolation, "interop: document has no container for script", nil))
	} else {
		parent.Call("appendChild", el)
	}

	return awaitScriptEntry(ctx, entry)
}

func awaitScriptEntry(ctx context.Context, entry *scriptEntry) error {
	select {
	case <-entry.done:
		return entry.err
	default:
	}
	devhook.AssertNotInEventDispatch("interop.LoadScript")
	if jsutil.InEventDispatch() {
		return jsutil.ErrBlockingInEventHandler
	}
	select {
	case <-entry.done:
		return entry.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func findExistingLoadedScript(doc js.Value, safeSrc string) bool {
	if doc.IsUndefined() || doc.IsNull() {
		return false
	}
	scripts := doc.Get("scripts")
	if scripts.IsUndefined() || scripts.IsNull() {
		return false
	}
	n := scripts.Length()
	for i := 0; i < n; i++ {
		s := scripts.Index(i)
		if s.IsUndefined() || s.IsNull() {
			continue
		}
		if s.Get("getAttribute").Type() != js.TypeFunction {
			continue
		}
		attrVal := s.Call("getAttribute", "src")
		if attrVal.Type() != js.TypeString || attrVal.String() != safeSrc {
			continue
		}
		loadedAttr := s.Call("getAttribute", "data-fw-interop-loaded")
		if loadedAttr.Type() == js.TypeString && loadedAttr.String() == "1" {
			return true
		}
		if !s.Get("async").Bool() {
			return true
		}
	}
	return false
}
