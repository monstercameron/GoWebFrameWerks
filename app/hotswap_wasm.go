//go:build js && wasm

package app

import (
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const hotswapStorageKey = "__fw_hotswap_signals"

func installHotSwap(rt *wasmRuntime, rootOwner *rx.Owner, mountEl js.Value) {
	if rt == nil || rt.js.win.IsUndefined() || rt.js.win.IsNull() {
		return
	}

	var once sync.Once
	var teardownFn js.Func

	teardown := func() {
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
			if !mountEl.IsUndefined() && !mountEl.IsNull() {
				mountEl.Set("textContent", "")
			}
			rt.closeShutdown()
		})
	}

	teardownFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		teardown()
		return nil
	})

	hsObj := rt.js.objectObj.New()
	hsObj.Set("teardown", teardownFn)
	rt.js.win.Set("__FW_HOTSWAP__", hsObj)

	if rootOwner != nil {
		rootOwner.OnCleanup(func() {
			teardownFn.Release()
		})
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
