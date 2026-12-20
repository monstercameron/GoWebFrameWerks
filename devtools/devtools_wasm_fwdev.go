//go:build fwdev && js && wasm

package devtools

import (
	"context"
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

// CheckDuplicateIDs schedules a document-wide duplicate-id scan for the next animation frame,
// so removals made by the same DOM turn settle before anything is reported. It reports each
// duplicate id once per dev session and names the conflicting elements.
func CheckDuplicateIDs(doc js.Value) {
	wasmMu.Lock()
	sess := activeSession
	if sess == nil {
		wasmMu.Unlock()
		return
	}
	if sess.idWarner == nil {
		sess.idWarner = NewDuplicateIDWarner()
	}
	warner := sess.idWarner
	wasmMu.Unlock()
	if !isJSObject(doc) {
		return
	}
	win := doc.Get("defaultView")
	if !isJSObject(win) {
		return
	}
	var frame js.Func
	frame = js.FuncOf(func(js.Value, []js.Value) any {
		defer frame.Release()
		scanDuplicateIDs(doc, warner)
		return nil
	})
	if raf := win.Get("requestAnimationFrame"); raf.Type() == js.TypeFunction {
		win.Call("requestAnimationFrame", frame)
		return
	}
	frame.Invoke()
}

// scanDuplicateIDs reads every [id] element in doc and logs one warning per new duplicate.
func scanDuplicateIDs(doc js.Value, warner *DuplicateIDWarner) {
	els := doc.Call("querySelectorAll", "[id]")
	n := els.Length()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = els.Index(i).Get("id").String()
	}
	for _, id := range warner.Check(ids) {
		var tags []string
		for i := range ids {
			if ids[i] == id {
				tags = append(tags, els.Index(i).Get("tagName").String())
			}
		}
		js.Global().Get("console").Call("warn", duplicateIDMessage(id, tags))
	}
}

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
	idWarner     *DuplicateIDWarner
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
