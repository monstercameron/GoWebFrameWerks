//go:build fwdev && js && wasm

package devtools

import (
	"context"
	"encoding/json"
	"runtime"
	"strconv"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

const (
	devtoolsVersion = "0.2.0"
	flashDurationMs = 350
	gcPollInterval  = 250 * time.Millisecond
	maxInspectDepth = 256
)

var (
	wasmMu        sync.Mutex
	activeSession *wasmSession
)

type flashEntry struct {
	el      js.Value
	timerID js.Value
	fn      js.Func
	done    bool
}

type wasmSession struct {
	mu           sync.Mutex
	closed       bool
	cancel       context.CancelFunc
	funcs        []js.Func
	flashes      []*flashEntry
	global       js.Value
	win          js.Value
	ownerMap     js.Value
	highlightEl  js.Value
	devtoolsObj  js.Value
	hotkeyFn     js.Func
	hasHotkey    bool
	sessionCtx   context.Context
	overlayOwned bool
}

func init() {
	platformMu.Lock()
	installPlatform = installWasm
	platformMu.Unlock()
}

func installWasm(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}

	wasmMu.Lock()
	prev := activeSession
	activeSession = nil
	wasmMu.Unlock()

	if prev != nil {
		prev.cleanup()
	}

	if ctx.Err() != nil {
		return
	}

	global := js.Global()
	win := global.Get("window")
	if win.IsUndefined() || win.IsNull() {
		win = global
	}

	sessionCtx, cancel := context.WithCancel(ctx)
	sess := &wasmSession{
		cancel:     cancel,
		global:     global,
		win:        win,
		sessionCtx: sessionCtx,
	}

	// Create native JS WeakMap for zero-leak DOM -> OwnerMeta lookup.
	if wmCtor := global.Get("WeakMap"); wmCtor.Type() == js.TypeFunction {
		sess.ownerMap = wmCtor.New()
	}

	// 1. Wire Performance Panel Extensibility API (performance.now + console.timeStamp + measure/mark).
	perf := global.Get("performance")
	if isJSObject(perf) && perf.Get("now").Type() == js.TypeFunction {
		devhook.SetNowMsHook(func() float64 {
			return safePerfNow(perf)
		})
	} else {
		devhook.SetNowMsHook(nil)
	}

	setProfilerHookActive(true)
	devhook.SetPerfHook(func(span devhook.PerfSpan) {
		if sess.isClosed() {
			return
		}
		recordProfilerSpan(span)
		if !PerfTracksEnabled() {
			return
		}
		emitPerfToChrome(global, span)
	})

	// 2. Wire Wasm linear memory reader for Memory() & GC observer.
	setWasmLinearBytesFn(func() uint64 {
		return readWasmLinearBytes(win)
	})

	// 3. Install Chrome Console Custom Object Formatter (window.devtoolsFormatters).
	sess.installFormatter()

	// 4. Wire WeakMap Owner DOM hooks & DOM flash-on-update hook.
	sess.installOwnerHooks()
	devhook.SetDOMFlashHook(func(el any, label string) {
		if !TraceUpdatesEnabled() || sess.isClosed() {
			return
		}
		jsEl, ok := el.(js.Value)
		if !ok {
			return
		}
		sess.flashElement(jsEl, label)
	})

	// 5. Install rich window.__FW_DEVTOOLS__ Console API.
	sess.installConsoleAPI()

	// 6. Wire Ctrl+Shift+D overlay hotkey & automatic EnableOverlay() bridge.
	sess.installOverlayBridge(sessionCtx)

	wasmMu.Lock()
	prev = activeSession
	activeSession = sess
	wasmMu.Unlock()

	if prev != nil && prev != sess {
		prev.cleanup()
	}

	// Start lightweight GC & Heap Grow observer + context cleanup watcher.
	go sess.runGCObserver(sessionCtx)
}

func (s *wasmSession) isClosed() bool {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	return closed
}

func (s *wasmSession) trackFunc(fn func(this js.Value, args []js.Value) any) js.Func {
	f := js.FuncOf(fn)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		f.Release()
		return f
	}
	s.funcs = append(s.funcs, f)
	s.mu.Unlock()
	return f
}

func (s *wasmSession) cleanup() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	cancel := s.cancel
	funcs := s.funcs
	s.funcs = nil
	flashes := s.flashes
	s.flashes = nil
	for _, fe := range flashes {
		fe.done = true
	}
	hl := s.highlightEl
	s.highlightEl = js.Undefined()
	win := s.win
	global := s.global
	devtoolsObj := s.devtoolsObj
	s.devtoolsObj = js.Undefined()
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	// Unwire platform hooks if no newer session has replaced us.
	wasmMu.Lock()
	isCurrent := activeSession == s || activeSession == nil
	if activeSession == s {
		activeSession = nil
	}
	wasmMu.Unlock()

	if isCurrent {
		setProfilerHookActive(false)
		setOverlayToggleHook(nil)
		resetActiveOwners()
		devhook.SetNowMsHook(nil)
		devhook.SetPerfHook(nil)
		devhook.SetDOMFlashHook(nil)
		devhook.SetOwnerDOMHooks(nil, nil, nil)
		setWasmLinearBytesFn(nil)
	}

	s.cleanupOverlayBridge()

	// Cancel pending flash timers, remove flash overlays, and release their closures.
	for _, fe := range flashes {
		safeCall(global, "clearTimeout", fe.timerID)
		removeDOMNode(fe.el)
		fe.fn.Release()
	}

	// Remove highlight overlay.
	removeDOMNode(hl)

	// Remove our formatter entry from window.devtoolsFormatters.
	if isCurrent {
		removeFormatter(win)
		if isJSObject(win) && isJSObject(devtoolsObj) {
			cur := win.Get("__FW_DEVTOOLS__")
			if cur.Equal(devtoolsObj) {
				win.Delete("__FW_DEVTOOLS__")
			}
		}
	}

	// Release all tracked js.Func closures.
	for _, f := range funcs {
		f.Release()
	}
}

