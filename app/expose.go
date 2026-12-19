package app

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

var (
	exposeSeq         atomic.Uint64
	exposeMu          sync.Mutex
	exposedTokens     map[string]uint64
	nsTokens          map[string]uint64
	fwOwnedTopGlobals map[string]uint64
)

// isReservedWindowName reports whether name collides with common built-in
// browser Window globals that must never be clobbered by app.Expose or
// app.ExposeNamespace.
func isReservedWindowName(name string) bool {
	switch name {
	case "status", "name", "clear", "close", "focus", "blur", "print", "open",
		"stop", "find", "alert", "confirm", "prompt",
		"scroll", "scrollTo", "scrollBy",
		"resizeTo", "resizeBy", "moveTo", "moveBy",
		"location", "document", "history", "navigator", "screen", "performance",
		"console", "localStorage", "sessionStorage", "indexedDB", "crypto", "fetch",
		"setTimeout", "setInterval", "clearTimeout", "clearInterval",
		"requestAnimationFrame", "cancelAnimationFrame",
		"postMessage", "atob", "btoa",
		"parent", "top", "self", "window", "frames", "length", "closed", "opener":
		return true
	default:
		return false
	}
}

func isJSRuntime() bool {
	_, err := interop.SafeGet(nil, "Object")
	return err == nil
}

func existsOnWindow(name string) bool {
	if _, ok := interop.JSGlobal(name); ok {
		return true
	}
	if !isJSRuntime() {
		return false
	}
	win, ok := interop.JSGlobal("globalThis")
	if !ok {
		win, ok = interop.JSGlobal("window")
	}
	if !ok {
		return false
	}
	objCtor, ok := interop.JSGlobal("Object")
	if !ok {
		return false
	}
	desc, ok := interop.Call(objCtor, "getOwnPropertyDescriptor", win, name)
	if !ok || desc == nil {
		return false
	}
	_, err := interop.SafeGet(desc, "value")
	return err == nil
}

func bindExposeCleanup(ctx context.Context, owner *rx.Owner, onRelease func()) func() {
	var (
		once     sync.Once
		mu       sync.Mutex
		stop     func() bool
		released bool
	)
	release := func() {
		once.Do(func() {
			mu.Lock()
			released = true
			s := stop
			stop = nil
			mu.Unlock()
			if s != nil {
				s()
			}
			if onRelease != nil {
				onRelease()
			}
		})
	}
	if owner != nil {
		owner.OnCleanup(release)
	}
	if ctx != nil && ctx.Done() != nil {
		s := context.AfterFunc(ctx, release)
		mu.Lock()
		if released {
			mu.Unlock()
			s()
		} else {
			stop = s
			mu.Unlock()
		}
	}
	return release
}

func ensureJSGlobalObject(prop string) (any, bool) {
	if obj, ok := interop.JSGlobal(prop); ok {
		return obj, true
	}
	if err := interop.SafeSet(nil, prop, map[string]any{}); err != nil {
		return nil, false
	}
	return interop.JSGlobal(prop)
}

func deleteJSProperty(target any, prop string) {
	if target == nil || prop == "" {
		return
	}
	if refl, ok := interop.JSGlobal("Reflect"); ok {
		interop.Call(refl, "deleteProperty", target, prop)
	}
}

func setMockMapEntry(globalName, key string, val any) bool {
	existing, exists := interop.JSGlobal(globalName)
	var next map[string]any
	if exists {
		m, ok := existing.(map[string]any)
		if !ok {
			return false
		}
		next = make(map[string]any, len(m)+1)
		for k, v := range m {
			next[k] = v
		}
	} else {
		next = make(map[string]any, 1)
	}
	next[key] = val
	interop.SetMockGlobal(globalName, next)
	return true
}

func deleteMockMapEntry(globalName, key string) {
	existing, exists := interop.JSGlobal(globalName)
	if !exists {
		return
	}
	m, ok := existing.(map[string]any)
	if !ok {
		return
	}
	if _, present := m[key]; !present {
		return
	}
	next := make(map[string]any, len(m)-1)
	for k, v := range m {
		if k != key {
			next[k] = v
		}
	}
	interop.SetMockGlobal(globalName, next)
}

