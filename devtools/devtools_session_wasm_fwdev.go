//go:build fwdev && js && wasm

package devtools

import (
	"context"
	"runtime"
	"strconv"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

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
