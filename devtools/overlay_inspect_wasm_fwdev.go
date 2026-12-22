//go:build js && wasm && fwdev

package devtools

import (
	"encoding/json"
	"math"
	"net/url"
	"strconv"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// The Signals, Tree and Why tabs. Rows carry data attributes, and one set of listeners on
// the content area handles them all, so a render creates no js.Func.

const (
	overlaySignalAttr = "data-fw-devtools-signal"
	overlaySaveAttr   = "data-fw-devtools-save"
	overlayOwnerAttr  = "data-fw-devtools-owner"
	overlayMaxTree    = 300
	overlayMaxEditLen = 2048
)

func overlayList(doc js.Value) js.Value {
	list := doc.Call("createElement", "div")
	setStyles(list, [][2]string{{"display", "flex"}, {"flex-direction", "column"}, {"gap", "4px"}})
	return list
}

func (ov *devOverlay) renderSignalsTab(doc, content js.Value, sigs []SignalSnapshot, stats ProfilerStats, mem MemoryStats) {
	grid := createMetricGrid(doc)
	grid.Call("appendChild", createMetricCard(doc, "Signals", strconv.Itoa(len(sigs)), "#38bdf8"))
	grid.Call("appendChild", createMetricCard(doc, "rx.Owners", strconv.Itoa(stats.ActiveOwners), "#f59e0b"))
	grid.Call("appendChild", createMetricCard(doc, "Heap", formatBytesMB(float64(mem.HeapAllocBytes))+" MB", "#34d399"))
	grid.Call("appendChild", createMetricCard(doc, "GC Runs", "#"+strconv.FormatUint(uint64(mem.NumGC), 10), "#a78bfa"))
	content.Call("appendChild", grid)
	content.Call("appendChild", createSectionTitle(doc, "Live Signals ("+strconv.Itoa(len(sigs))+")"))
	if len(sigs) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No signals registered."))
		return
	}

	ov.mu.Lock()
	note := ov.editNote
	ov.mu.Unlock()
	if note != "" {
		el := createEmptyNote(doc, note)
		el.Call("setAttribute", "role", "alert")
		setStyleProp(el, "color", "#fb7185")
		content.Call("appendChild", el)
	}

	list := overlayList(doc)
	for _, sig := range sigs {
		label := sig.Key
		if sig.TypeTag != "" {
			label += " (" + sig.TypeTag + ")"
		}
		row := createKeyValueRow(doc, label, formatOverlayValue(sig.Value), "#c084fc", "#f8fafc")
		list.Call("appendChild", row)
		// Only a named signal can be edited: an automatic name is a source line, which
		// several signals can share.
		if !sig.Auto {
			list.Call("appendChild", ov.signalEditor(doc, sig))
		}
	}
	content.Call("appendChild", list)
}

// signalEditor returns the input and Set button that edit one named signal as JSON.
func (ov *devOverlay) signalEditor(doc js.Value, sig SignalSnapshot) js.Value {
	ov.mu.Lock()
	text, edited := ov.drafts[sig.Key]
	ov.mu.Unlock()
	if !edited {
		if b, err := json.Marshal(sig.Value); err == nil && len(b) <= overlayMaxEditLen {
			text = string(b)
		}
	}
	wrap := doc.Call("createElement", "div")
	setStyles(wrap, [][2]string{{"display", "flex"}, {"gap", "4px"}})
	input := doc.Call("createElement", "input")
	input.Call("setAttribute", "type", "text")
	input.Call("setAttribute", "spellcheck", "false")
	input.Call("setAttribute", "aria-label", "New JSON value for "+sig.Key)
	input.Call("setAttribute", overlaySignalAttr, sig.Key)
	input.Set("value", text)
	setStyles(input, [][2]string{
		{"flex", "1"}, {"min-width", "0"}, {"background", "#0f172a"}, {"color", "#e2e8f0"},
		{"border", "1px solid #334155"}, {"border-radius", "5px"}, {"padding", "2px 6px"},
		{"font-family", "inherit"}, {"font-size", "11px"},
	})
	btn := createOverlayButton(doc, "Set", "Write this JSON value to "+sig.Key)
	btn.Call("setAttribute", overlaySaveAttr, sig.Key)
	wrap.Call("appendChild", input)
	wrap.Call("appendChild", btn)
	return wrap
}

// saveSignal writes text, a JSON value, to the named signal. It takes the path that
// fw_signal_set and the DevTools panel take, so an int signal receives an int.
func (ov *devOverlay) saveSignal(key, text string) {
	note := ""
	if !json.Valid([]byte(text)) {
		note = "Not valid JSON for " + key + ": " + text
	} else if snap, err := json.Marshal(map[string]any{key: map[string]any{"fingerprint": "", "value": json.RawMessage(text)}}); err != nil {
		note = "Not updated: " + err.Error()
	} else if devhook.RestoreSignalsJSON(snap) == 0 {
		note = "Not updated: the value does not fit the type of " + key + ", or the signal is gone."
	}
	ov.mu.Lock()
	ov.editNote = note
	if note == "" {
		delete(ov.drafts, key)
	} else {
		ov.drafts[key] = text
	}
	ov.mu.Unlock()
	ov.render()
}

