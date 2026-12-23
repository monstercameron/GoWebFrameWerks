//go:build js && wasm

package router

import (
	"context"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

const (
	maxSavedScrolls   = 256
	maxHistoryEntries = 256
)

type scrollPos struct {
	x float64
	y float64
}

type historyController struct {
	mu       sync.Mutex
	mux      *Mux
	rc       *Context
	ctx      context.Context
	onCommit func(res *MatchResult, node h.Node)

	idx           int
	nextIdx       int
	entries       []string // headless fallback when window.history is unavailable (e.g. Node tests)
	scrolls       map[int]scrollPos
	scrollOrder   []int
	lastPopURL    string
	hasLastPopURL bool
	disposed      bool

	popFn      js.Func
	hasPopFn   bool
	hashFn     js.Func
	hasHashFn  bool
	openFn     js.Func
	hasOpenFn  bool
	workers    js.Value // navigator.serviceWorker, or undefined
	window     js.Value
	historyObj js.Value
}

func newHistoryController(mux *Mux, rc *Context, ctx context.Context, onCommit func(res *MatchResult, node h.Node)) *historyController {
	win := js.Global().Get("window")
	hist := js.Undefined()
	if !win.IsUndefined() && !win.IsNull() {
		hist = win.Get("history")
	}
	hc := &historyController{
		mux:        mux,
		rc:         rc,
		ctx:        ctx,
		onCommit:   onCommit,
		nextIdx:    1,
		scrolls:    make(map[int]scrollPos),
		window:     win,
		historyObj: hist,
	}

	if !hist.IsUndefined() && !hist.IsNull() {
		var state js.Value
		func() {
			defer func() { _ = recover() }()
			hist.Set("scrollRestoration", "manual")
			state = hist.Get("state")
		}()
		if !state.IsUndefined() && !state.IsNull() && state.Type() == js.TypeObject {
			v := state.Get("__fw_idx")
			if v.Type() == js.TypeNumber {
				hc.idx = v.Int()
				if hc.idx >= hc.nextIdx {
					hc.nextIdx = hc.idx + 1
				}
			}
		} else {
			hc.replaceBrowserState(rc.locSig.Peek(), 0)
		}
	} else {
		loc := rc.locSig.Peek()
		hc.entries = []string{formatURL(loc.Path, loc.RawQuery, loc.Hash)}
	}

	if !win.IsUndefined() && !win.IsNull() {
		hc.popFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
			hc.handlePopState(args)
			return nil
		})
		hc.hasPopFn = true
		win.Call("addEventListener", "popstate", hc.popFn)

		if mux != nil && mux.HashMode() {
			hc.hashFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
				hc.handleHashChange()
				return nil
			})
			hc.hasHashFn = true
			win.Call("addEventListener", "hashchange", hc.hashFn)
		}
		hc.listenOpenRequests()
	}

	return hc
}

func (hc *historyController) dispose() {
	hc.mu.Lock()
	if hc.disposed {
		hc.mu.Unlock()
		return
	}
	hc.disposed = true
	hc.onCommit = nil
	win := hc.window
	hasPop := hc.hasPopFn
	popFn := hc.popFn
	hc.hasPopFn = false
	hasHash := hc.hasHashFn
	hashFn := hc.hashFn
	hc.hasHashFn = false
	hasOpen := hc.hasOpenFn
	openFn := hc.openFn
	hc.hasOpenFn = false
	workers := hc.workers
	hc.mu.Unlock()

	if !win.IsUndefined() && !win.IsNull() {
		if hasPop {
			win.Call("removeEventListener", "popstate", popFn)
			popFn.Release()
		}
		if hasHash {
			win.Call("removeEventListener", "hashchange", hashFn)
			hashFn.Release()
		}
		if hasOpen {
			win.Call("removeEventListener", openRequestType, openFn)
			if workers.Type() == js.TypeObject {
				workers.Call("removeEventListener", "message", openFn)
			}
			openFn.Release()
		}
	}
}

func (hc *historyController) saveScrollBeforeSwap() {
	hc.mu.Lock()
	if !hc.disposed {
		hc.saveCurrentScrollLocked()
	}
	hc.mu.Unlock()
}

