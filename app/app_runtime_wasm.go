//go:build js && wasm

package app

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// wasmRuntime holds all per-mount browser state with zero package-level globals.
type wasmRuntime struct {
	app       *App
	js        *jsGlobals
	rxRT      *rx.Runtime
	rootOwner *rx.Owner
	css       *cssManager
	events    *eventManager
	// chunkHydrators maps a deferred Suspense chunk id to the hydrator that runs
	// when its template arrives. Released by cleanupStreamHydrators.
	chunkHydrators map[string]func()
	head           *headManager
	domBridge      domBridge
	whenPriority   atomic.Int32
	shutdownCh     chan struct{}
	shutdownOnce   sync.Once
	pendingScope   *scopeCursor
	inSVG          bool
	// hydrateChunks counts chunked For lists that still have unbound rows;
	// while it is non-zero acquireWasmReady parks its owner in readyOwner and
	// the last list to settle replays the call (CL-06).
	hydrateChunks int
	readyOwner    *rx.Owner
	htmlBufMu     sync.Mutex
	htmlBufFree   [4]*htmlBuf
	htmlBufN      int
	// attach holds the mount hooks of a tree that is still being built.
	attach attachGate
}

func newWasmRuntime(a *App, rootOwner *rx.Owner) *wasmRuntime {
	jg := newJSGlobals()
	cm := newCSSManager(jg)
	rt := &wasmRuntime{
		app:        a,
		js:         jg,
		rxRT:       rootOwner.Runtime(),
		rootOwner:  rootOwner,
		css:        cm,
		head:       newHeadManager(jg),
		shutdownCh: make(chan struct{}),
	}
	rt.initDOMBridge()
	if rt.domBridge.enabled {
		rxinternal.SetAfterFlush(rt.rxRT, rt.flushDOMOps)
	}
	rt.events = newEventManager(rt)
	rootOwner.OnCleanup(func() {
		rt.closeShutdown()
	})
	return rt
}

func (rt *wasmRuntime) closeShutdown() {
	rt.shutdownOnce.Do(func() {
		close(rt.shutdownCh)
	})
}

func (rt *wasmRuntime) reportError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	recordDevtoolsError(err)
	if pe, ok := err.(*PanicError); ok && pe != nil {
		populatePanicContext(pe)
	}
	showDevPanicOverlay(err)
	if rt.app != nil {
		if rt.app.onClientCrash != nil {
			rt.app.onClientCrash(err)
		}
		if rt.app.onError != nil {
			rt.app.onError(ctx, err)
			return
		}
	}
	logUnhandledDev(err)
}

func recoverToPanicError(r any) *PanicError {
	if r == nil {
		return nil
	}
	if pe, ok := r.(*PanicError); ok && pe != nil {
		populatePanicContext(pe)
		return pe
	}
	pe := &PanicError{
		Value: r,
		Stack: captureStack(),
	}
	populatePanicContext(pe)
	return pe
}

// populatePanicContext enriches pe with best-effort browser Route, RequestID,
// and (under -tags fwdev) RecentCauses from the reactive causal ring buffer.
func populatePanicContext(pe *PanicError) {
	if pe == nil {
		return
	}
	defer func() { _ = recover() }()
	if pe.Route == "" || pe.RequestID == "" {
		g := js.Global()
		if !jsNil(g) {
			if pe.Route == "" {
				if loc := g.Get("location"); !jsNil(loc) {
					pe.Route = jsString(loc.Get("pathname"))
				}
			}
			if pe.RequestID == "" {
				if doc := g.Get("document"); !jsNil(doc) {
					if el := doc.Call("querySelector", `meta[name="fw-request-id"]`); !jsNil(el) {
						pe.RequestID = jsString(el.Call("getAttribute", "content"))
					}
				}
			}
		}
	}
	if devhook.Enabled && len(pe.RecentCauses) == 0 {
		events := devhook.CausalSnapshot()
		if len(events) > 0 {
			causes := make([]string, len(events))
			for i, ev := range events {
				s := ev.Kind + ":" + ev.Target
				if ev.Detail != "" {
					s += " (" + ev.Detail + ")"
				}
				causes[i] = s
			}
			pe.RecentCauses = causes
		}
	}
}

const (
	wasmReadyGlobal      = "__FW_WASM_READY__"
	wasmReadyCountGlobal = "__FW_WASM_READY_COUNT__"
)

// acquireWasmReady sets window.__FW_WASM_READY__ = true once the first active
// Wasm mount (app.Mount or app.MountIslands) finishes hydration/mounting and
// flushes its initial post-mount rx.Effect batch. Reference counting stored on
// window ensures the flag is written to true exactly once even when app.Mount
// and app.MountIslands (or multiple Mount calls) are active simultaneously, and
// clears it to false once every active mount is disposed so a later remount can
// hand off cleanly. No inline script or eval is used (Strict-CSP-safe).
//
// While chunked For hydration still has unbound rows the call is parked in
// rt.readyOwner and replayed by the last list to settle, so a ready page never
// has rows without handlers.
func acquireWasmReady(rt *wasmRuntime, owner *rx.Owner) {
	if rt.hydrateChunks > 0 {
		rt.readyOwner = owner
		return
	}
	win := rt.js.win
	if jsNil(win) {
		return
	}
	if owner != nil && owner.Disposed() {
		return
	}
	count := jsInt(win.Get(wasmReadyCountGlobal))
	if count < 0 {
		count = 0
	}
	win.Set(wasmReadyCountGlobal, count+1)
	if !win.Get(wasmReadyGlobal).Truthy() {
		win.Set(wasmReadyGlobal, true)
		dispatchWasmReadyEvent(win)
	}
	if owner == nil {
		return
	}
	var releaseOnce sync.Once
	owner.OnCleanup(func() {
		releaseOnce.Do(func() {
			if jsNil(win) {
				return
			}
			cur := jsInt(win.Get(wasmReadyCountGlobal))
			next := cur - 1
			if next <= 0 {
				win.Set(wasmReadyCountGlobal, 0)
				if win.Get(wasmReadyGlobal).Truthy() {
					win.Set(wasmReadyGlobal, false)
				}
				return
			}
			win.Set(wasmReadyCountGlobal, next)
		})
	})
}

func dispatchWasmReadyEvent(win js.Value) {
	defer func() { _ = recover() }()
	if jsNil(win) {
		return
	}
	dispatchFn := win.Get("dispatchEvent")
	if dispatchFn.Type() != js.TypeFunction {
		return
	}
	g := js.Global()
	for _, name := range [...]string{"CustomEvent", "Event"} {
		if ctor := win.Get(name); ctor.Type() == js.TypeFunction {
			win.Call("dispatchEvent", ctor.New("fw:ready"))
			return
		}
		if ctor := g.Get(name); ctor.Type() == js.TypeFunction {
			win.Call("dispatchEvent", ctor.New("fw:ready"))
			return
		}
	}
}

func isWorkerScope() bool {
	win := js.Global().Get("window")
	return jsNil(win)
}
