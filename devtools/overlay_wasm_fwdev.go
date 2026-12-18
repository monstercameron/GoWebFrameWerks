//go:build js && wasm && fwdev

package devtools

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	overlayRefreshInterval = 1000 * time.Millisecond
	overlayMaxValueLen     = 96
)

var (
	overlayMu     sync.Mutex
	activeOverlay *devOverlay
	sessionHotkey bool
)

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
	activeTab string // "inspector", "profiler", "scale", "lifetimes", or "stores"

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
	tabInspB       js.Value
	tabProfB       js.Value
	tabScaleB      js.Value
	tabLifeB       js.Value
	tabStoreB      js.Value
	listeners      []domListener
	storeListeners []domListener
}

// MountOverlay mounts the CSP-safe, collapsible in-page DevTools Signal/Owner/Profiler
// floating panel on document.body (or documentElement) in js/wasm -tags fwdev builds.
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
		activeTab: "inspector",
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

func (s *wasmSession) installOverlayBridge(sessionCtx context.Context) {
	overlayMu.Lock()
	sessionHotkey = true
	overlayMu.Unlock()

	setOverlayToggleHook(func(enabled bool) {
		if s.isClosed() {
			return
		}
		if enabled {
			overlayMu.Lock()
			ov := activeOverlay
			overlayMu.Unlock()
			if ov == nil || ov.isClosed() {
				MountOverlay(sessionCtx)
				s.mu.Lock()
				s.overlayOwned = true
				s.mu.Unlock()
			} else {
				ov.setVisible(true)
			}
			return
		}
		overlayMu.Lock()
		ov := activeOverlay
		overlayMu.Unlock()
		if ov != nil {
			ov.setVisible(false)
		}
	})

	if isJSObject(s.win) && s.win.Get("addEventListener").Type() == js.TypeFunction {
		hotkeyFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if s.isClosed() || len(args) == 0 {
				return nil
			}
			if isOverlayShortcut(args[0]) {
				safeCall(args[0], "preventDefault")
				shown := toggleOverlayForSession(sessionCtx)
				s.mu.Lock()
				if shown {
					s.overlayOwned = true
				}
				s.mu.Unlock()
			}
			return nil
		})
		s.mu.Lock()
		s.hotkeyFn = hotkeyFn
		s.hasHotkey = true
		s.mu.Unlock()
		safeCall(s.win, "addEventListener", "keydown", hotkeyFn)
	}

	if OverlayEnabled() {
		MountOverlay(sessionCtx)
		s.mu.Lock()
		s.overlayOwned = true
		s.mu.Unlock()
	}
}

func (s *wasmSession) cleanupOverlayBridge() {
	s.mu.Lock()
	hasHK := s.hasHotkey
	hkFn := s.hotkeyFn
	s.hasHotkey = false
	s.hotkeyFn = js.Func{}
	win := s.win
	owned := s.overlayOwned
	s.overlayOwned = false
	s.mu.Unlock()

	if hasHK {
		safeCall(win, "removeEventListener", "keydown", hkFn)
		hkFn.Release()
	}

	overlayMu.Lock()
	sessionHotkey = false
	overlayMu.Unlock()

	if owned {
		unmountActiveOverlay()
	}
}

func isOverlayShortcut(ev js.Value) bool {
	if !isJSObject(ev) {
		return false
	}
	if !ev.Get("ctrlKey").Truthy() || !ev.Get("shiftKey").Truthy() {
		return false
	}
	k := jsStr(ev.Get("key"))
	return k == "D" || k == "d"
}

func (ov *devOverlay) isClosed() bool {
	ov.mu.Lock()
	c := ov.closed
	ov.mu.Unlock()
	return c
}

func (ov *devOverlay) addListener(target js.Value, event string, handler func(this js.Value, args []js.Value) any) {
	if !isJSObject(target) || target.Get("addEventListener").Type() != js.TypeFunction {
		return
	}
	fn := js.FuncOf(handler)
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		fn.Release()
		return
	}
	ov.listeners = append(ov.listeners, domListener{
		target: target,
		event:  event,
		fn:     fn,
	})
	ov.mu.Unlock()
	safeCall(target, "addEventListener", event, fn)
}

func (ov *devOverlay) addStoreListener(target js.Value, event string, handler func(this js.Value, args []js.Value) any) {
	if !isJSObject(target) || target.Get("addEventListener").Type() != js.TypeFunction {
		return
	}
	fn := js.FuncOf(handler)
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		fn.Release()
		return
	}
	ov.storeListeners = append(ov.storeListeners, domListener{
		target: target,
		event:  event,
		fn:     fn,
	})
	ov.mu.Unlock()
	safeCall(target, "addEventListener", event, fn)
}

func (ov *devOverlay) clearStoreListeners() {
	ov.mu.Lock()
	listeners := ov.storeListeners
	ov.storeListeners = nil
	ov.mu.Unlock()
	for _, l := range listeners {
		safeCall(l.target, "removeEventListener", l.event, l.fn)
		l.fn.Release()
	}
}

