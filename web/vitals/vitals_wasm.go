//go:build js && wasm

package vitals

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type observerHandle struct {
	obs js.Value
	cb  js.Func
}

type listenerHandle struct {
	target js.Value
	event  string
	cb     js.Func
}

func observePlatform(ctx context.Context, onReport func(Metric)) func() {
	var cleanups []func()

	if r, ok := reporterFromContext(ctx); ok {
		cleanups = append(cleanups, r.subscribe(onReport))
	}

	var stopped atomic.Bool
	tracker := newMetricTracker()
	clsAcc := NewCLSAccumulator()
	inpAcc := NewINPAccumulator()

	var stateMu sync.Mutex
	navType := "navigate"
	activationStart := 0.0
	lcpValue := 0.0
	lcpEntries := 0
	hasCLSObserver := false

	emit := func(m Metric, ok bool) {
		if !ok || stopped.Load() {
			return
		}
		onReport(m)
	}

	getNavType := func() string {
		stateMu.Lock()
		nt := navType
		stateMu.Unlock()
		return nt
	}

	getActivationStart := func() float64 {
		stateMu.Lock()
		as := activationStart
		stateMu.Unlock()
		return as
	}

	// Read initial navigation timing if available so navType and activationStart
	// are known before paint/LCP entries arrive.
	if perf, ok := safeGlobal("performance"); ok {
		if entries, ok := safeCall(perf, "getEntriesByType", "navigation"); ok {
			if n := safeLength(entries); n > 0 {
				if nav, ok := safeIndex(entries, 0); ok {
					if nt, ok := safeString(nav, "type"); ok && nt != "" {
						navType = nt
					}
					if as, ok := safeFloat(nav, "activationStart"); ok && !math.IsNaN(as) && as > 0 {
						activationStart = as
					}
				}
			}
		}
	}

	processNavEntries := func(entries js.Value) {
		n := safeLength(entries)
		for i := 0; i < n; i++ {
			entry, ok := safeIndex(entries, i)
			if !ok {
				continue
			}
			stateMu.Lock()
			if nt, ok := safeString(entry, "type"); ok && nt != "" {
				navType = nt
			}
			if as, ok := safeFloat(entry, "activationStart"); ok && !math.IsNaN(as) && as > 0 {
				activationStart = as
			}
			nt := navType
			as := activationStart
			stateMu.Unlock()

			if rs, ok := safeFloat(entry, "responseStart"); ok && !math.IsNaN(rs) {
				ttfb := rs - as
				if ttfb < 0 {
					ttfb = 0
				}
				m, shouldEmit := tracker.prepare(MetricTTFB, ttfb, 1, nt, false)
				emit(m, shouldEmit)
			}
		}
	}

	processPaintEntries := func(entries js.Value) {
		n := safeLength(entries)
		for i := 0; i < n; i++ {
			entry, ok := safeIndex(entries, i)
			if !ok {
				continue
			}
			name, ok := safeString(entry, "name")
			if !ok || name != "first-contentful-paint" {
				continue
			}
			if st, ok := safeFloat(entry, "startTime"); ok && !math.IsNaN(st) {
				fcp := st - getActivationStart()
				if fcp < 0 {
					fcp = 0
				}
				m, shouldEmit := tracker.prepare(MetricFCP, fcp, 1, getNavType(), false)
				emit(m, shouldEmit)
			}
		}
	}

	processLCPEntries := func(entries js.Value) {
		n := safeLength(entries)
		if n == 0 {
			return
		}
		var latestVal float64
		var count int
		var nt string
		updated := false

		as := getActivationStart()
		stateMu.Lock()
		for i := 0; i < n; i++ {
			entry, ok := safeIndex(entries, i)
			if !ok {
				continue
			}
			st, ok := safeFloat(entry, "startTime")
			if !ok || math.IsNaN(st) {
				continue
			}
			v := st - as
			if v < 0 {
				v = 0
			}
			lcpValue = v
			lcpEntries++
			updated = true
		}
		latestVal = lcpValue
		count = lcpEntries
		nt = navType
		stateMu.Unlock()

		if updated {
			m, shouldEmit := tracker.prepare(MetricLCP, latestVal, count, nt, false)
			emit(m, shouldEmit)
		}
	}

	processCLSEntries := func(entries js.Value) {
		n := safeLength(entries)
		updated := false
		for i := 0; i < n; i++ {
			entry, ok := safeIndex(entries, i)
			if !ok {
				continue
			}
			val, okVal := safeFloat(entry, "value")
			st, okTime := safeFloat(entry, "startTime")
			if !okVal || !okTime {
				continue
			}
			hadRecent, _ := safeBool(entry, "hadRecentInput")
			if clsAcc.Add(val, st, hadRecent) {
				updated = true
			}
		}
		if updated {
			m, shouldEmit := tracker.prepare(MetricCLS, clsAcc.Value(), clsAcc.Entries(), getNavType(), false)
			emit(m, shouldEmit)
		}
	}

	processEventEntries := func(entries js.Value) {
		n := safeLength(entries)
		updated := false
		for i := 0; i < n; i++ {
			entry, ok := safeIndex(entries, i)
			if !ok {
				continue
			}
			idFloat, okID := safeFloat(entry, "interactionId")
			dur, okDur := safeFloat(entry, "duration")
			if !okID || !okDur || math.IsNaN(idFloat) || idFloat <= 0 {
				continue
			}
			if inpAcc.Add(uint64(idFloat), dur) {
				updated = true
			}
		}
		if updated {
			m, shouldEmit := tracker.prepare(MetricINP, inpAcc.Value(), inpAcc.Count(), getNavType(), false)
			emit(m, shouldEmit)
		}
	}

	var observers []observerHandle
	var lcpObs, clsObs, inpObs js.Value

	attachObserver := func(entryType string, extraOpts map[string]any, handler func(js.Value)) (js.Value, bool) {
		ctor, ok := safeGlobal("PerformanceObserver")
		if !ok || ctor.Type() != js.TypeFunction {
			return js.Undefined(), false
		}
		opts, ok := safeNewObject()
		if !ok {
			return js.Undefined(), false
		}
		if !safeSetProp(opts, "type", entryType) || !safeSetProp(opts, "buffered", true) {
			return js.Undefined(), false
		}
		for k, v := range extraOpts {
			if !safeSetProp(opts, k, v) {
				return js.Undefined(), false
			}
		}

		cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if stopped.Load() || len(args) == 0 {
				return nil
			}
			if list, ok := safeCall(args[0], "getEntries"); ok {
				handler(list)
			}
			return nil
		})

		obs, ok := safeNew(ctor, cb)
		if !ok {
			cb.Release()
			return js.Undefined(), false
		}
		if _, ok := safeCall(obs, "observe", opts); !ok {
			safeCall(obs, "disconnect")
			cb.Release()
			return js.Undefined(), false
		}
		observers = append(observers, observerHandle{obs: obs, cb: cb})
		return obs, true
	}

	if _, ok := attachObserver("navigation", nil, processNavEntries); !ok {
		// Fallback for browsers that do not support buffered navigation observer.
		if perf, ok := safeGlobal("performance"); ok {
			if entries, ok := safeCall(perf, "getEntriesByType", "navigation"); ok {
				processNavEntries(entries)
			}
		}
	}
	attachObserver("paint", nil, processPaintEntries)
	if obs, ok := attachObserver("largest-contentful-paint", nil, processLCPEntries); ok {
		lcpObs = obs
	}
	if obs, ok := attachObserver("layout-shift", nil, processCLSEntries); ok {
		clsObs = obs
		hasCLSObserver = true
	}
	if obs, ok := attachObserver("event", map[string]any{"durationThreshold": 40}, processEventEntries); ok {
		inpObs = obs
	}

	flush := func() {
		if stopped.Load() {
			return
		}
		if !lcpObs.IsUndefined() && !lcpObs.IsNull() {
			if recs, ok := safeCall(lcpObs, "takeRecords"); ok {
				processLCPEntries(recs)
			}
		}
		if !clsObs.IsUndefined() && !clsObs.IsNull() {
			if recs, ok := safeCall(clsObs, "takeRecords"); ok {
				processCLSEntries(recs)
			}
		}
		if !inpObs.IsUndefined() && !inpObs.IsNull() {
			if recs, ok := safeCall(inpObs, "takeRecords"); ok {
				processEventEntries(recs)
			}
		}

		stateMu.Lock()
		curLCP := lcpValue
		curLCPEntries := lcpEntries
		nt := navType
		clsSupported := hasCLSObserver
		stateMu.Unlock()

		if curLCPEntries > 0 {
			m, ok := tracker.prepare(MetricLCP, curLCP, curLCPEntries, nt, true)
			emit(m, ok)
		}
		if clsSupported {
			m, ok := tracker.prepare(MetricCLS, clsAcc.Value(), clsAcc.Entries(), nt, true)
			emit(m, ok)
		}
		if inpAcc.Count() > 0 {
			m, ok := tracker.prepare(MetricINP, inpAcc.Value(), inpAcc.Count(), nt, true)
			emit(m, ok)
		}
	}

	var listeners []listenerHandle

	if doc, ok := safeGlobal("document"); ok {
		if hasFunc(doc, "addEventListener") {
			onVis := js.FuncOf(func(_ js.Value, _ []js.Value) any {
				if stopped.Load() {
					return nil
				}
				if vis, ok := safeString(doc, "visibilityState"); ok && vis == "hidden" {
					flush()
				}
				return nil
			})
			if _, ok := safeCall(doc, "addEventListener", "visibilitychange", onVis); ok {
				listeners = append(listeners, listenerHandle{target: doc, event: "visibilitychange", cb: onVis})
			} else {
				onVis.Release()
			}
		}
	}

	if win, ok := safeWindow(); ok && hasFunc(win, "addEventListener") {
		onHide := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			if !stopped.Load() {
				flush()
			}
			return nil
		})
		if _, ok := safeCall(win, "addEventListener", "pagehide", onHide); ok {
			listeners = append(listeners, listenerHandle{target: win, event: "pagehide", cb: onHide})
		} else {
			onHide.Release()
		}
	}

	cleanups = append(cleanups, func() {
		stopped.Store(true)
		for _, l := range listeners {
			safeCall(l.target, "removeEventListener", l.event, l.cb)
			l.cb.Release()
		}
		for _, h := range observers {
			safeCall(h.obs, "disconnect")
			h.cb.Release()
		}
	})

	return bindCleanup(ctx, func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	})
}