func (ov *devOverlay) renderTreeTab(doc, content js.Value) {
	nodes := overlayTree(devhook.Components())
	content.Call("appendChild", createSectionTitle(doc, "Components ("+strconv.Itoa(len(nodes))+")"))
	if len(nodes) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No components registered."))
		return
	}
	content.Call("appendChild", createEmptyNote(doc, "Point at a component to outline it. Select it to see why it last updated."))
	ov.mu.Lock()
	selected := ov.selected
	ov.mu.Unlock()
	shown := nodes[:min(len(nodes), overlayMaxTree)]
	list := overlayList(doc)
	for _, n := range shown {
		btn := createOverlayButton(doc, "", "")
		btn.Call("removeAttribute", "title")
		btn.Call("setAttribute", overlayOwnerAttr, strconv.FormatUint(n.OwnerID, 10))
		btn.Call("setAttribute", "aria-pressed", strconv.FormatBool(n.OwnerID == selected))
		setStyles(btn, [][2]string{
			{"text-align", "left"}, {"margin-left", strconv.Itoa(min(n.Depth, 12)*12) + "px"},
			{"display", "flex"}, {"flex-wrap", "wrap"}, {"gap", "6px"},
		})
		if n.OwnerID == selected {
			setStyleProp(btn, "border-color", "#0ea5e9")
		}
		appendSpan(doc, btn, componentLabel(n.ComponentInfo), "#e2e8f0")
		if n.HasKey {
			appendSpan(doc, btn, "key "+n.Key, "#f59e0b")
		}
		if n.File != "" {
			appendSpan(doc, btn, n.File+":"+strconv.Itoa(n.Line), "#94a3b8")
		}
		list.Call("appendChild", btn)
	}
	content.Call("appendChild", list)
	if len(shown) < len(nodes) {
		content.Call("appendChild", createEmptyNote(doc, "Showing "+strconv.Itoa(len(shown))+" of "+strconv.Itoa(len(nodes))+" components."))
	}
}

func (ov *devOverlay) renderWhyTab(doc, content js.Value) {
	ov.mu.Lock()
	selected := ov.selected
	ov.mu.Unlock()
	if selected == 0 {
		content.Call("appendChild", createEmptyNote(doc, "Select a component in the Tree tab first."))
		return
	}
	d, ok := devhook.ComponentByID(selected)
	if !ok {
		content.Call("appendChild", createEmptyNote(doc, "That component is gone. It was unmounted or created again."))
		return
	}
	title := componentLabel(d.ComponentInfo)
	if d.HasKey {
		title += " key " + d.Key
	}
	name := doc.Call("createElement", "strong")
	name.Set("textContent", title)
	content.Call("appendChild", name)
	if d.File != "" {
		content.Call("appendChild", sourceLink(doc, d.File, d.Line))
	}

	r := explainUpdate(d, CausalTrace(), NowMs())
	content.Call("appendChild", createSectionTitle(doc, "Caused by (newest first)"))
	appendLines(doc, content, r.Writes, "No recent write to a signal this component reads.")
	if r.Derived > 0 {
		content.Call("appendChild", createEmptyNote(doc, "It also reads "+strconv.Itoa(r.Derived)+" derived values. The writes behind them are among the other events below."))
	}
	content.Call("appendChild", createSectionTitle(doc, "Ran here (latest first)"))
	appendLines(doc, content, r.Runs, "No computation of this component has run.")
	if len(r.Others) > 0 {
		content.Call("appendChild", createSectionTitle(doc, "Other recent events on the page"))
		appendLines(doc, content, r.Others, "")
	}
}

func componentLabel(c devhook.ComponentInfo) string {
	if c.Name == "" {
		return "(unnamed)"
	}
	return c.Name
}

func appendSpan(doc, parent js.Value, text, color string) {
	span := doc.Call("createElement", "span")
	span.Set("textContent", text)
	setStyleProp(span, "color", color)
	parent.Call("appendChild", span)
}

func appendLines(doc, parent js.Value, lines []string, empty string) {
	if len(lines) == 0 {
		parent.Call("appendChild", createEmptyNote(doc, empty))
		return
	}
	list := doc.Call("createElement", "ol")
	setStyles(list, [][2]string{{"margin", "0"}, {"padding-left", "20px"}})
	for _, line := range lines {
		li := doc.Call("createElement", "li")
		li.Set("textContent", line)
		list.Call("appendChild", li)
	}
	parent.Call("appendChild", list)
}

// sourceLink returns a link that opens the location in VS Code, or plain text when the
// build does not know the absolute path.
func sourceLink(doc js.Value, file string, line int) js.Value {
	text := file + ":" + strconv.Itoa(line)
	path := strings.TrimPrefix(devhook.SourcePath(file, line), "/")
	if path == "" {
		return createEmptyNote(doc, text)
	}
	a := doc.Call("createElement", "a")
	a.Set("textContent", text)
	a.Set("href", "vscode://file/"+(&url.URL{Path: path}).EscapedPath()+":"+strconv.Itoa(line))
	setStyleProp(a, "color", "#38bdf8")
	return a
}