func (s *wasmSession) runGCObserver(ctx context.Context) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	lastNumGC := ms.NumGC
	lastHeapSys := ms.HeapSys

	ticker := time.NewTicker(gcPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.cleanup()
			return
		case <-ticker.C:
			if s.isClosed() {
				return
			}
			runtime.ReadMemStats(&ms)
			if ms.NumGC > lastNumGC {
				pauseUs := ms.PauseNs[(ms.NumGC+255)%256] / 1000
				heapMB := float64(ms.HeapAlloc) / (1024 * 1024)
				label := "GC #" + strconv.FormatUint(uint64(ms.NumGC), 10)
				detail := "pause=" + strconv.FormatUint(pauseUs, 10) + "us heap=" + strconv.FormatFloat(heapMB, 'f', 2, 64) + "MB"
				devhook.TraceMarker("Go GC", label, "error", detail)
				lastNumGC = ms.NumGC
			}
			if ms.HeapSys > lastHeapSys {
				sysMB := float64(ms.HeapSys) / (1024 * 1024)
				detail := "heapSys=" + strconv.FormatFloat(sysMB, 'f', 2, 64) + "MB"
				devhook.TraceMarker("Go GC", "Heap Grow", "tertiary", detail)
				lastHeapSys = ms.HeapSys
			} else if ms.HeapSys < lastHeapSys {
				lastHeapSys = ms.HeapSys
			}
		}
	}
}

// --- 1. Chrome DevTools Performance Panel Extensibility API ---

func safePerfNow(perf js.Value) (ms float64) {
	defer func() {
		if recover() != nil {
			ms = 0
		}
	}()
	return perf.Call("now").Float()
}

func normalizeDevToolsColor(color string) string {
	switch color {
	case "primary", "primary-light", "primary-dark",
		"secondary", "secondary-light", "secondary-dark",
		"tertiary", "tertiary-light", "tertiary-dark",
		"error":
		return color
	default:
		return "primary"
	}
}

func emitPerfToChrome(global js.Value, span devhook.PerfSpan) {
	defer func() { _ = recover() }()

	color := normalizeDevToolsColor(span.Color)
	track := span.Track
	if track == "" {
		track = "Framework"
	}
	label := span.Label
	if label == "" {
		label = "span"
	}
	tooltip := label
	if span.Detail != "" {
		tooltip = label + ": " + span.Detail
	}

	// Low-overhead console.timeStamp(label, start, end, track, trackGroup, color).
	if cons := global.Get("console"); isJSObject(cons) && cons.Get("timeStamp").Type() == js.TypeFunction {
		func() {
			defer func() { _ = recover() }()
			cons.Call("timeStamp", label, span.StartMs, span.EndMs, track, TrackGroup, color)
		}()
	}

	perf := global.Get("performance")
	if !isJSObject(perf) {
		return
	}

	objCtor := global.Get("Object")
	arrCtor := global.Get("Array")

	props := arrCtor.New()
	props.Call("push", jsPair(arrCtor, "track", track))
	if span.Detail != "" {
		props.Call("push", jsPair(arrCtor, "detail", span.Detail))
	}

	devtoolsObj := objCtor.New()
	devtoolsObj.Set("color", color)
	devtoolsObj.Set("tooltipText", tooltip)

	detailObj := objCtor.New()
	detailObj.Set("devtools", devtoolsObj)

	opts := objCtor.New()
	opts.Set("detail", detailObj)

	if span.Marker {
		devtoolsObj.Set("dataType", "marker")
		devtoolsObj.Set("properties", props)
		if span.StartMs > 0 {
			opts.Set("startTime", span.StartMs)
		}
		if perf.Get("mark").Type() == js.TypeFunction {
			perf.Call("mark", label, opts)
		}
		return
	}

	durMs := span.EndMs - span.StartMs
	if durMs < 0 {
		durMs = 0
	}
	props.Call("push", jsPair(arrCtor, "durationMs", strconv.FormatFloat(durMs, 'f', 3, 64)))

	devtoolsObj.Set("dataType", "track-entry")
	devtoolsObj.Set("track", track)
	devtoolsObj.Set("trackGroup", TrackGroup)
	devtoolsObj.Set("properties", props)

	opts.Set("start", span.StartMs)
	opts.Set("end", span.EndMs)
	if perf.Get("measure").Type() == js.TypeFunction {
		perf.Call("measure", label, opts)
	}
}

func jsPair(arrCtor js.Value, k, v string) js.Value {
	pair := arrCtor.New()
	pair.Call("push", k)
	pair.Call("push", v)
	return pair
}

// --- 2. Wasm Linear Memory Reader ---

func readWasmLinearBytes(win js.Value) (bytes uint64) {
	defer func() {
		if recover() != nil {
			bytes = 0
		}
	}()
	if !isJSObject(win) {
		return 0
	}
	loader := win.Get("__FW_LOADER__")
	if !isJSObject(loader) {
		return 0
	}
	mem := loader.Get("memory")
	if !isJSObject(mem) {
		return 0
	}
	buf := mem.Get("buffer")
	if !isJSObject(buf) {
		return 0
	}
	bl := buf.Get("byteLength")
	if bl.Type() != js.TypeNumber {
		return 0
	}
	f := bl.Float()
	if f <= 0 {
		return 0
	}
	return uint64(f)
}

// --- 3. Chrome Console Custom Object Formatters (window.devtoolsFormatters) ---

