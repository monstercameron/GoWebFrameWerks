//go:build fwdev && js && wasm

package devtools

import (
	"encoding/json"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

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
	s.installComponentAPI(obj)
	s.installStylesAPI(obj)

	obj.Set("signals", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		sigs := Signals()
		arr := arrCtor.New()
		for _, sig := range sigs {
			item := objCtor.New()
			item.Set("__fwType", "fw.signal")
			item.Set("key", sig.Key)
			item.Set("typeTag", sig.TypeTag)
			item.Set("auto", sig.Auto)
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
			"  __FW_DEVTOOLS__.components()                      - component tree (name, source line, key, owner ID)\n" +
			"  __FW_DEVTOOLS__.component(ownerId)                - one component: signals read, effects\n" +
			"  __FW_DEVTOOLS__.styleSources()                    - hashed classes and global rules with their Go source\n" +
			"  __FW_DEVTOOLS__.inspect($0)                       - inspect reactive owner for element\n" +
			"  __FW_DEVTOOLS__.highlight($0 | null)              - highlight or clear element overlay\n" +
			"  __FW_DEVTOOLS__.lastError()                       - last structured framework error\n" +
			"  __FW_DEVTOOLS__.breaks() / breakPoints()          - stored Break snapshots and break point settings\n" +
			"  __FW_DEVTOOLS__.configureBreak({label,mode,condition,hitLimit}) - set a break point off|record|pause\n" +
			"  __FW_DEVTOOLS__.probes.enable(\"cart.*\") / disable() / read(label,since) - logpoints\n" +
			"  __FW_DEVTOOLS__.stack()                           - all goroutine stacks\n" +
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

	s.installBreakAPI(obj)

	s.mu.Lock()
	s.devtoolsObj = obj
	s.mu.Unlock()
	if isJSObject(s.win) {
		s.win.Set("__FW_DEVTOOLS__", obj)
	}
}