func (ov *devOverlay) buildDOM(host js.Value, attachHotkey bool) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()

	doc := ov.doc
	root := doc.Call("createElement", "div")
	root.Call("setAttribute", "data-fw-devtools-overlay", "true")
	root.Call("setAttribute", "data-fw-devtools-panel", "true")
	root.Call("setAttribute", "role", "region")
	root.Call("setAttribute", "aria-label", "GoWebFrameWerks DevTools")
	setStyles(root, [][2]string{
		{"position", "fixed"},
		{"bottom", "12px"},
		{"right", "12px"},
		{"z-index", "2147483647"},
		{"width", "400px"},
		{"max-width", "calc(100vw - 24px)"},
		{"max-height", "72vh"},
		{"display", "flex"},
		{"flex-direction", "column"},
		{"background", "rgba(15, 23, 42, 0.96)"},
		{"color", "#e2e8f0"},
		{"border", "1px solid #334155"},
		{"border-radius", "10px"},
		{"box-shadow", "0 12px 32px rgba(2, 6, 23, 0.55)"},
		{"font-family", "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace"},
		{"font-size", "12px"},
		{"line-height", "1.4"},
		{"overflow", "hidden"},
		{"box-sizing", "border-box"},
	})

	// Header
	header := doc.Call("createElement", "div")
	setStyles(header, [][2]string{
		{"display", "flex"},
		{"align-items", "center"},
		{"justify-content", "space-between"},
		{"gap", "8px"},
		{"padding", "8px 10px"},
		{"background", "#0f172a"},
		{"border-bottom", "1px solid #1e293b"},
		{"user-select", "none"},
	})

	titleWrap := doc.Call("createElement", "div")
	setStyles(titleWrap, [][2]string{
		{"display", "flex"},
		{"align-items", "center"},
		{"gap", "6px"},
		{"min-width", "0"},
	})

	title := doc.Call("createElement", "strong")
	title.Set("textContent", "FW DevTools")
	setStyles(title, [][2]string{
		{"color", "#38bdf8"},
		{"font-size", "12px"},
		{"font-weight", "700"},
	})

	badge := doc.Call("createElement", "span")
	badge.Call("setAttribute", "data-fw-devtools-summary", "true")
	setStyles(badge, [][2]string{
		{"color", "#94a3b8"},
		{"font-size", "11px"},
		{"white-space", "nowrap"},
	})
	titleWrap.Call("appendChild", title)
	titleWrap.Call("appendChild", badge)

	headerBtns := doc.Call("createElement", "div")
	setStyles(headerBtns, [][2]string{
		{"display", "flex"},
		{"align-items", "center"},
		{"gap", "4px"},
	})

	collapseBtn := createOverlayButton(doc, "−", "Collapse or expand DevTools")
	closeBtn := createOverlayButton(doc, "×", "Hide DevTools (Ctrl+Shift+D to reopen)")
	headerBtns.Call("appendChild", collapseBtn)
	headerBtns.Call("appendChild", closeBtn)

	header.Call("appendChild", titleWrap)
	header.Call("appendChild", headerBtns)
	root.Call("appendChild", header)

	// Collapsible body container
	body := doc.Call("createElement", "div")
	setStyles(body, [][2]string{
		{"display", "flex"},
		{"flex-direction", "column"},
		{"min-height", "0"},
		{"flex", "1"},
	})

	// Tab strip
	tabs := doc.Call("createElement", "div")
	setStyles(tabs, [][2]string{
		{"display", "flex"},
		{"flex-wrap", "wrap"},
		{"gap", "4px"},
		{"padding", "6px 10px"},
		{"background", "#111c33"},
		{"border-bottom", "1px solid #1e293b"},
	})
	tabInsp := createOverlayTabButton(doc, "Inspector")
	tabProf := createOverlayTabButton(doc, "Profiler")
	tabScale := createOverlayTabButton(doc, "Scale")
	tabLife := createOverlayTabButton(doc, "Lifetimes")
	tabStore := createOverlayTabButton(doc, "Stores")
	tabs.Call("appendChild", tabInsp)
	tabs.Call("appendChild", tabProf)
	tabs.Call("appendChild", tabScale)
	tabs.Call("appendChild", tabLife)
	tabs.Call("appendChild", tabStore)
	body.Call("appendChild", tabs)

	// Scrollable content area
	content := doc.Call("createElement", "div")
	setStyles(content, [][2]string{
		{"padding", "8px 10px"},
		{"overflow-y", "auto"},
		{"max-height", "44vh"},
		{"display", "flex"},
		{"flex-direction", "column"},
		{"gap", "8px"},
	})
	body.Call("appendChild", content)

	// Footer actions
	footer := doc.Call("createElement", "div")
	setStyles(footer, [][2]string{
		{"display", "flex"},
		{"align-items", "center"},
		{"justify-content", "space-between"},
		{"gap", "6px"},
		{"padding", "6px 10px"},
		{"background", "#0f172a"},
		{"border-top", "1px solid #1e293b"},
	})

	actionBtns := doc.Call("createElement", "div")
	setStyles(actionBtns, [][2]string{
		{"display", "flex"},
		{"gap", "4px"},
	})
	refreshBtn := createOverlayButton(doc, "Refresh", "Refresh DevTools metrics")
	resetBtn := createOverlayButton(doc, "Reset Stats", "Reset profiler and causal stats")
	closeFooterBtn := createOverlayButton(doc, "Close", "Close DevTools overlay")
	actionBtns.Call("appendChild", refreshBtn)
	actionBtns.Call("appendChild", resetBtn)
	actionBtns.Call("appendChild", closeFooterBtn)

	hotkeyHint := doc.Call("createElement", "span")
	hotkeyHint.Set("textContent", "Ctrl+Shift+D")
	setStyles(hotkeyHint, [][2]string{
		{"color", "#64748b"},
		{"font-size", "10px"},
	})

	footer.Call("appendChild", actionBtns)
	footer.Call("appendChild", hotkeyHint)
	body.Call("appendChild", footer)
	root.Call("appendChild", body)

	ov.rootEl = root
	ov.badgeEl = badge
	ov.bodyEl = body
	ov.contentEl = content
	ov.collapseB = collapseBtn
	ov.tabInspB = tabInsp
	ov.tabProfB = tabProf
	ov.tabScaleB = tabScale
	ov.tabLifeB = tabLife
	ov.tabStoreB = tabStore

	ov.addListener(collapseBtn, "click", func(_ js.Value, _ []js.Value) any {
		ov.toggleCollapsed()
		return nil
	})
	ov.addListener(closeBtn, "click", func(_ js.Value, _ []js.Value) any {
		ov.setVisible(false)
		return nil
	})
	ov.addListener(closeFooterBtn, "click", func(_ js.Value, _ []js.Value) any {
		ov.setVisible(false)
		return nil
	})
	ov.addListener(tabInsp, "click", func(_ js.Value, _ []js.Value) any {
		ov.setTab("inspector")
		return nil
	})
	ov.addListener(tabProf, "click", func(_ js.Value, _ []js.Value) any {
		ov.setTab("profiler")
		return nil
	})
	ov.addListener(tabScale, "click", func(_ js.Value, _ []js.Value) any {
		ov.setTab("scale")
		return nil
	})
	ov.addListener(tabLife, "click", func(_ js.Value, _ []js.Value) any {
		ov.setTab("lifetimes")
		return nil
	})
	ov.addListener(tabStore, "click", func(_ js.Value, _ []js.Value) any {
		ov.setTab("stores")
		return nil
	})
	ov.addListener(refreshBtn, "click", func(_ js.Value, _ []js.Value) any {
		ov.render()
		return nil
	})
	ov.addListener(resetBtn, "click", func(_ js.Value, _ []js.Value) any {
		ResetProfiler()
		ResetScaleProfile()
		ov.render()
		return nil
	})

	if attachHotkey {
		ov.addListener(ov.win, "keydown", func(_ js.Value, args []js.Value) any {
			if len(args) > 0 && isOverlayShortcut(args[0]) {
				safeCall(args[0], "preventDefault")
				ov.toggleVisible()
			}
			return nil
		})
	}

	host.Call("appendChild", root)
	return true
}