func (s *wasmSession) installFormatter() {
	if !isJSObject(s.win) {
		return
	}
	objCtor := s.global.Get("Object")
	arrCtor := s.global.Get("Array")

	formatter := objCtor.New()
	formatter.Set("__fwFormatter", true)

	formatter.Set("header", s.trackFunc(func(_ js.Value, args []js.Value) any {
		return formatHeader(s.global, args)
	}))
	formatter.Set("hasBody", s.trackFunc(func(_ js.Value, args []js.Value) any {
		return formatHasBody(args)
	}))
	formatter.Set("body", s.trackFunc(func(_ js.Value, args []js.Value) any {
		return formatBody(s.global, args)
	}))

	fmts := s.win.Get("devtoolsFormatters")
	if !isJSObject(fmts) || fmts.Get("length").Type() != js.TypeNumber {
		fmts = arrCtor.New()
		s.win.Set("devtoolsFormatters", fmts)
	}

	replaced := false
	n := fmts.Length()
	for i := 0; i < n; i++ {
		entry := fmts.Index(i)
		if isJSObject(entry) && entry.Get("__fwFormatter").Truthy() {
			fmts.SetIndex(i, formatter)
			replaced = true
			break
		}
	}
	if !replaced {
		fmts.Call("push", formatter)
	}
}

func removeFormatter(win js.Value) {
	defer func() { _ = recover() }()
	if !isJSObject(win) {
		return
	}
	fmts := win.Get("devtoolsFormatters")
	if !isJSObject(fmts) || fmts.Get("length").Type() != js.TypeNumber {
		return
	}
	for i := fmts.Length() - 1; i >= 0; i-- {
		entry := fmts.Index(i)
		if isJSObject(entry) && entry.Get("__fwFormatter").Truthy() {
			fmts.Call("splice", i, 1)
		}
	}
}

func fwTypeOf(args []js.Value) (js.Value, string) {
	if len(args) == 0 || !isJSObject(args[0]) {
		return js.Undefined(), ""
	}
	t := args[0].Get("__fwType")
	if t.Type() != js.TypeString {
		return js.Undefined(), ""
	}
	s := t.String()
	switch s {
	case "fw.signal", "fw.memory", "fw.owner", "fw.span":
		return args[0], s
	default:
		return js.Undefined(), ""
	}
}

func formatHeader(global js.Value, args []js.Value) (out any) {
	defer func() {
		if recover() != nil {
			out = js.Null()
		}
	}()
	obj, typ := fwTypeOf(args)
	if typ == "" {
		return js.Null()
	}

	switch typ {
	case "fw.signal":
		key := jsStr(obj.Get("key"))
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#0ea5e9;font-weight:bold;", "Signal"),
			" ",
			jsonML(global, "span", "color:#a855f7;", key),
			" = ",
			jsonMLObject(global, obj.Get("value")),
		)
	case "fw.memory":
		heapMB := formatBytesMB(jsNum(obj.Get("heapAllocBytes")))
		linearMB := formatBytesMB(jsNum(obj.Get("wasmLinearBytes")))
		numGC := strconv.FormatUint(uint64(jsNum(obj.Get("numGC"))), 10)
		goroutines := strconv.FormatInt(int64(jsNum(obj.Get("goroutines"))), 10)
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#10b981;font-weight:bold;", "FW Memory"),
			" heap=", heapMB, "MB / linear=", linearMB, "MB gc=", numGC, " goroutines=", goroutines,
		)
	case "fw.owner":
		name := jsStr(obj.Get("name"))
		id := strconv.FormatUint(uint64(jsNum(obj.Get("id"))), 10)
		binds := strconv.FormatInt(int64(jsNum(obj.Get("bindCount"))), 10)
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#f59e0b;font-weight:bold;", "Owner"),
			" <", name, "> #", id, " (binds=", binds, ")",
		)
	case "fw.span":
		kind := "Span"
		if obj.Get("marker").Truthy() {
			kind = "Marker"
		}
		track := jsStr(obj.Get("track"))
		label := jsStr(obj.Get("label"))
		dur := strconv.FormatFloat(jsNum(obj.Get("durationMs")), 'f', 3, 64)
		return jsonML(global, "span", "",
			jsonML(global, "span", "color:#6366f1;font-weight:bold;", kind),
			" [", track, "] ", label, " (", dur, "ms)",
		)
	default:
		return js.Null()
	}
}

func formatHasBody(args []js.Value) (out any) {
	defer func() {
		if recover() != nil {
			out = false
		}
	}()
	_, typ := fwTypeOf(args)
	return typ != ""
}

