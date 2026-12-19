//go:build js && wasm && fwdev

package devtools

import (
	"strconv"
	"syscall/js"
)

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