func (ov *devOverlay) toggleVisible() bool {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return false
	}
	ov.visible = !ov.visible
	vis := ov.visible
	root := ov.rootEl
	ov.mu.Unlock()

	if vis {
		setStyleProp(root, "display", "flex")
		ov.render()
	} else {
		setStyleProp(root, "display", "none")
	}
	return vis
}

func (ov *devOverlay) setVisible(vis bool) {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return
	}
	ov.visible = vis
	root := ov.rootEl
	ov.mu.Unlock()

	if vis {
		setStyleProp(root, "display", "flex")
		ov.render()
	} else {
		setStyleProp(root, "display", "none")
	}
}

func (ov *devOverlay) toggleCollapsed() {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return
	}
	ov.collapsed = !ov.collapsed
	collapsed := ov.collapsed
	body := ov.bodyEl
	btn := ov.collapseB
	ov.mu.Unlock()

	if collapsed {
		setStyleProp(body, "display", "none")
		btn.Set("textContent", "+")
	} else {
		setStyleProp(body, "display", "flex")
		btn.Set("textContent", "−")
		ov.render()
	}
}

func (ov *devOverlay) setTab(tab string) {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return
	}
	ov.activeTab = tab
	ov.collapsed = false
	body := ov.bodyEl
	btn := ov.collapseB
	ov.mu.Unlock()

	setStyleProp(body, "display", "flex")
	btn.Set("textContent", "−")
	ov.render()
}

func (ov *devOverlay) runLoop(ctx context.Context) {
	ticker := time.NewTicker(overlayRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			ov.cleanup()
			return
		case <-ticker.C:
			ov.mu.Lock()
			shouldRender := !ov.closed && ov.visible && !ov.collapsed
			ov.mu.Unlock()
			if shouldRender {
				ov.render()
			}
		}
	}
}

func (ov *devOverlay) render() {
	defer func() { _ = recover() }()

	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return
	}
	tab := ov.activeTab
	doc := ov.doc
	badge := ov.badgeEl
	content := ov.contentEl
	tabInsp := ov.tabInspB
	tabProf := ov.tabProfB
	tabScale := ov.tabScaleB
	tabLife := ov.tabLifeB
	tabStore := ov.tabStoreB
	ov.mu.Unlock()

	sigs := Signals()
	stats := ProfilerSnapshot()
	mem := Memory()

	badge.Set("textContent", "Sigs: "+strconv.Itoa(len(sigs))+" · Owners: "+strconv.Itoa(stats.ActiveOwners))

	applyTabStyle(tabInsp, tab == "inspector")
	applyTabStyle(tabProf, tab == "profiler")
	applyTabStyle(tabScale, tab == "scale")
	applyTabStyle(tabLife, tab == "lifetimes")
	applyTabStyle(tabStore, tab == "stores")

	ov.clearStoreListeners()
	clearChildren(content)
	if tab == "profiler" {
		ov.renderProfilerTab(doc, content, stats)
		return
	}
	if tab == "scale" {
		ov.renderScaleTab(doc, content, ScaleProfile())
		return
	}
	if tab == "lifetimes" {
		ov.renderLifetimesTab(doc, content, OwnerLifetimes())
		return
	}
	if tab == "stores" {
		ov.renderStoresTab(doc, content, StoreTimelines())
		return
	}
	ov.renderInspectorTab(doc, content, sigs, stats, mem)
}