func formatBody(global js.Value, args []js.Value) (out any) {
	defer func() {
		if recover() != nil {
			out = js.Null()
		}
	}()
	obj, typ := fwTypeOf(args)
	if typ == "" {
		return js.Null()
	}

	const listStyle = "list-style-type:none;padding-left:12px;margin:0;"
	const keyStyle = "color:#94a3b8;"

	row := func(k string, v any) js.Value {
		return jsonML(global, "li", "",
			jsonML(global, "span", keyStyle, k+": "),
			v,
		)
	}

	switch typ {
	case "fw.signal":
		return jsonML(global, "ol", listStyle,
			row("key", jsStr(obj.Get("key"))),
			row("typeTag", jsStr(obj.Get("typeTag"))),
			row("value", jsonMLObject(global, obj.Get("value"))),
		)
	case "fw.memory":
		return jsonML(global, "ol", listStyle,
			row("heapAlloc", formatBytesMB(jsNum(obj.Get("heapAllocBytes")))+" MB"),
			row("heapSys", formatBytesMB(jsNum(obj.Get("heapSysBytes")))+" MB"),
			row("heapObjects", strconv.FormatUint(uint64(jsNum(obj.Get("heapObjects"))), 10)),
			row("wasmLinear", formatBytesMB(jsNum(obj.Get("wasmLinearBytes")))+" MB"),
			row("numGC", strconv.FormatUint(uint64(jsNum(obj.Get("numGC"))), 10)),
			row("lastGCPauseUs", strconv.FormatUint(uint64(jsNum(obj.Get("lastGCPauseUs"))), 10)+" us"),
			row("goroutines", strconv.FormatInt(int64(jsNum(obj.Get("goroutines"))), 10)),
		)
	case "fw.owner":
		children := []any{
			row("id", strconv.FormatUint(uint64(jsNum(obj.Get("id"))), 10)),
			row("name", jsStr(obj.Get("name"))),
			row("parentId", strconv.FormatUint(uint64(jsNum(obj.Get("parentId"))), 10)),
			row("bindCount", strconv.FormatInt(int64(jsNum(obj.Get("bindCount"))), 10)),
			row("signals", jsonMLObject(global, obj.Get("signals"))),
		}
		if el := obj.Get("element"); isJSObject(el) {
			children = append(children, row("element", jsonMLObject(global, el)))
		}
		return jsonML(global, "ol", listStyle, children...)
	case "fw.span":
		return jsonML(global, "ol", listStyle,
			row("track", jsStr(obj.Get("track"))),
			row("label", jsStr(obj.Get("label"))),
			row("color", jsStr(obj.Get("color"))),
			row("detail", jsStr(obj.Get("detail"))),
			row("startMs", strconv.FormatFloat(jsNum(obj.Get("startMs")), 'f', 3, 64)),
			row("endMs", strconv.FormatFloat(jsNum(obj.Get("endMs")), 'f', 3, 64)),
			row("durationMs", strconv.FormatFloat(jsNum(obj.Get("durationMs")), 'f', 3, 64)),
			row("marker", strconv.FormatBool(obj.Get("marker").Truthy())),
		)
	default:
		return js.Null()
	}
}

func jsonML(global js.Value, tag, style string, children ...any) js.Value {
	arr := global.Get("Array").New()
	arr.Call("push", tag)
	attrs := global.Get("Object").New()
	if style != "" {
		attrs.Set("style", style)
	}
	arr.Call("push", attrs)
	for _, c := range children {
		arr.Call("push", c)
	}
	return arr
}

func jsonMLObject(global js.Value, val js.Value) js.Value {
	arr := global.Get("Array").New()
	arr.Call("push", "object")
	attrs := global.Get("Object").New()
	attrs.Set("object", val)
	arr.Call("push", attrs)
	return arr
}

// --- 4. WeakMap Owner Inspector, Highlight Overlay & Flash-on-Update ---

func (s *wasmSession) installOwnerHooks() {
	if !isJSObject(s.ownerMap) {
		return
	}
	ownerMap := s.ownerMap
	global := s.global

	reg := func(el any, meta devhook.OwnerMeta) {
		if s.isClosed() {
			return
		}
		v, ok := el.(js.Value)
		if !ok || !isJSWeakMapKey(v) {
			return
		}
		defer func() { _ = recover() }()
		existed := ownerMap.Call("has", v).Bool()
		ownerMap.Call("set", v, ownerMetaToJS(global, meta, js.Undefined()))
		if !existed {
			incActiveOwners()
		}
		if meta.ID != 0 {
			devhook.RecordOwnerCreate(meta.ID, meta.ParentID, meta.Name)
		}
	}

	unreg := func(el any) {
		if s.isClosed() {
			return
		}
		v, ok := el.(js.Value)
		if !ok || !isJSWeakMapKey(v) {
			return
		}
		defer func() { _ = recover() }()
		var ownerID uint64
		if raw := ownerMap.Call("get", v); isJSObject(raw) {
			ownerID = uint64(jsNum(raw.Get("id")))
		}
		if ownerMap.Call("delete", v).Bool() {
			decActiveOwners()
			if ownerID != 0 {
				devhook.RecordOwnerDispose(ownerID)
			}
		}
	}

	lookup := func(el any) (meta devhook.OwnerMeta, found bool) {
		if s.isClosed() {
			return devhook.OwnerMeta{}, false
		}
		v, ok := el.(js.Value)
		if !ok || !isJSWeakMapKey(v) {
			return devhook.OwnerMeta{}, false
		}
		defer func() {
			if recover() != nil {
				meta = devhook.OwnerMeta{}
				found = false
			}
		}()
		raw := ownerMap.Call("get", v)
		if !isJSObject(raw) {
			return devhook.OwnerMeta{}, false
		}
		return jsToOwnerMeta(raw), true
	}

	devhook.SetOwnerDOMHooks(reg, unreg, lookup)
}

func (s *wasmSession) inspectElement(el js.Value) (res js.Value) {
	defer func() {
		if recover() != nil {
			res = js.Null()
		}
	}()
	if !isJSObject(el) {
		return js.Null()
	}

	cur := el
	for depth := 0; depth < maxInspectDepth && isJSObject(cur); depth++ {
		if isJSObject(s.ownerMap) && isJSWeakMapKey(cur) {
			stored := s.ownerMap.Call("get", cur)
			if isJSObject(stored) {
				meta := jsToOwnerMeta(stored)
				return ownerMetaToJS(s.global, meta, cur)
			}
		}
		if cur.Get("getAttribute").Type() == js.TypeFunction {
			attr := cur.Call("getAttribute", "data-fw-owner")
			if attr.Type() == js.TypeString && attr.String() != "" {
				return ownerMetaToJS(s.global, devhook.OwnerMeta{
					Name: attr.String(),
				}, cur)
			}
		}
		cur = cur.Get("parentElement")
	}
	return js.Null()
}