// attrOf returns attr of the closest ancestor of the event's target that has it.
func attrOf(args []js.Value, attr string) (value string, el js.Value) {
	if len(args) == 0 {
		return "", js.Undefined()
	}
	target := args[0].Get("target")
	if !isJSObject(target) || target.Get("closest").Type() != js.TypeFunction {
		return "", js.Undefined()
	}
	el = target.Call("closest", "["+attr+"]")
	if !isJSObject(el) {
		return "", js.Undefined()
	}
	return jsStr(el.Call("getAttribute", attr)), el
}

// listenContent installs the listeners of the Signals and Tree tabs on the content area.
func (ov *devOverlay) listenContent(content js.Value) {
	ov.addListener(content, "input", func(_ js.Value, args []js.Value) any {
		if key, el := attrOf(args, overlaySignalAttr); key != "" {
			ov.mu.Lock()
			ov.drafts[key] = jsStr(el.Get("value"))
			ov.mu.Unlock()
		}
		return nil
	})
	ov.addListener(content, "keydown", func(_ js.Value, args []js.Value) any {
		key, el := attrOf(args, overlaySignalAttr)
		if key == "" || isOverlayShortcut(args[0]) {
			return nil
		}
		// The page's own shortcuts must not react to typing here.
		safeCall(args[0], "stopPropagation")
		switch jsStr(args[0].Get("key")) {
		case "Enter":
			ov.saveSignal(key, jsStr(el.Get("value")))
		case "Escape":
			ov.mu.Lock()
			delete(ov.drafts, key)
			ov.editNote = ""
			ov.mu.Unlock()
			ov.render()
		}
		return nil
	})
	ov.addListener(content, "click", func(_ js.Value, args []js.Value) any {
		if key, btn := attrOf(args, overlaySaveAttr); key != "" {
			ov.saveSignal(key, jsStr(btn.Get("previousSibling").Get("value")))
			return nil
		}
		if id, _ := attrOf(args, overlayOwnerAttr); id != "" {
			owner, _ := strconv.ParseUint(id, 10, 64)
			ov.mu.Lock()
			ov.selected = owner
			ov.mu.Unlock()
			ov.setTab("why")
		}
		return nil
	})
	outline := func(_ js.Value, args []js.Value) any {
		id, _ := attrOf(args, overlayOwnerAttr)
		ov.outlineOwner(id)
		return nil
	}
	ov.addListener(content, "mouseover", outline)
	ov.addListener(content, "focusin", outline)
	unhover := func(_ js.Value, _ []js.Value) any {
		ov.outline.clearHighlight()
		return nil
	}
	ov.addListener(content, "mouseleave", unhover)
	ov.addListener(content, "focusout", unhover)
}

// outlineOwner outlines the root elements of a component as one box, and clears the
// outline when id is empty or the component has no box.
func (ov *devOverlay) outlineOwner(id string) {
	defer func() { _ = recover() }()
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		ov.outline.clearHighlight()
		return
	}
	els := ov.doc.Call("querySelectorAll", `[data-fw-owner="`+id+`"]`)
	left, top := math.Inf(1), math.Inf(1)
	right, bottom := math.Inf(-1), math.Inf(-1)
	for i := range els.Length() {
		r := els.Index(i).Call("getBoundingClientRect")
		w, h := jsNum(r.Get("width")), jsNum(r.Get("height"))
		if w == 0 && h == 0 {
			continue
		}
		l, t := jsNum(r.Get("left")), jsNum(r.Get("top"))
		left, top = min(left, l), min(top, t)
		right, bottom = max(right, l+w), max(bottom, t+h)
	}
	if right < left {
		ov.outline.clearHighlight()
		return
	}
	ov.outline.highlightRect(js.ValueOf(map[string]any{
		"left": left, "top": top, "width": right - left, "height": bottom - top,
	}))
}

// refresh is the periodic render. It leaves a field that is being edited alone.
func (ov *devOverlay) refresh() {
	active := ov.doc.Get("activeElement")
	if isJSObject(active) && ov.rootEl.Call("contains", active).Bool() && jsStr(active.Get("tagName")) == "INPUT" {
		return
	}
	ov.render()
}

// focusedRow returns a selector for the row button that has focus, so that a render can
// give focus back to the button that replaces it. It returns "" when none has.
func (ov *devOverlay) focusedRow(content js.Value) string {
	active := ov.doc.Get("activeElement")
	if !isJSObject(active) || !content.Call("contains", active).Bool() {
		return ""
	}
	for _, attr := range []string{overlayOwnerAttr, overlaySaveAttr, overlaySignalAttr} {
		if v := jsStr(active.Call("getAttribute", attr)); v != "" {
			return "[" + attr + "=" + js.Global().Get("JSON").Call("stringify", v).String() + "]"
		}
	}
	return ""
}