func (ov *devOverlay) renderInspectorTab(doc, content js.Value, sigs []SignalSnapshot, stats ProfilerStats, mem MemoryStats) {
	grid := createMetricGrid(doc)
	grid.Call("appendChild", createMetricCard(doc, "Signals", strconv.Itoa(len(sigs)), "#38bdf8"))
	grid.Call("appendChild", createMetricCard(doc, "rx.Owners", strconv.Itoa(stats.ActiveOwners), "#f59e0b"))
	grid.Call("appendChild", createMetricCard(doc, "Heap", formatBytesMB(float64(mem.HeapAllocBytes))+" MB", "#34d399"))
	grid.Call("appendChild", createMetricCard(doc, "GC Runs", "#"+strconv.FormatUint(uint64(mem.NumGC), 10), "#a78bfa"))
	content.Call("appendChild", grid)

	secTitle := createSectionTitle(doc, "Live Signals ("+strconv.Itoa(len(sigs))+")")
	content.Call("appendChild", secTitle)

	if len(sigs) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No dev-keyed signals registered."))
		return
	}

	list := doc.Call("createElement", "div")
	setStyles(list, [][2]string{
		{"display", "flex"},
		{"flex-direction", "column"},
		{"gap", "4px"},
	})
	for _, sig := range sigs {
		row := doc.Call("createElement", "div")
		setStyles(row, [][2]string{
			{"display", "flex"},
			{"justify-content", "space-between"},
			{"align-items", "baseline"},
			{"gap", "8px"},
			{"padding", "4px 6px"},
			{"background", "#1e293b"},
			{"border-radius", "6px"},
		})

		left := doc.Call("createElement", "span")
		keyLabel := sig.Key
		if sig.TypeTag != "" {
			keyLabel += " (" + sig.TypeTag + ")"
		}
		left.Set("textContent", keyLabel)
		setStyles(left, [][2]string{
			{"color", "#c084fc"},
			{"overflow", "hidden"},
			{"text-overflow", "ellipsis"},
			{"white-space", "nowrap"},
		})

		right := doc.Call("createElement", "span")
		right.Set("textContent", formatOverlayValue(sig.Value))
		setStyles(right, [][2]string{
			{"color", "#f8fafc"},
			{"text-align", "right"},
			{"word-break", "break-all"},
		})

		row.Call("appendChild", left)
		row.Call("appendChild", right)
		list.Call("appendChild", row)
	}
	content.Call("appendChild", list)
}

func (ov *devOverlay) renderProfilerTab(doc, content js.Value, stats ProfilerStats) {
	grid := createMetricGrid(doc)
	grid.Call("appendChild", createMetricCard(doc, "Flushes", strconv.FormatUint(stats.FlushCount, 10), "#38bdf8"))
	grid.Call("appendChild", createMetricCard(doc, "Last Flush", strconv.FormatFloat(stats.LastFlushMs, 'f', 2, 64)+" ms", "#34d399"))
	grid.Call("appendChild", createMetricCard(doc, "Max Flush", strconv.FormatFloat(stats.MaxFlushMs, 'f', 2, 64)+" ms", "#f59e0b"))
	grid.Call("appendChild", createMetricCard(doc, "Effect Runs", strconv.FormatUint(stats.EffectRunCount, 10), "#a78bfa"))
	content.Call("appendChild", grid)

	content.Call("appendChild", createSectionTitle(doc, "Top Hot Signals"))
	if len(stats.TopHotSignals) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No causal signal writes recorded yet."))
	} else {
		list := doc.Call("createElement", "div")
		setStyles(list, [][2]string{
			{"display", "flex"},
			{"flex-direction", "column"},
			{"gap", "4px"},
		})
		for _, hs := range stats.TopHotSignals {
			row := createKeyValueRow(doc, hs.Key, strconv.Itoa(hs.Count)+" writes", "#c084fc", "#38bdf8")
			list.Call("appendChild", row)
		}
		content.Call("appendChild", list)
	}

	content.Call("appendChild", createSectionTitle(doc, "Top Hot Flushes"))
	if len(stats.TopHotFlushes) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No reactive flushes recorded yet."))
	} else {
		list := doc.Call("createElement", "div")
		setStyles(list, [][2]string{
			{"display", "flex"},
			{"flex-direction", "column"},
			{"gap", "4px"},
		})
		for _, hf := range stats.TopHotFlushes {
			lbl := hf.Label
			if hf.Detail != "" {
				lbl += " (" + hf.Detail + ")"
			}
			val := strconv.FormatFloat(hf.DurationMs, 'f', 2, 64) + " ms"
			row := createKeyValueRow(doc, lbl, val, "#e2e8f0", "#f59e0b")
			list.Call("appendChild", row)
		}
		content.Call("appendChild", list)
	}
}