func (s *wasmSession) highlightElement(el js.Value) bool {
	defer func() { _ = recover() }()

	if !isJSObject(el) {
		s.clearHighlight()
		return false
	}
	if el.Get("getBoundingClientRect").Type() != js.TypeFunction {
		return false
	}
	doc := s.global.Get("document")
	if !isJSObject(doc) {
		return false
	}
	host := doc.Get("body")
	if !isJSObject(host) {
		host = doc.Get("documentElement")
	}
	if !isJSObject(host) {
		return false
	}

	rect := el.Call("getBoundingClientRect")
	if !isJSObject(rect) {
		return false
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	hl := s.highlightEl
	s.mu.Unlock()

	if !isJSObject(hl) {
		newHL := doc.Call("createElement", "div")
		newHL.Call("setAttribute", "data-fw-devtools-overlay", "true")
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			removeDOMNode(newHL)
			return false
		}
		if isJSObject(s.highlightEl) {
			hl = s.highlightEl
			s.mu.Unlock()
			removeDOMNode(newHL)
		} else {
			s.highlightEl = newHL
			hl = newHL
			s.mu.Unlock()
		}
	}

	applyOverlayRectStyle(hl, rect, "#0ea5e9", "rgba(14, 165, 233, 0.15)", "2147483647", "3px")
	if !isJSObject(hl.Get("parentNode")) {
		host.Call("appendChild", hl)
	}
	return true
}

func (s *wasmSession) clearHighlight() {
	s.mu.Lock()
	hl := s.highlightEl
	s.highlightEl = js.Undefined()
	s.mu.Unlock()
	removeDOMNode(hl)
}

func (s *wasmSession) flashElement(el js.Value, label string) {
	defer func() { _ = recover() }()

	if !isJSObject(el) || el.Get("getBoundingClientRect").Type() != js.TypeFunction {
		return
	}
	doc := s.global.Get("document")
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
	rect := el.Call("getBoundingClientRect")
	if !isJSObject(rect) {
		return
	}

	flashEl := doc.Call("createElement", "div")
	flashEl.Call("setAttribute", "data-fw-devtools-flash", "true")
	if label != "" {
		flashEl.Call("setAttribute", "data-fw-devtools-label", label)
	}
	applyOverlayRectStyle(flashEl, rect, "#06b6d4", "rgba(6, 182, 212, 0.12)", "2147483646", "2px")
	host.Call("appendChild", flashEl)

	entry := &flashEntry{el: flashEl}
	entry.fn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		s.mu.Lock()
		if entry.done {
			s.mu.Unlock()
			return nil
		}
		entry.done = true
		for i, fe := range s.flashes {
			if fe == entry {
				s.flashes = append(s.flashes[:i], s.flashes[i+1:]...)
				break
			}
		}
		s.mu.Unlock()

		removeDOMNode(entry.el)
		entry.fn.Release()
		return nil
	})

	var timerID js.Value
	timerOK := false
	func() {
		defer func() { _ = recover() }()
		timerID = s.global.Call("setTimeout", entry.fn, flashDurationMs)
		timerOK = true
	}()
	if !timerOK {
		removeDOMNode(flashEl)
		entry.fn.Release()
		return
	}

	s.mu.Lock()
	if s.closed || entry.done {
		alreadyDone := entry.done
		entry.done = true
		s.mu.Unlock()
		if !alreadyDone {
			safeCall(s.global, "clearTimeout", timerID)
			removeDOMNode(flashEl)
			entry.fn.Release()
		}
		return
	}
	entry.timerID = timerID
	s.flashes = append(s.flashes, entry)
	s.mu.Unlock()
}

func applyOverlayRectStyle(el, rect js.Value, borderColor, bgColor, zIndex, radius string) {
	style := el.Get("style")
	if !isJSObject(style) || style.Get("setProperty").Type() != js.TypeFunction {
		return
	}
	style.Call("setProperty", "position", "fixed")
	style.Call("setProperty", "pointer-events", "none")
	style.Call("setProperty", "z-index", zIndex)
	style.Call("setProperty", "box-sizing", "border-box")
	style.Call("setProperty", "border", "2px solid "+borderColor)
	style.Call("setProperty", "background", bgColor)
	style.Call("setProperty", "border-radius", radius)
	style.Call("setProperty", "top", strconv.FormatFloat(jsNum(rect.Get("top")), 'f', 2, 64)+"px")
	style.Call("setProperty", "left", strconv.FormatFloat(jsNum(rect.Get("left")), 'f', 2, 64)+"px")
	style.Call("setProperty", "width", strconv.FormatFloat(jsNum(rect.Get("width")), 'f', 2, 64)+"px")
	style.Call("setProperty", "height", strconv.FormatFloat(jsNum(rect.Get("height")), 'f', 2, 64)+"px")
}

// --- 5. Rich window.__FW_DEVTOOLS__ Console API ---