func safeGlobal(prop string) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	raw, err := interop.SafeGet(nil, prop)
	if err != nil {
		return js.Undefined(), false
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}

func safeWindow() (js.Value, bool) {
	if win, ok := safeGlobal("window"); ok {
		return win, true
	}
	if self, ok := safeGlobal("self"); ok {
		return self, true
	}
	return js.Undefined(), false
}

func safeProp(target js.Value, prop string) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), false
	}
	raw, err := interop.SafeGet(target, prop)
	if err != nil {
		return js.Undefined(), false
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}

func hasFunc(target js.Value, prop string) bool {
	fn, ok := safeProp(target, prop)
	return ok && fn.Type() == js.TypeFunction
}

func safeCall(target js.Value, method string, args ...any) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if !hasFunc(target, method) {
		return js.Undefined(), false
	}
	return target.Call(method, args...), true
}

func safeNew(ctor js.Value, args ...any) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if ctor.IsUndefined() || ctor.IsNull() || ctor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	return ctor.New(args...), true
}

func safeNewObject() (js.Value, bool) {
	ctor, ok := safeGlobal("Object")
	if !ok {
		return js.Undefined(), false
	}
	return safeNew(ctor)
}

func safeSetProp(target js.Value, prop string, value any) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return interop.SafeSet(target, prop, value) == nil
}

func safeFloat(target js.Value, prop string) (float64, bool) {
	v, ok := safeProp(target, prop)
	if !ok || v.Type() != js.TypeNumber {
		return 0, false
	}
	return v.Float(), true
}

func safeString(target js.Value, prop string) (string, bool) {
	v, ok := safeProp(target, prop)
	if !ok || v.Type() != js.TypeString {
		return "", false
	}
	return v.String(), true
}

func safeBool(target js.Value, prop string) (bool, bool) {
	v, ok := safeProp(target, prop)
	if !ok || v.Type() != js.TypeBoolean {
		return false, false
	}
	return v.Bool(), true
}

func safeLength(arr js.Value) (n int) {
	defer func() {
		if recover() != nil {
			n = 0
		}
	}()
	if arr.IsUndefined() || arr.IsNull() {
		return 0
	}
	if lv, ok := safeFloat(arr, "length"); ok && !math.IsNaN(lv) && lv >= 0 {
		return int(lv)
	}
	return 0
}

func safeIndex(arr js.Value, i int) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if arr.IsUndefined() || arr.IsNull() || i < 0 {
		return js.Undefined(), false
	}
	v := arr.Index(i)
	if v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}