func (ov *devOverlay) renderScaleTab(doc, content js.Value, sp ScaleProfileReport) {
	const maxOverlayScaleRows = 10

	var totalCopies, totalRows uint64
	for _, lc := range sp.ListCopies {
		totalCopies += lc.Copies
		totalRows += lc.TotalRows
	}
	var maxRecompMs float64
	if len(sp.Recomputes) > 0 {
		maxRecompMs = sp.Recomputes[0].MaxMs
	}

	grid := createMetricGrid(doc)
	grid.Call("appendChild", createMetricCard(doc, "List Copies", strconv.FormatUint(totalCopies, 10), "#f59e0b"))
	grid.Call("appendChild", createMetricCard(doc, "Copied Rows", strconv.FormatUint(totalRows, 10), "#fb7185"))
	grid.Call("appendChild", createMetricCard(doc, "Slow Comps", strconv.Itoa(len(sp.Recomputes)), "#38bdf8"))
	grid.Call("appendChild", createMetricCard(doc, "Max Recomp", strconv.FormatFloat(maxRecompMs, 'f', 2, 64)+" ms", "#a78bfa"))
	content.Call("appendChild", grid)

	content.Call("appendChild", createSectionTitle(doc, "Top Slow Recomputes"))
	if len(sp.Recomputes) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No slow recomputes (>= 0.5 ms) recorded yet."))
	} else {
		list := doc.Call("createElement", "div")
		setStyles(list, [][2]string{
			{"display", "flex"},
			{"flex-direction", "column"},
			{"gap", "4px"},
		})
		limit := len(sp.Recomputes)
		if limit > maxOverlayScaleRows {
			limit = maxOverlayScaleRows
		}
		for _, rc := range sp.Recomputes[:limit] {
			val := strconv.FormatFloat(rc.MaxMs, 'f', 2, 64) + " ms · " + strconv.FormatUint(rc.Runs, 10) + " runs"
			row := createKeyValueRow(doc, rc.Name, val, "#e2e8f0", "#f59e0b")
			list.Call("appendChild", row)
		}
		content.Call("appendChild", list)
	}

	content.Call("appendChild", createSectionTitle(doc, "KeyedList.All(t) Copies"))
	hint := doc.Call("createElement", "div")
	hint.Set("textContent", "Tip: use ContentVersion(t) + At(rx.Untracked(), i)")
	setStyles(hint, [][2]string{
		{"color", "#38bdf8"},
		{"background", "#0c1e35"},
		{"border", "1px solid #1e3a5f"},
		{"border-radius", "6px"},
		{"padding", "4px 6px"},
		{"font-size", "10px"},
	})
	content.Call("appendChild", hint)

	if len(sp.ListCopies) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No KeyedList.All(t) full-list copies recorded yet."))
	} else {
		list := doc.Call("createElement", "div")
		setStyles(list, [][2]string{
			{"display", "flex"},
			{"flex-direction", "column"},
			{"gap", "4px"},
		})
		limit := len(sp.ListCopies)
		if limit > maxOverlayScaleRows {
			limit = maxOverlayScaleRows
		}
		for _, lc := range sp.ListCopies[:limit] {
			val := strconv.FormatUint(lc.Copies, 10) + " copies · " + strconv.FormatUint(lc.TotalRows, 10) + " rows"
			row := createKeyValueRow(doc, lc.Key, val, "#c084fc", "#fb7185")
			list.Call("appendChild", row)
		}
		content.Call("appendChild", list)
	}
}