func (s *wasmSession) installConsoleAPI() {
	global := s.global
	objCtor := global.Get("Object")
	arrCtor := global.Get("Array")
	jsonObj := global.Get("JSON")

	parseJSON := func(b []byte, fallback js.Value) js.Value {
		if len(b) == 0 || !isJSObject(jsonObj) {
			return fallback
		}
		var parsed js.Value
		func() {
			defer func() {
				if recover() != nil {
					parsed = fallback
				}
			}()
			parsed = jsonObj.Call("parse", string(b))
		}()
		return parsed
	}

	obj := objCtor.New()
	obj.Set("version", devtoolsVersion)

	obj.Set("signals", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		sigs := Signals()
		arr := arrCtor.New()
		for _, sig := range sigs {
			item := objCtor.New()
			item.Set("__fwType", "fw.signal")
			item.Set("key", sig.Key)
			item.Set("typeTag", sig.TypeTag)
			item.Set("value", goValToJS(global, sig.Value))
			arr.Call("push", item)
		}
		return arr
	}))

	obj.Set("stores", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		list := StoreTimelines()
		arr := arrCtor.New()
		for _, st := range list {
			item := objCtor.New()
			item.Set("name", st.Name)
			item.Set("current", st.Current)
			item.Set("total", st.Total)
			entries := arrCtor.New()
			for _, e := range st.Entries {
				ent := objCtor.New()
				ent.Set("index", e.Index)
				ent.Set("timestampNs", float64(e.TimestampNs))
				ent.Set("action", e.Action)
				ent.Set("summary", e.Summary)
				ent.Set("current", e.Current)
				entries.Call("push", ent)
			}
			item.Set("entries", entries)
			arr.Call("push", item)
		}
		return arr
	}))

	obj.Set("timeTravel", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 || args[0].Type() != js.TypeString || args[1].Type() != js.TypeNumber {
			return false
		}
		name := args[0].String()
		idx := int(args[1].Float())
		if idx < 0 {
			return false
		}
		return TimeTravelStore(name, idx)
	}))

	obj.Set("setSignal", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 || args[0].Type() != js.TypeString {
			return false
		}
		key := args[0].String()
		val := jsValToGo(global, args[1])
		return SetSignal(key, val)
	}))

	obj.Set("snapshotSignals", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		snap := devhook.SnapshotSignalsJSON()
		if len(snap) == 0 {
			return ""
		}
		return string(snap)
	}))

	obj.Set("restoreSignals", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].IsUndefined() || args[0].IsNull() {
			return 0
		}
		var raw string
		if args[0].Type() == js.TypeString {
			raw = args[0].String()
		} else if isJSObject(jsonObj) {
			func() {
				defer func() { _ = recover() }()
				str := jsonObj.Call("stringify", args[0])
				if str.Type() == js.TypeString {
					raw = str.String()
				}
			}()
		}
		if raw == "" {
			return 0
		}
		return devhook.RestoreSignalsJSON([]byte(raw))
	}))

	obj.Set("causalTrace", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		trace := CausalTrace()
		arr := arrCtor.New()
		for _, ev := range trace {
			item := objCtor.New()
			item.Set("kind", ev.Kind)
			item.Set("target", ev.Target)
			item.Set("detail", ev.Detail)
			arr.Call("push", item)
		}
		return arr
	}))

	obj.Set("perfTrace", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		spans := PerfTrace()
		arr := arrCtor.New()
		for _, sp := range spans {
			dur := sp.EndMs - sp.StartMs
			if dur < 0 {
				dur = 0
			}
			item := objCtor.New()
			item.Set("__fwType", "fw.span")
			item.Set("track", sp.Track)
			item.Set("label", sp.Label)
			item.Set("color", sp.Color)
			item.Set("detail", sp.Detail)
			item.Set("startMs", sp.StartMs)
			item.Set("endMs", sp.EndMs)
			item.Set("durationMs", dur)
			item.Set("marker", sp.Marker)
			arr.Call("push", item)
		}
		return arr
	}))

	obj.Set("resetPerfTrace", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		ResetPerfTrace()
		return nil
	}))

	obj.Set("perfTracks", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 && !args[0].IsUndefined() {
			SetPerfTracksEnabled(args[0].Truthy())
		}
		return PerfTracksEnabled()
	}))

	obj.Set("traceUpdates", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 && !args[0].IsUndefined() {
			SetTraceUpdatesEnabled(args[0].Truthy())
		}
		return TraceUpdatesEnabled()
	}))

	obj.Set("memory", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		m := Memory()
		item := objCtor.New()
		item.Set("__fwType", "fw.memory")
		item.Set("heapAllocBytes", float64(m.HeapAllocBytes))
		item.Set("heapSysBytes", float64(m.HeapSysBytes))
		item.Set("heapObjects", float64(m.HeapObjects))
		item.Set("wasmLinearBytes", float64(m.WasmLinearBytes))
		item.Set("numGC", float64(m.NumGC))
		item.Set("lastGCPauseUs", float64(m.LastGCPauseUs))
		item.Set("goroutines", m.Goroutines)
		return item
	}))

	obj.Set("inspect", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return js.Null()
		}
		return s.inspectElement(args[0])
	}))

	obj.Set("highlight", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			s.clearHighlight()
			return false
		}
		return s.highlightElement(args[0])
	}))

	obj.Set("lastError", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		raw := LastError()
		if len(raw) == 0 || !json.Valid(raw) {
			return js.Null()
		}
		return parseJSON(raw, js.Null())
	}))

	obj.Set("traceSpan", s.trackFunc(func(_ js.Value, args []js.Value) any {
		track := "Console"
		label := "span"
		var durationMs float64
		detail := ""
		if len(args) >= 1 && args[0].Type() == js.TypeString && args[0].String() != "" {
			track = args[0].String()
		}
		if len(args) >= 2 && args[1].Type() == js.TypeString && args[1].String() != "" {
			label = args[1].String()
		}
		if len(args) >= 3 && args[2].Type() == js.TypeNumber {
			durationMs = args[2].Float()
			if durationMs < 0 {
				durationMs = 0
			}
		}
		if len(args) >= 4 && args[3].Type() == js.TypeString {
			detail = args[3].String()
		}
		startMs := NowMs() - durationMs
		if startMs < 0 {
			startMs = 0
		}
		TraceSpan(track, label, "primary", startMs, detail)
		return nil
	}))

	obj.Set("traceMarker", s.trackFunc(func(_ js.Value, args []js.Value) any {
		track := "Console"
		label := "marker"
		color := "primary"
		detail := ""
		if len(args) >= 1 && args[0].Type() == js.TypeString && args[0].String() != "" {
			track = args[0].String()
		}
		if len(args) >= 2 && args[1].Type() == js.TypeString && args[1].String() != "" {
			label = args[1].String()
		}
		if len(args) >= 3 && args[2].Type() == js.TypeString && args[2].String() != "" {
			color = args[2].String()
		}
		if len(args) >= 4 && args[3].Type() == js.TypeString {
			detail = args[3].String()
		}
		TraceMarker(track, label, color, detail)
		return nil
	}))

	obj.Set("owners", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		return ActiveOwnerCount()
	}))

	obj.Set("ownerLifetimes", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		lifetimes := OwnerLifetimes()
		arr := arrCtor.New()
		for _, lt := range lifetimes {
			item := objCtor.New()
			item.Set("ownerId", float64(lt.OwnerID))
			item.Set("parentId", float64(lt.ParentID))
			item.Set("label", lt.Label)
			item.Set("createdAtMs", float64(lt.CreatedAtMS))
			item.Set("ageMs", float64(lt.AgeMS))
			item.Set("cleanupCount", lt.CleanupCount)
			labels := arrCtor.New()
			for _, lbl := range lt.CleanupLabels {
				labels.Call("push", lbl)
			}
			item.Set("cleanupLabels", labels)
			item.Set("childCount", lt.ChildCount)
			item.Set("disposed", lt.Disposed)
			item.Set("leakSuspect", lt.LeakSuspect)
			arr.Call("push", item)
		}
		return arr
	}))

	obj.Set("profiler", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		p := ProfilerSnapshot()
		item := objCtor.New()
		item.Set("flushCount", float64(p.FlushCount))
		item.Set("lastFlushMs", p.LastFlushMs)
		item.Set("maxFlushMs", p.MaxFlushMs)
		item.Set("totalFlushMs", p.TotalFlushMs)
		item.Set("effectRunCount", float64(p.EffectRunCount))
		item.Set("signalCount", p.SignalCount)
		item.Set("activeOwners", p.ActiveOwners)

		hotSigs := arrCtor.New()
		for _, hs := range p.TopHotSignals {
			e := objCtor.New()
			e.Set("key", hs.Key)
			e.Set("count", hs.Count)
			hotSigs.Call("push", e)
		}
		item.Set("topHotSignals", hotSigs)

		hotFlushes := arrCtor.New()
		for _, hf := range p.TopHotFlushes {
			e := objCtor.New()
			e.Set("label", hf.Label)
			e.Set("detail", hf.Detail)
			e.Set("durationMs", hf.DurationMs)
			hotFlushes.Call("push", e)
		}
		item.Set("topHotFlushes", hotFlushes)
		return item
	}))

	obj.Set("resetProfiler", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		ResetProfiler()
		return nil
	}))

	obj.Set("scaleProfile", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		sp := ScaleProfile()
		item := objCtor.New()

		listCopies := arrCtor.New()
		for _, lc := range sp.ListCopies {
			e := objCtor.New()
			e.Set("key", lc.Key)
			e.Set("copies", float64(lc.Copies))
			e.Set("totalRows", float64(lc.TotalRows))
			e.Set("maxRows", lc.MaxRows)
			listCopies.Call("push", e)
		}
		item.Set("listCopies", listCopies)

		recomputes := arrCtor.New()
		for _, rc := range sp.Recomputes {
			e := objCtor.New()
			e.Set("name", rc.Name)
			e.Set("runs", float64(rc.Runs))
			e.Set("totalMs", rc.TotalMs)
			e.Set("maxMs", rc.MaxMs)
			recomputes.Call("push", e)
		}
		item.Set("recomputes", recomputes)
		return item
	}))

	obj.Set("resetScaleProfile", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		ResetScaleProfile()
		return nil
	}))

	obj.Set("mountOverlay", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		MountOverlay(s.sessionCtx)
		return true
	}))

	obj.Set("toggleOverlay", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		return toggleOverlayForSession(s.sessionCtx)
	}))

	obj.Set("help", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		const helpText = "GoWebFrameWerks DevTools v" + devtoolsVersion + "\n" +
			"  __FW_DEVTOOLS__.signals()                         - list reactive signals\n" +
			"  __FW_DEVTOOLS__.stores()                          - list named stores and timelines\n" +
			"  __FW_DEVTOOLS__.timeTravel(name, idx)             - jump a named store to snapshot index\n" +
			"  __FW_DEVTOOLS__.setSignal(key, val)               - update a dev-keyed signal\n" +
			"  __FW_DEVTOOLS__.owners()                          - count active mounted rx.Owners\n" +
			"  __FW_DEVTOOLS__.ownerLifetimes()                  - live owners, cleanups & leak suspects\n" +
			"  __FW_DEVTOOLS__.profiler() / resetProfiler()      - reactive flush/effect profiler\n" +
			"  __FW_DEVTOOLS__.scaleProfile() / resetScaleProfile() - scale hotspots (All copies & slow recomputes)\n" +
			"  __FW_DEVTOOLS__.mountOverlay() / toggleOverlay()  - toggle in-page overlay (Ctrl+Shift+D)\n" +
			"  __FW_DEVTOOLS__.snapshotSignals()                 - serialize dev-keyed signals JSON\n" +
			"  __FW_DEVTOOLS__.restoreSignals(snap)              - restore dev-keyed signals from JSON\n" +
			"  __FW_DEVTOOLS__.causalTrace()                     - recent reactive causal events\n" +
			"  __FW_DEVTOOLS__.perfTrace() / resetPerfTrace()    - read or clear perf ring\n" +
			"  __FW_DEVTOOLS__.perfTracks(enabled?)              - toggle Chrome Performance tracks\n" +
			"  __FW_DEVTOOLS__.traceUpdates(enabled?)            - toggle DOM update flashes\n" +
			"  __FW_DEVTOOLS__.memory()                          - Go heap, GC & Wasm linear memory\n" +
			"  __FW_DEVTOOLS__.inspect($0)                       - inspect reactive owner for element\n" +
			"  __FW_DEVTOOLS__.highlight($0 | null)              - highlight or clear element overlay\n" +
			"  __FW_DEVTOOLS__.lastError()                       - last structured framework error\n" +
			"  __FW_DEVTOOLS__.traceSpan(track,label,ms,detail)  - emit test perf span\n" +
			"  __FW_DEVTOOLS__.traceMarker(track,label,clr,det)  - emit test perf marker"
		if cons := global.Get("console"); isJSObject(cons) {
			if cons.Get("info").Type() == js.TypeFunction {
				safeCall(cons, "info", helpText)
			} else if cons.Get("log").Type() == js.TypeFunction {
				safeCall(cons, "log", helpText)
			}
		}
		return helpText
	}))

	s.mu.Lock()
	s.devtoolsObj = obj
	s.mu.Unlock()
	if isJSObject(s.win) {
		s.win.Set("__FW_DEVTOOLS__", obj)
	}
}

