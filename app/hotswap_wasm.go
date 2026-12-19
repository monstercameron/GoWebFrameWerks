//go:build js && wasm && !production

package app

import (
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const hotswapStorageKey = "__fw_hotswap_signals"

// installHotSwap exposes window.__FW_HOTSWAP__ for devserver live reload.
// Callers must invoke it strictly after initial mount/hydration and DOM event
// handler attachment complete (matching window.__FW_WASM_READY__). Tests and
// browser integrations should wait on window.__FW_WASM_READY__ === true (which
// is set in both dev and production builds) rather than window.__FW_HOTSWAP__.
func installHotSwap(rt *wasmRuntime, rootOwner *rx.Owner, mountEl js.Value) {
	if rt == nil || rt.js.win.IsUndefined() || rt.js.win.IsNull() {
		return
	}

	var once sync.Once
	var runPromiseMu sync.Mutex
	runPromise := js.Undefined()

	// The js.Func handles are deliberately never released: the dev server keeps
	// its reference to the hot-swap object across teardown() and still calls
	// setRunPromise()/teardown() afterwards, and releasing a handle while it is
	// executing (teardown disposes the owner that would release it) turns the
	// next call into "call to released function". Five small handles per dev
	// runtime are reclaimed with the discarded Wasm instance.
	trackFunc := js.FuncOf

	teardown := func() js.Value {
		runPromiseMu.Lock()
		prevPromise := runPromise
		runPromiseMu.Unlock()

		once.Do(func() {
			if devhook.Enabled {
				if snap := devhook.SnapshotSignalsJSON(); len(snap) > 0 {
					writeSessionStorage(rt.js.win, hotswapStorageKey, string(snap))
				}
			}

			if rootOwner != nil {
				rootOwner.Dispose()
			}
			rt.head.reset()
			rt.css.clear()
			invalidateServerRender(rt, mountEl)
			if !mountEl.IsUndefined() && !mountEl.IsNull() {
				mountEl.Set("textContent", "")
			}
			rt.closeShutdown()
		})
		return prevPromise
	}

	teardownFn := trackFunc(func(_ js.Value, _ []js.Value) any {
		prev := teardown()
		if prev.IsUndefined() || prev.IsNull() {
			return nil
		}
		return prev
	})

	setRunPromiseFn := trackFunc(func(_ js.Value, args []js.Value) any {
		runPromiseMu.Lock()
		if len(args) > 0 {
			runPromise = args[0]
		} else {
			runPromise = js.Undefined()
		}
		runPromiseMu.Unlock()
		return nil
	})

	snapshotSignalsFn := trackFunc(func(_ js.Value, _ []js.Value) any {
		if !devhook.Enabled {
			return ""
		}
		snap := devhook.SnapshotSignalsJSON()
		if len(snap) == 0 {
			return ""
		}
		return string(snap)
	})

	restoreSignalsFn := trackFunc(func(_ js.Value, args []js.Value) any {
		if !devhook.Enabled || len(args) == 0 {
			return 0
		}
		raw := jsSnapshotToString(args[0])
		if raw == "" {
			return 0
		}
		return devhook.RestoreSignalsJSON([]byte(raw))
	})

	setSignalFn := trackFunc(func(_ js.Value, args []js.Value) any {
		if !devhook.Enabled || len(args) < 2 || args[0].Type() != js.TypeString {
			return false
		}
		key := args[0].String()
		if key == "" {
			return false
		}
		val := jsSignalValToGo(args[1])
		for _, e := range devhook.Signals() {
			if e.Key == key && e.Set != nil {
				return e.Set(val)
			}
		}
		return false
	})

	hsObj := rt.js.objectObj.New()
	hsObj.Set("teardown", teardownFn)
	hsObj.Set("setRunPromise", setRunPromiseFn)
	hsObj.Set("snapshotSignals", snapshotSignalsFn)
	hsObj.Set("restoreSignals", restoreSignalsFn)
	hsObj.Set("setSignal", setSignalFn)
	rt.js.win.Set("__FW_HOTSWAP__", hsObj)

	if rootOwner != nil {
		rootOwner.OnCleanup(func() {
			if !jsNil(rt.js.win) && rt.js.win.Get("__FW_HOTSWAP__").Equal(hsObj) {
				rt.js.win.Set("__FW_HOTSWAP__", js.Null())
			}
		})
	}
}

// invalidateServerRender drops the server render's boot payload and root marker
// once the page is torn down for a hot swap. The next instance must do a clean
// client mount: its boot hashes describe CSS that teardown just removed, and
// its boot data (resources, route loaders) is stale after a code change.
func invalidateServerRender(rt *wasmRuntime, mountEl js.Value) {
	if !jsNil(rt.js.doc) {
		if boot := rt.js.doc.Call("querySelector", "#__fw_boot"); !jsNil(boot) {
			if p := boot.Get("parentNode"); !jsNil(p) {
				p.Call("removeChild", boot)
			}
		}
	}
	if !jsNil(mountEl) {
		mountEl.Call("removeAttribute", "data-fw-root")
	}
}

func jsSnapshotToString(v js.Value) (out string) {
	defer func() { _ = recover() }()
	if v.IsUndefined() || v.IsNull() {
		return ""
	}
	if v.Type() == js.TypeString {
		return v.String()
	}
	jsonObj := js.Global().Get("JSON")
	if jsonObj.IsUndefined() || jsonObj.IsNull() {
		return ""
	}
	res := jsonObj.Call("stringify", v)
	if res.Type() == js.TypeString {
		return res.String()
	}
	return ""
}

func jsSignalValToGo(v js.Value) any {
	switch v.Type() {
	case js.TypeString:
		return v.String()
	case js.TypeNumber:
		return v.Float()
	case js.TypeBoolean:
		return v.Bool()
	default:
		return nil
	}
}

func restoreHotSwapSignals(rt *wasmRuntime) {
	if !devhook.Enabled || rt == nil || rt.js.win.IsUndefined() || rt.js.win.IsNull() {
		return
	}
	raw := readAndClearSessionStorage(rt.js.win, hotswapStorageKey)
	if raw != "" {
		devhook.RestoreSignalsJSON([]byte(raw))
	}
}

func writeSessionStorage(win js.Value, key, val string) {
	defer func() {
		_ = recover()
	}()
	ss, panicVal := jsutil.SafeGet(win, "sessionStorage")
	if panicVal != nil || ss.IsUndefined() || ss.IsNull() {
		return
	}
	ss.Call("setItem", key, val)
}

func readAndClearSessionStorage(win js.Value, key string) string {
	var out string
	defer func() {
		_ = recover()
	}()
	ss, panicVal := jsutil.SafeGet(win, "sessionStorage")
	if panicVal != nil || ss.IsUndefined() || ss.IsNull() {
		return ""
	}
	v := ss.Call("getItem", key)
	if v.Type() == js.TypeString {
		out = v.String()
	}
	ss.Call("removeItem", key)
	return out
}