func (ov *devOverlay) renderLifetimesTab(doc, content js.Value, lifetimes []OwnerLifetimeSnapshot) {
	totalCleanups := 0
	suspectCount := 0
	for _, lt := range lifetimes {
		totalCleanups += lt.CleanupCount
		if lt.LeakSuspect {
			suspectCount++
		}
	}

	suspectAccent := "#34d399"
	if suspectCount > 0 {
		suspectAccent = "#fb7185"
	}

	// Summary bar: live owners, active cleanups, leak suspects.
	summary := doc.Call("createElement", "div")
	setStyles(summary, [][2]string{
		{"display", "grid"},
		{"grid-template-columns", "repeat(3, minmax(0, 1fr))"},
		{"gap", "6px"},
	})
	summary.Call("appendChild", createMetricCard(doc, "Live Owners", strconv.Itoa(len(lifetimes)), "#38bdf8"))
	summary.Call("appendChild", createMetricCard(doc, "Cleanups", strconv.Itoa(totalCleanups), "#f59e0b"))
	summary.Call("appendChild", createMetricCard(doc, "Leak Suspects", strconv.Itoa(suspectCount), suspectAccent))
	content.Call("appendChild", summary)

	content.Call("appendChild", createSectionTitle(doc, "Active Owner Lifetimes"))
	if len(lifetimes) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No live owners tracked yet."))
		return
	}

	tableWrap := doc.Call("createElement", "div")
	setStyles(tableWrap, [][2]string{
		{"overflow-x", "auto"},
		{"border", "1px solid #334155"},
		{"border-radius", "6px"},
		{"background", "#0f172a"},
	})

	table := doc.Call("createElement", "table")
	setStyles(table, [][2]string{
		{"width", "100%"},
		{"border-collapse", "collapse"},
		{"font-size", "10px"},
		{"text-align", "left"},
	})

	thead := doc.Call("createElement", "thead")
	headRow := doc.Call("createElement", "tr")
	setStyles(headRow, [][2]string{
		{"background", "#1e293b"},
		{"border-bottom", "1px solid #334155"},
	})
	headers := []string{"ID", "Label", "Age", "Cleanups", "Sites"}
	for _, h := range headers {
		th := doc.Call("createElement", "th")
		th.Set("textContent", h)
		setStyles(th, [][2]string{
			{"padding", "4px 6px"},
			{"color", "#94a3b8"},
			{"font-weight", "600"},
			{"white-space", "nowrap"},
		})
		headRow.Call("appendChild", th)
	}
	thead.Call("appendChild", headRow)
	table.Call("appendChild", thead)

	tbody := doc.Call("createElement", "tbody")
	const maxOverlayLifetimeRows = 50
	limit := len(lifetimes)
	if limit > maxOverlayLifetimeRows {
		limit = maxOverlayLifetimeRows
	}
	for _, lt := range lifetimes[:limit] {
		tr := doc.Call("createElement", "tr")
		rowStyles := [][2]string{
			{"border-bottom", "1px solid #1e293b"},
		}
		if lt.LeakSuspect {
			rowStyles = append(rowStyles,
				[2]string{"background", "rgba(127, 29, 29, 0.35)"},
				[2]string{"border-left", "3px solid #fb7185"},
			)
		}
		setStyles(tr, rowStyles)

		idText := "#" + strconv.FormatUint(lt.OwnerID, 10)
		labelText := lt.Label
		if labelText == "" {
			labelText = "(unnamed)"
		}
		if lt.LeakSuspect {
			labelText = "! " + labelText
		}
		ageText := formatAgeMS(lt.AgeMS)
		cleanupText := strconv.Itoa(lt.CleanupCount)
		if lt.ChildCount > 0 {
			cleanupText += " (" + strconv.Itoa(lt.ChildCount) + "ch)"
		}
		sitesText := "-"
		if len(lt.CleanupLabels) > 0 {
			s := ""
			for i, lbl := range lt.CleanupLabels {
				if i > 0 {
					s += ", "
				}
				s += lbl
			}
			if len(s) > 48 {
				s = s[:45] + "..."
			}
			sitesText = s
		}

		labelColor := "#e2e8f0"
		cleanupColor := "#38bdf8"
		if lt.LeakSuspect {
			labelColor = "#fecaca"
			cleanupColor = "#fb7185"
		}

		appendTableCell(doc, tr, idText, "#94a3b8", true)
		appendTableCell(doc, tr, labelText, labelColor, false)
		appendTableCell(doc, tr, ageText, "#94a3b8", true)
		appendTableCell(doc, tr, cleanupText, cleanupColor, true)
		appendTableCell(doc, tr, sitesText, "#cbd5e1", false)

		tbody.Call("appendChild", tr)
	}
	table.Call("appendChild", tbody)
	tableWrap.Call("appendChild", table)
	content.Call("appendChild", tableWrap)

	if len(lifetimes) > limit {
		note := "Showing top " + strconv.Itoa(limit) + " of " + strconv.Itoa(len(lifetimes)) + " live owners."
		content.Call("appendChild", createEmptyNote(doc, note))
	}
}