// --- Conversion & DOM Helpers ---

func ownerMetaToJS(global js.Value, meta devhook.OwnerMeta, element js.Value) js.Value {
	objCtor := global.Get("Object")
	arrCtor := global.Get("Array")

	item := objCtor.New()
	item.Set("__fwType", "fw.owner")
	item.Set("id", float64(meta.ID))
	item.Set("name", meta.Name)
	item.Set("parentId", float64(meta.ParentID))
	item.Set("bindCount", meta.BindCount)

	sigs := arrCtor.New()
	for _, k := range meta.Signals {
		sigs.Call("push", k)
	}
	item.Set("signals", sigs)
	if isJSObject(element) {
		item.Set("element", element)
	}
	return item
}

func jsToOwnerMeta(v js.Value) devhook.OwnerMeta {
	meta := devhook.OwnerMeta{
		ID:        uint64(jsNum(v.Get("id"))),
		Name:      jsStr(v.Get("name")),
		ParentID:  uint64(jsNum(v.Get("parentId"))),
		BindCount: int(jsNum(v.Get("bindCount"))),
	}
	sigs := v.Get("signals")
	if isJSObject(sigs) && sigs.Get("length").Type() == js.TypeNumber {
		n := sigs.Length()
		if n > 0 {
			meta.Signals = make([]string, 0, n)
			for i := 0; i < n; i++ {
				meta.Signals = append(meta.Signals, jsStr(sigs.Index(i)))
			}
		}
	}
	return meta
}