func (hc *historyController) saveCurrentScrollLocked() {
	if hc.window.IsUndefined() || hc.window.IsNull() {
		return
	}
	xv := hc.window.Get("scrollX")
	yv := hc.window.Get("scrollY")
	// A partial host may omit the offsets; Float panics on non-numbers.
	if xv.Type() != js.TypeNumber || yv.Type() != js.TypeNumber {
		return
	}
	x, y := xv.Float(), yv.Float()
	if _, exists := hc.scrolls[hc.idx]; !exists {
		hc.scrollOrder = append(hc.scrollOrder, hc.idx)
		if len(hc.scrollOrder) > maxSavedScrolls {
			evict := hc.scrollOrder[0]
			copy(hc.scrollOrder, hc.scrollOrder[1:])
			hc.scrollOrder = hc.scrollOrder[:len(hc.scrollOrder)-1]
			delete(hc.scrolls, evict)
		}
	}
	hc.scrolls[hc.idx] = scrollPos{x: x, y: y}
}

func (hc *historyController) currentBrowserURL() string {
	if hc.window.IsUndefined() || hc.window.IsNull() {
		return "/"
	}
	loc := hc.window.Get("location")
	if hc.mux != nil && hc.mux.HashMode() {
		hash := loc.Get("hash").String()
		hash = strings.TrimPrefix(hash, "#")
		if hash == "" {
			return "/"
		}
		return hash
	}
	return loc.Get("pathname").String() + loc.Get("search").String() + loc.Get("hash").String()
}

func (hc *historyController) handlePopState(args []js.Value) {
	targetURL := hc.currentBrowserURL()
	hc.mu.Lock()
	if hc.disposed {
		hc.mu.Unlock()
		return
	}
	hc.saveCurrentScrollLocked()
	targetIdx := 0
	if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
		st := args[0].Get("state")
		if !st.IsUndefined() && !st.IsNull() && st.Type() == js.TypeObject {
			v := st.Get("__fw_idx")
			if v.Type() == js.TypeNumber {
				targetIdx = v.Int()
			}
		}
	}
	hc.lastPopURL = targetURL
	hc.hasLastPopURL = true
	hc.mu.Unlock()

	go hc.rc.navigateWithConfig(targetURL, navConfig{
		fromHistory: true,
		historyIdx:  targetIdx,
		scroll:      true,
	})
}

func (hc *historyController) handleHashChange() {
	targetURL := hc.currentBrowserURL()
	hc.mu.Lock()
	if hc.disposed {
		hc.mu.Unlock()
		return
	}
	if hc.hasLastPopURL && hc.lastPopURL == targetURL {
		hc.hasLastPopURL = false
		hc.lastPopURL = ""
		hc.mu.Unlock()
		return
	}
	hc.hasLastPopURL = false
	hc.lastPopURL = ""
	hc.saveCurrentScrollLocked()
	targetIdx := hc.idx
	hc.mu.Unlock()

	go hc.rc.navigateWithConfig(targetURL, navConfig{
		fromHistory: true,
		historyIdx:  targetIdx,
		scroll:      true,
	})
}

func (hc *historyController) back() {
	hc.mu.Lock()
	disposed := hc.disposed
	hist := hc.historyObj
	if !disposed && (hist.IsUndefined() || hist.IsNull()) {
		if hc.idx <= 0 || hc.idx-1 >= len(hc.entries) {
			hc.mu.Unlock()
			return
		}
		targetIdx := hc.idx - 1
		target := hc.entries[targetIdx]
		hc.mu.Unlock()
		hc.rc.navigateWithConfig(target, navConfig{fromHistory: true, historyIdx: targetIdx, scroll: true})
		return
	}
	hc.mu.Unlock()
	if disposed || hist.IsUndefined() || hist.IsNull() {
		return
	}
	func() {
		defer func() { _ = recover() }()
		hist.Call("back")
	}()
}

func (hc *historyController) forward() {
	hc.mu.Lock()
	disposed := hc.disposed
	hist := hc.historyObj
	if !disposed && (hist.IsUndefined() || hist.IsNull()) {
		if hc.idx+1 >= len(hc.entries) {
			hc.mu.Unlock()
			return
		}
		targetIdx := hc.idx + 1
		target := hc.entries[targetIdx]
		hc.mu.Unlock()
		hc.rc.navigateWithConfig(target, navConfig{fromHistory: true, historyIdx: targetIdx, scroll: true})
		return
	}
	hc.mu.Unlock()
	if disposed || hist.IsUndefined() || hist.IsNull() {
		return
	}
	func() {
		defer func() { _ = recover() }()
		hist.Call("forward")
	}()
}

