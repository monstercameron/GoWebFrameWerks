//go:build js && wasm && fwdev

package devtools

import (
	"syscall/js"
)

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