func wrapExposedValue(ctx context.Context, fn any) (val any, release func(), ok bool) {
	if fn == nil {
		return nil, func() {}, false
	}
	switch f := fn.(type) {
	case func(args []any) any:
		if f == nil {
			return nil, func() {}, false
		}
		v, rel := interop.SafeFunc(ctx, func(_ any, args []any) any {
			return f(args)
		})
		return v, rel, true
	case func(this any, args []any) any:
		if f == nil {
			return nil, func() {}, false
		}
		v, rel := interop.SafeFunc(ctx, f)
		return v, rel, true
	case func([]any):
		if f == nil {
			return nil, func() {}, false
		}
		v, rel := interop.SafeFunc(ctx, func(_ any, args []any) any {
			f(args)
			return nil
		})
		return v, rel, true
	case func() any:
		if f == nil {
			return nil, func() {}, false
		}
		v, rel := interop.SafeFunc(ctx, func(_ any, _ []any) any {
			return f()
		})
		return v, rel, true
	case func():
		if f == nil {
			return nil, func() {}, false
		}
		v, rel := interop.SafeFunc(ctx, func(_ any, _ []any) any {
			f()
			return nil
		})
		return v, rel, true
	default:
		return fn, func() {}, true
	}
}

// Expose registers a panic-contained Go callback on window.__FW_EXPOSED__[name]
// (for browser test harnesses such as `fw test --browser`) and, when name does
// not collide with a reserved browser global or an existing window property,
// also on the browser global object window[name]. The registration is scoped to
// ctx's rx.Owner and cancellation lifecycle.
//
// Any panic inside fn is recovered and routed to rx.Owner.ReportError /
// app.WithOnError instead of crashing the Go WebAssembly runtime. Use
// interop.ArgString, interop.ArgInt, interop.ArgFloat, and interop.ArgBool to
// read JavaScript arguments without type-mismatch panics.
func Expose(ctx context.Context, name string, fn func(args []any) any) (release func()) {
	if name == "" || fn == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if ctx.Err() != nil || (owner != nil && owner.Disposed()) {
		return func() {}
	}

	tok := exposeSeq.Add(1)
	jsRuntime := isJSRuntime()

	exposeMu.Lock()
	owned := fwOwnedTopGlobals[name] != 0
	collides := isReservedWindowName(name) || (existsOnWindow(name) && !owned)
	exposeMu.Unlock()

	if !collides {
		exposeMu.Lock()
		if fwOwnedTopGlobals == nil {
			fwOwnedTopGlobals = make(map[string]uint64)
		}
		if exposedTokens == nil {
			exposedTokens = make(map[string]uint64)
		}
		fwOwnedTopGlobals[name] = tok
		exposedTokens[name] = tok
		exposeMu.Unlock()

		relInner := interop.ExposeFunc(ctx, name, fn)
		if !jsRuntime {
			if wrapped, ok := interop.JSGlobal(name); ok {
				exposeMu.Lock()
				if exposedTokens[name] == tok {
					setMockMapEntry("__FW_EXPOSED__", name, wrapped)
				}
				exposeMu.Unlock()
			}
		}

		return bindExposeCleanup(ctx, owner, func() {
			exposeMu.Lock()
			if fwOwnedTopGlobals[name] == tok {
				delete(fwOwnedTopGlobals, name)
			}
			if !jsRuntime && exposedTokens[name] == tok {
				delete(exposedTokens, name)
				deleteMockMapEntry("__FW_EXPOSED__", name)
			} else if jsRuntime && exposedTokens[name] == tok {
				delete(exposedTokens, name)
			}
			exposeMu.Unlock()
			relInner()
		})
	}

	// Colliding or reserved name: never clobber window[name]; register only on
	// window.__FW_EXPOSED__[name].
	jsVal, relSafe := interop.SafeFunc(ctx, func(_ any, args []any) any {
		return fn(args)
	})

	exposeMu.Lock()
	if exposedTokens == nil {
		exposedTokens = make(map[string]uint64)
	}
	exposedTokens[name] = tok
	var exposedObj any
	if jsRuntime {
		if obj, ok := ensureJSGlobalObject("__FW_EXPOSED__"); ok {
			if err := interop.SafeSet(obj, name, jsVal); err == nil {
				exposedObj = obj
			}
		}
	} else {
		setMockMapEntry("__FW_EXPOSED__", name, jsVal)
	}
	exposeMu.Unlock()

	return bindExposeCleanup(ctx, owner, func() {
		exposeMu.Lock()
		if exposedTokens[name] == tok {
			delete(exposedTokens, name)
			if jsRuntime {
				deleteJSProperty(exposedObj, name)
			} else {
				deleteMockMapEntry("__FW_EXPOSED__", name)
			}
		}
		exposeMu.Unlock()
		relSafe()
	})
}