func (hc *historyController) formatBrowserURL(loc Location) string {
	if hc.mux != nil && hc.mux.HashMode() {
		return "#" + formatURL(loc.Path, loc.RawQuery, "")
	}
	return formatURL(loc.Path, loc.RawQuery, loc.Hash)
}

func (hc *historyController) pushMemoryEntryLocked(loc Location) {
	url := formatURL(loc.Path, loc.RawQuery, loc.Hash)
	if hc.idx >= 0 && hc.idx+1 < len(hc.entries) {
		hc.entries = hc.entries[:hc.idx+1]
	}
	hc.entries = append(hc.entries, url)
	if len(hc.entries) > maxHistoryEntries {
		drop := len(hc.entries) - maxHistoryEntries
		copy(hc.entries, hc.entries[drop:])
		for i := len(hc.entries) - drop; i < len(hc.entries); i++ {
			hc.entries[i] = ""
		}
		hc.entries = hc.entries[:maxHistoryEntries]
	}
	hc.idx = len(hc.entries) - 1
}

func (hc *historyController) replaceMemoryEntryLocked(loc Location) {
	url := formatURL(loc.Path, loc.RawQuery, loc.Hash)
	if hc.idx >= 0 && hc.idx < len(hc.entries) {
		hc.entries[hc.idx] = url
	} else {
		hc.entries = append(hc.entries, url)
		hc.idx = len(hc.entries) - 1
	}
}

func (hc *historyController) tryCallHistoryState(method string, hist js.Value, loc Location, idx int) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	state := js.Global().Get("Object").New()
	state.Set("__fw_idx", idx)
	hist.Call(method, state, "", hc.formatBrowserURL(loc))
	return true
}

func (hc *historyController) pushBrowserState(loc Location, idx int) {
	hc.mu.Lock()
	hist := hc.historyObj
	if hist.IsUndefined() || hist.IsNull() {
		hc.pushMemoryEntryLocked(loc)
		hc.mu.Unlock()
		return
	}
	hc.mu.Unlock()

	if !hc.tryCallHistoryState("pushState", hist, loc, idx) {
		var prevURL string
		if hc.rc != nil {
			prev := hc.rc.locSig.Peek()
			prevURL = formatURL(prev.Path, prev.RawQuery, prev.Hash)
		}
		nextURL := formatURL(loc.Path, loc.RawQuery, loc.Hash)

		hc.mu.Lock()
		// Degrade gracefully to in-memory history on SecurityError (e.g. srcdoc
		// iframes) or Safari's pushState/replaceState rate limits.
		hc.historyObj = js.Undefined()
		if len(hc.entries) == 0 && prevURL != "" && prevURL != nextURL {
			hc.entries = append(hc.entries, prevURL)
			hc.idx = 0
		}
		hc.pushMemoryEntryLocked(loc)
		hc.mu.Unlock()
	}
}

func (hc *historyController) replaceBrowserState(loc Location, idx int) {
	hc.mu.Lock()
	hist := hc.historyObj
	if hist.IsUndefined() || hist.IsNull() {
		hc.replaceMemoryEntryLocked(loc)
		hc.mu.Unlock()
		return
	}
	hc.mu.Unlock()

	if !hc.tryCallHistoryState("replaceState", hist, loc, idx) {
		hc.mu.Lock()
		// Degrade gracefully to in-memory history on SecurityError (e.g. srcdoc
		// iframes) or Safari's pushState/replaceState rate limits.
		hc.historyObj = js.Undefined()
		hc.replaceMemoryEntryLocked(loc)
		hc.mu.Unlock()
	}
}

// recordQueryOnly records a same-route navigation whose path did not change.
// A hash-only navigation scrolls to its fragment as commit does, so a click on
// a link to the current hash scrolls again. Without a fragment to go to it stays
// where it is, unless WithScroll(true) asks for the top. History (popstate)
// navigation does not scroll, because the browser restores the position itself.
func (hc *historyController) recordQueryOnly(loc Location, cfg navConfig) {
	if !hc.recordQueryOnlyState(loc, cfg) {
		return
	}
	toTop := cfg.hasScroll && cfg.scroll
	if cfg.fromHistory || (loc.Hash == "" && !toTop) || (cfg.hasScroll && !cfg.scroll) {
		return
	}
	hc.mu.Lock()
	win := hc.window
	hc.mu.Unlock()
	// A partial host may lack window; calling a method on undefined panics.
	if win.IsUndefined() || win.IsNull() {
		return
	}
	if !scrollToFragment(win, loc.Hash) && toTop && win.Get("scrollTo").Type() == js.TypeFunction {
		win.Call("scrollTo", 0, 0)
	}
}