func (ov *devOverlay) renderStoresTab(doc, content js.Value, stores []StoreSnapshot) {
	const maxOverlayStoreEntries = 40

	totalMutations := 0
	for _, st := range stores {
		totalMutations += st.Total
	}

	grid := createMetricGrid(doc)
	grid.Call("appendChild", createMetricCard(doc, "Named Stores", strconv.Itoa(len(stores)), "#38bdf8"))
	grid.Call("appendChild", createMetricCard(doc, "Mutations", strconv.Itoa(totalMutations), "#34d399"))
	content.Call("appendChild", grid)

	if len(stores) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No named stores registered. Call store.SetDebugName(ctx, \"name\")."))
		return
	}

	for _, st := range stores {
		header := doc.Call("createElement", "div")
		setStyles(header, [][2]string{
			{"display", "flex"},
			{"justify-content", "space-between"},
			{"align-items", "center"},
			{"gap", "8px"},
			{"margin-top", "4px"},
		})

		nameEl := createSectionTitle(doc, st.Name)
		metaEl := doc.Call("createElement", "span")
		metaEl.Set("textContent", "#"+strconv.Itoa(st.Current)+" / "+strconv.Itoa(st.Total)+" total")
		setStyles(metaEl, [][2]string{
			{"color", "#64748b"},
			{"font-size", "10px"},
			{"white-space", "nowrap"},
		})
		header.Call("appendChild", nameEl)
		header.Call("appendChild", metaEl)
		content.Call("appendChild", header)

		list := doc.Call("createElement", "div")
		setStyles(list, [][2]string{
			{"display", "flex"},
			{"flex-direction", "column"},
			{"gap", "4px"},
		})

		shown := 0
		for i := len(st.Entries) - 1; i >= 0 && shown < maxOverlayStoreEntries; i-- {
			entry := st.Entries[i]
			shown++

			row := doc.Call("createElement", "div")
			rowStyles := [][2]string{
				{"display", "flex"},
				{"justify-content", "space-between"},
				{"align-items", "center"},
				{"gap", "6px"},
				{"padding", "4px 6px"},
				{"background", "#1e293b"},
				{"border-radius", "6px"},
				{"border", "1px solid transparent"},
			}
			if entry.Current {
				rowStyles = append(rowStyles,
					[2]string{"background", "#0c2d48"},
					[2]string{"border-color", "#0ea5e9"},
				)
			}
			setStyles(row, rowStyles)

			left := doc.Call("createElement", "div")
			setStyles(left, [][2]string{
				{"display", "flex"},
				{"flex-direction", "column"},
				{"min-width", "0"},
				{"flex", "1"},
			})

			topLine := doc.Call("createElement", "span")
			topLine.Set("textContent", "#"+strconv.Itoa(entry.Index)+" "+entry.Action)
			topColor := "#e2e8f0"
			if entry.Current {
				topColor = "#38bdf8"
			}
			setStyles(topLine, [][2]string{
				{"color", topColor},
				{"font-size", "11px"},
				{"font-weight", "600"},
				{"white-space", "nowrap"},
				{"overflow", "hidden"},
				{"text-overflow", "ellipsis"},
			})
			left.Call("appendChild", topLine)

			if entry.Summary != "" {
				sumEl := doc.Call("createElement", "span")
				sumText := entry.Summary
				if len(sumText) > overlayMaxValueLen {
					sumText = sumText[:overlayMaxValueLen-3] + "..."
				}
				sumEl.Set("textContent", sumText)
				setStyles(sumEl, [][2]string{
					{"color", "#94a3b8"},
					{"font-size", "10px"},
					{"word-break", "break-word"},
				})
				left.Call("appendChild", sumEl)
			}

			row.Call("appendChild", left)

			if entry.Current {
				curBadge := doc.Call("createElement", "span")
				curBadge.Set("textContent", "current")
				setStyles(curBadge, [][2]string{
					{"color", "#38bdf8"},
					{"font-size", "10px"},
					{"font-weight", "700"},
					{"white-space", "nowrap"},
				})
				row.Call("appendChild", curBadge)
			} else {
				btn := createOverlayButton(doc, "Jump", "Time-travel store "+st.Name+" to #"+strconv.Itoa(entry.Index))
				btn.Call("setAttribute", "data-fw-store-name", st.Name)
				btn.Call("setAttribute", "data-fw-store-index", strconv.Itoa(entry.Index))
				storeName := st.Name
				entryIdx := entry.Index
				ov.addStoreListener(btn, "click", func(_ js.Value, _ []js.Value) any {
					if TimeTravelStore(storeName, entryIdx) {
						ov.render()
					}
					return nil
				})
				row.Call("appendChild", btn)
			}

			list.Call("appendChild", row)
		}
		content.Call("appendChild", list)

		if len(st.Entries) > maxOverlayStoreEntries {
			note := "Showing latest " + strconv.Itoa(maxOverlayStoreEntries) + " of " + strconv.Itoa(len(st.Entries)) + " retained entries."
			content.Call("appendChild", createEmptyNote(doc, note))
		}
	}
}

func appendTableCell(doc, tr js.Value, text, color string, nowrap bool) {
	td := doc.Call("createElement", "td")
	td.Set("textContent", text)
	styles := [][2]string{
		{"padding", "3px 6px"},
		{"color", color},
		{"vertical-align", "top"},
	}
	if nowrap {
		styles = append(styles, [2]string{"white-space", "nowrap"})
	} else {
		styles = append(styles, [2]string{"word-break", "break-word"})
	}
	setStyles(td, styles)
	tr.Call("appendChild", td)
}

func formatAgeMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	if ms < 60000 {
		return strconv.FormatFloat(float64(ms)/1000.0, 'f', 1, 64) + "s"
	}
	mins := ms / 60000
	secs := (ms % 60000) / 1000
	return strconv.FormatInt(mins, 10) + "m " + strconv.FormatInt(secs, 10) + "s"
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
		ov.tabInspB = js.Undefined()
		ov.tabProfB = js.Undefined()
		ov.tabScaleB = js.Undefined()
		ov.tabLifeB = js.Undefined()
		ov.tabStoreB = js.Undefined()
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

		removeDOMNode(root)
	})
}

func createOverlayButton(doc js.Value, label, title string) js.Value {
	btn := doc.Call("createElement", "button")
	btn.Call("setAttribute", "type", "button")
	btn.Call("setAttribute", "title", title)
	btn.Set("textContent", label)
	setStyles(btn, [][2]string{
		{"background", "#1e293b"},
		{"color", "#e2e8f0"},
		{"border", "1px solid #334155"},
		{"border-radius", "5px"},
		{"padding", "2px 7px"},
		{"font-family", "inherit"},
		{"font-size", "11px"},
		{"cursor", "pointer"},
	})
	return btn
}

func createOverlayTabButton(doc js.Value, label string) js.Value {
	btn := doc.Call("createElement", "button")
	btn.Call("setAttribute", "type", "button")
	btn.Set("textContent", label)
	setStyles(btn, [][2]string{
		{"border-radius", "5px"},
		{"padding", "3px 8px"},
		{"font-family", "inherit"},
		{"font-size", "11px"},
		{"font-weight", "600"},
		{"cursor", "pointer"},
		{"border", "1px solid #334155"},
	})
	return btn
}

