//go:build js && wasm && fwdev

package devtools

import (
	"context"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const overlayRefreshInterval = 1000 * time.Millisecond

var (
	overlayMu     sync.Mutex
	activeOverlay *devOverlay
	sessionHotkey bool
)

// overlayTabs are the tabs in display order. The first one opens with the overlay.
var overlayTabs = [...]struct{ name, label string }{
	{"signals", "Signals"},
	{"tree", "Tree"},
	{"why", "Why"},
	{"profiler", "Profiler"},
	{"scale", "Scale"},
	{"lifetimes", "Lifetimes"},
	{"stores", "Stores"},
}

type domListener struct {
	target js.Value
	event  string
	fn     js.Func
}

type devOverlay struct {
	mu        sync.Mutex
	closed    bool
	visible   bool
	collapsed bool
	activeTab string // the name of one of overlayTabs

	selected uint64            // owner ID of the component the Why tab explains
	drafts   map[string]string // signal values typed but not written, by key
	editNote string            // why the last signal edit was refused
	outline  *wasmSession      // draws the outline of the component pointed at

	cancel         context.CancelFunc
	cleanOnce      sync.Once
	global         js.Value
	win            js.Value
	doc            js.Value
	rootEl         js.Value
	badgeEl        js.Value
	bodyEl         js.Value
	contentEl      js.Value
	collapseB      js.Value
	tabButtons     []js.Value // one for each of overlayTabs
	listeners      []domListener
	storeListeners []domListener
}

// MountOverlay mounts the CSP-safe, collapsible in-page DevTools panel (signals,
// component tree, why-chain, profiler) on document.body (or documentElement) in js/wasm -tags fwdev builds.
// All DOM nodes, js.Func closures, event listeners, and timers are cleaned up when ctx
// is cancelled or its rx.Owner is disposed.
func MountOverlay(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}

	overlayMu.Lock()
	prev := activeOverlay
	activeOverlay = nil
	hasSessionKey := sessionHotkey
	overlayMu.Unlock()

	if prev != nil {
		prev.cleanup()
	}

	global := js.Global()
	win := global.Get("window")
	if !isJSObject(win) {
		win = global
	}
	doc := global.Get("document")
	if !isJSObject(doc) {
		return
	}
	host := doc.Get("body")
	if !isJSObject(host) {
		host = doc.Get("documentElement")
	}
	if !isJSObject(host) {
		return
	}

	ovCtx, cancel := context.WithCancel(ctx)
	ov := &devOverlay{
		visible:   true,
		collapsed: false,
		activeTab: overlayTabs[0].name,
		drafts:    make(map[string]string),
		outline:   &wasmSession{global: global, win: win},
		cancel:    cancel,
		global:    global,
		win:       win,
		doc:       doc,
	}

	if !ov.buildDOM(host, !hasSessionKey) {
		ov.cleanup()
		return
	}
	ov.render()

	overlayMu.Lock()
	prev = activeOverlay
	activeOverlay = ov
	overlayMu.Unlock()

	if prev != nil && prev != ov {
		prev.cleanup()
	}

	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(ov.cleanup)
	}

	go ov.runLoop(ovCtx)
}

func unmountActiveOverlay() {
	overlayMu.Lock()
	ov := activeOverlay
	activeOverlay = nil
	overlayMu.Unlock()
	if ov != nil {
		ov.cleanup()
	}
}

func toggleOverlayForSession(ctx context.Context) bool {
	overlayMu.Lock()
	ov := activeOverlay
	overlayMu.Unlock()

	if ov == nil || ov.isClosed() {
		MountOverlay(ctx)
		overlayMu.Lock()
		ov = activeOverlay
		overlayMu.Unlock()
		return ov != nil && !ov.isClosed()
	}
	return ov.toggleVisible()
}

func (ov *devOverlay) cleanup() {
	ov.cleanOnce.Do(func() {
		ov.mu.Lock()
		ov.closed = true
		cancel := ov.cancel
		listeners := ov.listeners
		ov.listeners = nil
		storeListeners := ov.storeListeners
		ov.storeListeners = nil
		root := ov.rootEl
		ov.rootEl = js.Undefined()
		ov.badgeEl = js.Undefined()
		ov.bodyEl = js.Undefined()
		ov.contentEl = js.Undefined()
		ov.collapseB = js.Undefined()
		ov.tabButtons = nil
		ov.mu.Unlock()

		overlayMu.Lock()
		if activeOverlay == ov {
			activeOverlay = nil
		}
		overlayMu.Unlock()

		if cancel != nil {
			cancel()
		}

		for _, l := range storeListeners {
			safeCall(l.target, "removeEventListener", l.event, l.fn)
			l.fn.Release()
		}
		for _, l := range listeners {
			safeCall(l.target, "removeEventListener", l.event, l.fn)
			l.fn.Release()
		}

		ov.outline.clearHighlight()
		removeDOMNode(root)
	})
}