// recordQueryOnlyState writes the new location to history. It reports false
// when the controller is disposed and nothing was recorded.
func (hc *historyController) recordQueryOnlyState(loc Location, cfg navConfig) bool {
	hc.mu.Lock()
	if hc.disposed {
		hc.mu.Unlock()
		return false
	}
	hc.hasLastPopURL = false
	hc.lastPopURL = ""
	if cfg.fromHistory {
		hc.idx = cfg.historyIdx
		hc.mu.Unlock()
		return true
	}
	if cfg.replace {
		idx := hc.idx
		hc.mu.Unlock()
		hc.replaceBrowserState(loc, idx)
		return true
	}
	hc.saveCurrentScrollLocked()
	if hc.historyObj.IsUndefined() || hc.historyObj.IsNull() {
		hc.pushMemoryEntryLocked(loc)
		hc.mu.Unlock()
		return true
	}
	hc.idx = hc.nextIdx
	hc.nextIdx++
	idx := hc.idx
	hc.mu.Unlock()
	hc.pushBrowserState(loc, idx)
	return true
}

func (hc *historyController) commit(loc Location, res *MatchResult, node h.Node, cfg navConfig) {
	hc.mu.Lock()
	if hc.disposed {
		hc.mu.Unlock()
		return
	}
	hc.hasLastPopURL = false
	hc.lastPopURL = ""
	if cfg.fromHistory {
		hc.idx = cfg.historyIdx
	} else {
		if !cfg.scrollSaved {
			hc.saveCurrentScrollLocked()
		}
		if cfg.replace {
			idx := hc.idx
			hc.mu.Unlock()
			hc.replaceBrowserState(loc, idx)
			hc.mu.Lock()
		} else if hc.historyObj.IsUndefined() || hc.historyObj.IsNull() {
			hc.pushMemoryEntryLocked(loc)
		} else {
			hc.idx = hc.nextIdx
			hc.nextIdx++
			idx := hc.idx
			hc.mu.Unlock()
			hc.pushBrowserState(loc, idx)
			hc.mu.Lock()
		}
	}
	cb := hc.onCommit
	var scrollTarget scrollPos
	var hasSaved bool
	if cfg.fromHistory {
		scrollTarget, hasSaved = hc.scrolls[cfg.historyIdx]
	}
	win := hc.window
	hc.mu.Unlock()

	if cb != nil && res != nil && node != nil {
		cb(res, node)
	} else if node == nil && res != nil && res.KeepAlive {
		if hc.rc != nil {
			hc.rc.runReuseFocus()
		}
	}

	// A partial host may lack scrollTo; calling a non-function panics.
	if !win.IsUndefined() && !win.IsNull() && win.Get("scrollTo").Type() == js.TypeFunction {
		if cfg.fromHistory && hasSaved {
			win.Call("scrollTo", scrollTarget.x, scrollTarget.y)
		} else if !cfg.hasScroll || cfg.scroll {
			if !scrollToFragment(win, loc.Hash) {
				win.Call("scrollTo", 0, 0)
			}
		}
	}
}

// scrollToFragment scrolls the element whose id is hash into view and reports
// whether it did. Browsers honour a #fragment only on a full load, so a
// client-side navigation must do it after commit. Partial hosts may lack
// getElementById or scrollIntoView, so both are checked before calling.
func scrollToFragment(win js.Value, hash string) bool {
	if hash == "" {
		return false
	}
	doc := win.Get("document")
	if doc.Type() != js.TypeObject || doc.Get("getElementById").Type() != js.TypeFunction {
		return false
	}
	el := doc.Call("getElementById", hash)
	if el.Type() != js.TypeObject || el.Get("scrollIntoView").Type() != js.TypeFunction {
		return false
	}
	el.Call("scrollIntoView")
	return true
}

func (hc *historyController) revertTo(loc Location) {
	hc.mu.Lock()
	idx := hc.idx
	disposed := hc.disposed
	hc.mu.Unlock()
	if !disposed {
		hc.replaceBrowserState(loc, idx)
	}
}

func (hc *historyController) replaceExternal(target string) {
	if hc.window.IsUndefined() || hc.window.IsNull() {
		return
	}
	hc.window.Get("location").Call("replace", target)
}

func dispatchNav(fn func()) {
	go fn()
}