// ExposeNamespace safely creates or reuses window[namespace] (when namespace is
// not a reserved browser global) and attaches fn as window[namespace][name],
// while always mirroring it to window.__FW_EXPOSED__[namespace+"."+name].
// Recognized Go callback signatures (func([]any) any, func(any, []any) any,
// func([]any), func() any, func()) are wrapped with interop.SafeFunc for panic
// containment and automatic js.Func.Release() on release(), Owner.Dispose(), or
// ctx.Done().
func ExposeNamespace(ctx context.Context, namespace, name string, fn any) func() {
	if namespace == "" || name == "" || fn == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if ctx.Err() != nil || (owner != nil && owner.Disposed()) {
		return func() {}
	}

	val, relSafe, ok := wrapExposedValue(ctx, fn)
	if !ok {
		return func() {}
	}

	tok := exposeSeq.Add(1)
	mirrorKey := namespace + "." + name
	jsRuntime := isJSRuntime()
	nsAllowed := !isReservedWindowName(namespace)

	exposeMu.Lock()
	if exposedTokens == nil {
		exposedTokens = make(map[string]uint64)
	}
	exposedTokens[mirrorKey] = tok
	var (
		exposedObj any
		nsObj      any
		nsSet      bool
	)
	if jsRuntime {
		if obj, okObj := ensureJSGlobalObject("__FW_EXPOSED__"); okObj {
			if err := interop.SafeSet(obj, mirrorKey, val); err == nil {
				exposedObj = obj
			}
		}
		if nsAllowed {
			if obj, okNS := ensureJSGlobalObject(namespace); okNS {
				if err := interop.SafeSet(obj, name, val); err == nil {
					nsObj = obj
					nsSet = true
					if nsTokens == nil {
						nsTokens = make(map[string]uint64)
					}
					nsTokens[mirrorKey] = tok
				}
			}
		}
	} else {
		setMockMapEntry("__FW_EXPOSED__", mirrorKey, val)
		if nsAllowed {
			if setMockMapEntry(namespace, name, val) {
				nsSet = true
				if nsTokens == nil {
					nsTokens = make(map[string]uint64)
				}
				nsTokens[mirrorKey] = tok
			}
		}
	}
	exposeMu.Unlock()

	return bindExposeCleanup(ctx, owner, func() {
		exposeMu.Lock()
		if exposedTokens[mirrorKey] == tok {
			delete(exposedTokens, mirrorKey)
			if jsRuntime {
				deleteJSProperty(exposedObj, mirrorKey)
			} else {
				deleteMockMapEntry("__FW_EXPOSED__", mirrorKey)
			}
		}
		if nsSet && nsTokens[mirrorKey] == tok {
			delete(nsTokens, mirrorKey)
			if jsRuntime {
				deleteJSProperty(nsObj, name)
			} else {
				deleteMockMapEntry(namespace, name)
			}
		}
		exposeMu.Unlock()
		relSafe()
	})
}