func applyTabStyle(btn js.Value, active bool) {
	if active {
		setStyles(btn, [][2]string{
			{"background", "#0ea5e9"},
			{"color", "#082f49"},
			{"border-color", "#38bdf8"},
		})
		return
	}
	setStyles(btn, [][2]string{
		{"background", "#1e293b"},
		{"color", "#cbd5e1"},
		{"border-color", "#334155"},
	})
}

func createMetricGrid(doc js.Value) js.Value {
	grid := doc.Call("createElement", "div")
	setStyles(grid, [][2]string{
		{"display", "grid"},
		{"grid-template-columns", "repeat(2, minmax(0, 1fr))"},
		{"gap", "6px"},
	})
	return grid
}

func createMetricCard(doc js.Value, label, val, accent string) js.Value {
	card := doc.Call("createElement", "div")
	setStyles(card, [][2]string{
		{"background", "#1e293b"},
		{"border", "1px solid #334155"},
		{"border-radius", "6px"},
		{"padding", "6px 8px"},
		{"display", "flex"},
		{"flex-direction", "column"},
		{"gap", "2px"},
	})
	k := doc.Call("createElement", "span")
	k.Set("textContent", label)
	setStyles(k, [][2]string{
		{"color", "#94a3b8"},
		{"font-size", "10px"},
	})
	v := doc.Call("createElement", "strong")
	v.Set("textContent", val)
	setStyles(v, [][2]string{
		{"color", accent},
		{"font-size", "13px"},
		{"font-weight", "700"},
	})
	card.Call("appendChild", k)
	card.Call("appendChild", v)
	return card
}

func createSectionTitle(doc js.Value, text string) js.Value {
	el := doc.Call("createElement", "div")
	el.Set("textContent", text)
	setStyles(el, [][2]string{
		{"color", "#94a3b8"},
		{"font-size", "10px"},
		{"font-weight", "700"},
		{"text-transform", "uppercase"},
		{"letter-spacing", "0.05em"},
	})
	return el
}

func createEmptyNote(doc js.Value, text string) js.Value {
	el := doc.Call("createElement", "div")
	el.Set("textContent", text)
	setStyles(el, [][2]string{
		{"color", "#64748b"},
		{"font-size", "11px"},
		{"padding", "4px 2px"},
	})
	return el
}

func createKeyValueRow(doc js.Value, leftText, rightText, leftColor, rightColor string) js.Value {
	row := doc.Call("createElement", "div")
	setStyles(row, [][2]string{
		{"display", "flex"},
		{"justify-content", "space-between"},
		{"align-items", "baseline"},
		{"gap", "8px"},
		{"padding", "4px 6px"},
		{"background", "#1e293b"},
		{"border-radius", "6px"},
	})
	left := doc.Call("createElement", "span")
	left.Set("textContent", leftText)
	setStyles(left, [][2]string{
		{"color", leftColor},
		{"overflow", "hidden"},
		{"text-overflow", "ellipsis"},
		{"white-space", "nowrap"},
	})
	right := doc.Call("createElement", "span")
	right.Set("textContent", rightText)
	setStyles(right, [][2]string{
		{"color", rightColor},
		{"white-space", "nowrap"},
	})
	row.Call("appendChild", left)
	row.Call("appendChild", right)
	return row
}

func setStyleProp(el js.Value, prop, val string) {
	if !isJSObject(el) {
		return
	}
	style := el.Get("style")
	if !isJSObject(style) || style.Get("setProperty").Type() != js.TypeFunction {
		return
	}
	style.Call("setProperty", prop, val)
}

func setStyles(el js.Value, props [][2]string) {
	if !isJSObject(el) {
		return
	}
	style := el.Get("style")
	if !isJSObject(style) || style.Get("setProperty").Type() != js.TypeFunction {
		return
	}
	for _, p := range props {
		style.Call("setProperty", p[0], p[1])
	}
}

func clearChildren(el js.Value) {
	if !isJSObject(el) {
		return
	}
	for {
		child := el.Get("firstChild")
		if child.IsNull() || child.IsUndefined() {
			return
		}
		el.Call("removeChild", child)
	}
}

func formatOverlayValue(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		s = "nil"
	case string:
		s = strconv.Quote(x)
	case bool:
		s = strconv.FormatBool(x)
	case int:
		s = strconv.Itoa(x)
	case int8:
		s = strconv.FormatInt(int64(x), 10)
	case int16:
		s = strconv.FormatInt(int64(x), 10)
	case int32:
		s = strconv.FormatInt(int64(x), 10)
	case int64:
		s = strconv.FormatInt(x, 10)
	case uint:
		s = strconv.FormatUint(uint64(x), 10)
	case uint8:
		s = strconv.FormatUint(uint64(x), 10)
	case uint16:
		s = strconv.FormatUint(uint64(x), 10)
	case uint32:
		s = strconv.FormatUint(uint64(x), 10)
	case uint64:
		s = strconv.FormatUint(x, 10)
	case float32:
		s = strconv.FormatFloat(float64(x), 'g', 6, 32)
	case float64:
		s = strconv.FormatFloat(x, 'g', 6, 64)
	default:
		if b, err := json.Marshal(v); err == nil {
			s = string(b)
		} else {
			s = "<value>"
		}
	}
	if len(s) > overlayMaxValueLen {
		return s[:overlayMaxValueLen-3] + "..."
	}
	return s
}