func goValToJS(global js.Value, v any) js.Value {
	switch x := v.(type) {
	case nil:
		return js.Null()
	case js.Value:
		return x
	case bool:
		return js.ValueOf(x)
	case string:
		return js.ValueOf(x)
	case int:
		return js.ValueOf(x)
	case int8:
		return js.ValueOf(int(x))
	case int16:
		return js.ValueOf(int(x))
	case int32:
		return js.ValueOf(x)
	case int64:
		return js.ValueOf(float64(x))
	case uint:
		return js.ValueOf(float64(x))
	case uint8:
		return js.ValueOf(int(x))
	case uint16:
		return js.ValueOf(int(x))
	case uint32:
		return js.ValueOf(float64(x))
	case uint64:
		return js.ValueOf(float64(x))
	case float32:
		return js.ValueOf(float64(x))
	case float64:
		return js.ValueOf(x)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return js.Null()
		}
		jsonObj := global.Get("JSON")
		if !isJSObject(jsonObj) {
			return js.Null()
		}
		var out js.Value
		func() {
			defer func() {
				if recover() != nil {
					out = js.Null()
				}
			}()
			out = jsonObj.Call("parse", string(b))
		}()
		return out
	}
}

func jsValToGo(global js.Value, v js.Value) any {
	switch v.Type() {
	case js.TypeString:
		return v.String()
	case js.TypeNumber:
		return v.Float()
	case js.TypeBoolean:
		return v.Bool()
	case js.TypeObject:
		if v.IsNull() {
			return nil
		}
		jsonObj := global.Get("JSON")
		if !isJSObject(jsonObj) {
			return nil
		}
		var raw string
		func() {
			defer func() { _ = recover() }()
			s := jsonObj.Call("stringify", v)
			if s.Type() == js.TypeString {
				raw = s.String()
			}
		}()
		if raw == "" {
			return nil
		}
		var out any
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil
		}
		return out
	default:
		return nil
	}
}

func isJSObject(v js.Value) bool {
	return !v.IsUndefined() && !v.IsNull() && v.Type() == js.TypeObject
}

func isJSWeakMapKey(v js.Value) bool {
	if v.IsUndefined() || v.IsNull() {
		return false
	}
	t := v.Type()
	return t == js.TypeObject || t == js.TypeFunction
}

func jsStr(v js.Value) string {
	if v.IsUndefined() || v.IsNull() {
		return ""
	}
	if v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func jsNum(v js.Value) float64 {
	if v.Type() != js.TypeNumber {
		return 0
	}
	return v.Float()
}

func formatBytesMB(bytes float64) string {
	return strconv.FormatFloat(bytes/(1024*1024), 'f', 2, 64)
}

func removeDOMNode(node js.Value) {
	defer func() { _ = recover() }()
	if !isJSObject(node) {
		return
	}
	if node.Get("remove").Type() == js.TypeFunction {
		node.Call("remove")
		return
	}
	parent := node.Get("parentNode")
	if isJSObject(parent) && parent.Get("removeChild").Type() == js.TypeFunction {
		parent.Call("removeChild", node)
	}
}

func safeCall(target js.Value, method string, args ...any) {
	defer func() { _ = recover() }()
	if !isJSObject(target) || target.Get(method).Type() != js.TypeFunction {
		return
	}
	target.Call(method, args...)
}
