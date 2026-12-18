//go:build fwdev

package devhook

import (
	"strconv"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestSignalRegistry(t *testing.T) {
	t.Cleanup(func() {
		UnregisterSignal("count")
		UnregisterSignal("name")
	})

	if !Enabled {
		t.Fatalf("Enabled = false under fwdev build, want true")
	}

	// Empty keys must be ignored cleanly.
	RegisterSignal("", func() any { return 1 }, func(any) bool { return true }, "int")
	UnregisterSignal("")
	if got := len(Signals()); got != 0 {
		t.Fatalf("len(Signals()) = %d after empty-key register, want 0", got)
	}

	count := 10
	RegisterSignal("count",
		func() any { return count },
		func(v any) bool {
			n, ok := v.(int)
			if !ok {
				return false
			}
			count = n
			return true
		},
		"int",
	)

	name := "alpha"
	RegisterSignal("name",
		func() any { return name },
		func(v any) bool {
			s, ok := v.(string)
			if !ok {
				return false
			}
			name = s
			return true
		},
		"string",
	)

	entries := Signals()
	if len(entries) != 2 {
		t.Fatalf("len(Signals()) = %d, want 2", len(entries))
	}

	byKey := make(map[string]SignalEntry, len(entries))
	for _, e := range entries {
		byKey[e.Key] = e
	}

	if got := byKey["count"].TypeTag; got != "int" {
		t.Errorf("count TypeTag = %q, want %q", got, "int")
	}
	if got := byKey["count"].Get(); got != 10 {
		t.Errorf("count.Get() = %v, want 10", got)
	}
	if !byKey["count"].Set(42) || count != 42 {
		t.Errorf("count.Set(42) failed, count = %d", count)
	}
	// Type mismatch must be rejected by the cell setter without mutating state.
	if byKey["count"].Set("wrong-type") || count != 42 {
		t.Errorf("count.Set(wrong-type) succeeded unexpectedly, count = %d", count)
	}

	// Overwrite existing key.
	RegisterSignal("count", func() any { return 99 }, func(any) bool { return false }, "int64")
	for _, e := range Signals() {
		if e.Key == "count" && (e.TypeTag != "int64" || e.Get() != 99) {
			t.Errorf("overwritten entry = (%q, %v), want (int64, 99)", e.TypeTag, e.Get())
		}
	}

	UnregisterSignal("count")
	if got := len(Signals()); got != 1 {
		t.Fatalf("len(Signals()) after unregister = %d, want 1", got)
	}
	if got := Signals()[0].Key; got != "name" {
		t.Errorf("remaining signal key = %q, want %q", got, "name")
	}
}

func TestCausalRingBuffer(t *testing.T) {
	t.Cleanup(ResetCausal)
	ResetCausal()

	if snap := CausalSnapshot(); snap != nil {
		t.Fatalf("CausalSnapshot() after reset = %v, want nil", snap)
	}

	// Partial fill (< 16).
	for i := 0; i < 5; i++ {
		RecordCausal(CausalEvent{Kind: "set", Target: "sig", Detail: strconv.Itoa(i)})
	}
	snap := CausalSnapshot()
	if len(snap) != 5 {
		t.Fatalf("len(CausalSnapshot()) = %d, want 5", len(snap))
	}
	for i, ev := range snap {
		if ev.Detail != strconv.Itoa(i) {
			t.Errorf("snap[%d].Detail = %q, want %d", i, ev.Detail, i)
		}
	}

	// Wrap-around past causalRingSize (16): total 25 events -> oldest 9 evicted, 9..24 remain.
	ResetCausal()
	for i := 0; i < 25; i++ {
		RecordCausal(CausalEvent{Kind: "flush", Target: "eff", Detail: strconv.Itoa(i)})
	}
	snap = CausalSnapshot()
	if len(snap) != causalRingSize {
		t.Fatalf("len(CausalSnapshot()) after wrap = %d, want %d", len(snap), causalRingSize)
	}
	for i, ev := range snap {
		want := strconv.Itoa(i + (25 - causalRingSize))
		if ev.Detail != want {
			t.Errorf("wrapped snap[%d].Detail = %q, want %q", i, ev.Detail, want)
		}
	}

	// Reset clears ring buffer cleanly.
	ResetCausal()
	if snap := CausalSnapshot(); snap != nil {
		t.Fatalf("CausalSnapshot() after second reset = %v, want nil", snap)
	}
}

func TestConcurrentDevHook(t *testing.T) {
	t.Cleanup(func() {
		ResetCausal()
		ResetPerfTrace()
		ResetScaleProfile()
		ResetOwnerLifetimes()
		UnregisterSignal("concurrent")
	})

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				RegisterSignal("concurrent", func() any { return id }, func(any) bool { return true }, "int")
				_ = Signals()
				RecordCausal(CausalEvent{Kind: "tick", Target: "concurrent", Detail: strconv.Itoa(i)})
				_ = CausalSnapshot()
				start := NowMs()
				TraceSpan("Render", "node", "primary", start, strconv.Itoa(i))
				TraceMarker("GC", "mark", "error", strconv.Itoa(id))
				_ = PerfTraceSnapshot()
				RecordListCopy("list-"+strconv.Itoa(id), i+1)
				RecordRecompute("comp#"+strconv.Itoa(id), float64(i)+0.5)
				_ = ScaleProfileSnapshot()
				oid := uint64(id*100 + i + 1)
				RecordOwnerCreate(oid, 0, "owner-"+strconv.Itoa(id))
				RecordOwnerCleanup(oid, "site")
				_ = OwnerLifetimes()
				RecordOwnerDispose(oid)
			}
		}(g)
	}
	wg.Wait()
}

func TestSignalSnapshotRestore(t *testing.T) {
	t.Cleanup(func() {
		UnregisterSignal("label")
		UnregisterSignal("changed")
	})

	label := "initial"
	RegisterSignal("label",
		func() any { return label },
		func(v any) bool {
			s, ok := v.(string)
			if !ok {
				return false
			}
			label = s
			return true
		},
		"string",
	)
	changed := "old"
	RegisterSignal("changed",
		func() any { return changed },
		func(v any) bool {
			s, ok := v.(string)
			if !ok {
				return false
			}
			changed = s
			return true
		},
		"v1",
	)

	snap := SnapshotSignalsJSON()
	if len(snap) == 0 {
		t.Fatalf("SnapshotSignalsJSON() returned empty bytes")
	}

	// Reset local values and simulate schema fingerprint bump on "changed".
	label = "reset"
	changed = "reset"
	RegisterSignal("changed",
		func() any { return changed },
		func(v any) bool {
			s, ok := v.(string)
			if !ok {
				return false
			}
			changed = s
			return true
		},
		"v2",
	)

	if n := RestoreSignalsJSON([]byte("{invalid")); n != 0 {
		t.Fatalf("RestoreSignalsJSON(invalid) = %d, want 0", n)
	}
	if n := RestoreSignalsJSON(snap); n != 1 {
		t.Fatalf("RestoreSignalsJSON(snap) = %d, want 1", n)
	}
	if label != "initial" {
		t.Fatalf("label = %q, want %q", label, "initial")
	}
	if changed != "reset" {
		t.Fatalf("changed = %q, want %q (fingerprint mismatch should skip)", changed, "reset")
	}
}

func TestSignalSnapshotRestoreTypedValues(t *testing.T) {
	type profile struct {
		Name  string `json:"name"`
		Score int    `json:"score"`
	}

	keys := []string{"t_int", "t_int64", "t_slice", "t_struct", "t_nil_any"}
	t.Cleanup(func() {
		for _, k := range keys {
			UnregisterSignal(k)
		}
	})

	var intVal int = 42
	var int64Val int64 = 9000000001
	var sliceVal []string = []string{"alpha", "beta"}
	var structVal = profile{Name: "Ada", Score: 99}
	var anyVal any = "hello-any"

	RegisterSignal("t_int",
		func() any { return intVal },
		func(v any) bool {
			n, ok := v.(int)
			if ok {
				intVal = n
			}
			return ok
		},
		"",
	)
	RegisterSignal("t_int64",
		func() any { return int64Val },
		func(v any) bool {
			n, ok := v.(int64)
			if ok {
				int64Val = n
			}
			return ok
		},
		"",
	)
	RegisterSignal("t_slice",
		func() any { return sliceVal },
		func(v any) bool {
			s, ok := v.([]string)
			if ok {
				sliceVal = s
			}
			return ok
		},
		"",
	)
	RegisterSignal("t_struct",
		func() any { return structVal },
		func(v any) bool {
			p, ok := v.(profile)
			if ok {
				structVal = p
			}
			return ok
		},
		"",
	)
	RegisterSignal("t_nil_any",
		func() any { return anyVal },
		func(v any) bool { anyVal = v; return true },
		"",
	)

	snap := SnapshotSignalsJSON()
	if len(snap) == 0 {
		t.Fatalf("SnapshotSignalsJSON() returned empty bytes")
	}

	// Reset all signals (including untyped nil for t_nil_any and typed nil slice for t_slice).
	intVal = 0
	int64Val = 0
	sliceVal = nil
	structVal = profile{}
	anyVal = nil

	if n := RestoreSignalsJSON(snap); n != 5 {
		t.Fatalf("RestoreSignalsJSON(snap) = %d, want 5", n)
	}
	if intVal != 42 {
		t.Fatalf("intVal = %d, want 42", intVal)
	}
	if int64Val != 9000000001 {
		t.Fatalf("int64Val = %d, want 9000000001", int64Val)
	}
	if len(sliceVal) != 2 || sliceVal[0] != "alpha" || sliceVal[1] != "beta" {
		t.Fatalf("sliceVal = %#v, want []string{\"alpha\", \"beta\"}", sliceVal)
	}
	if structVal != (profile{Name: "Ada", Score: 99}) {
		t.Fatalf("structVal = %+v, want {Name:Ada Score:99}", structVal)
	}
	if anyVal != "hello-any" {
		t.Fatalf("anyVal = %#v, want \"hello-any\"", anyVal)
	}
}

func TestEventDispatchGuard(t *testing.T) {
	t.Cleanup(func() {
		for InEventDispatch() {
			LeaveEventDispatch()
		}
	})

	if InEventDispatch() {
		t.Fatalf("initial InEventDispatch() = true, want false")
	}

	// Extra LeaveEventDispatch must clamp cleanly at 0 without underflow.
	LeaveEventDispatch()
	if InEventDispatch() {
		t.Fatalf("InEventDispatch() after stray Leave = true, want false")
	}

	// Outside event dispatch, AssertNotInEventDispatch must not panic.
	AssertNotInEventDispatch("fetch")

	// Nested Enter / Leave tracking.
	EnterEventDispatch()
	if !InEventDispatch() {
		t.Fatalf("InEventDispatch() after Enter = false, want true")
	}
	EnterEventDispatch()
	if !InEventDispatch() {
		t.Fatalf("InEventDispatch() after nested Enter = false, want true")
	}

	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		AssertNotInEventDispatch("rpc.CallSync")
	}()
	if recovered == nil {
		t.Fatalf("AssertNotInEventDispatch inside event dispatch did not panic")
	}
	err, ok := recovered.(error)
	if !ok {
		t.Fatalf("recovered panic = %T (%v), want error", recovered, recovered)
	}
	code, hasCode := errcode.CodeOf(err)
	if !hasCode || code != errcode.Code("FW-APP-BLOCKING-HANDLER") {
		t.Fatalf("panic code = (%q, %v), want FW-APP-BLOCKING-HANDLER", code, hasCode)
	}

	LeaveEventDispatch()
	if !InEventDispatch() {
		t.Fatalf("InEventDispatch() after outer-1 Leave = false, want true")
	}
	LeaveEventDispatch()
	if InEventDispatch() {
		t.Fatalf("InEventDispatch() after balanced Leaves = true, want false")
	}

	AssertNotInEventDispatch("fetch")
}

func TestPerfTraceAndHooks(t *testing.T) {
	t.Cleanup(func() {
		SetNowMsHook(nil)
		SetPerfHook(nil)
		ResetPerfTrace()
	})
	ResetPerfTrace()

	if snap := PerfTraceSnapshot(); snap != nil {
		t.Fatalf("PerfTraceSnapshot() after reset = %v, want nil", snap)
	}

	// Default monotonic clock returns >= 0.
	if got := NowMs(); got < 0 {
		t.Fatalf("default NowMs() = %v, want >= 0", got)
	}

	// Custom clock hook.
	now := 10.5
	SetNowMsHook(func() float64 { return now })
	if got := NowMs(); got != 10.5 {
		t.Fatalf("NowMs() with hook = %v, want 10.5", got)
	}

	var hooked []PerfSpan
	SetPerfHook(func(s PerfSpan) {
		// Re-entrantly reading snapshot verifies hook is called outside the mutex.
		_ = PerfTraceSnapshot()
		hooked = append(hooked, s)
	})

	// Normal span.
	now = 25.0
	TraceSpan("Render", "mount", "primary", 10.5, "App")

	// Clamped span (startMs > NowMs).
	now = 20.0
	TraceSpan("Render", "clamped", "secondary", 30.0, "clock-skew")

	// Instantaneous marker.
	now = 42.25
	TraceMarker("Go GC", "GC #1", "error", "pause=120us")

	snap := PerfTraceSnapshot()
	if len(snap) != 3 {
		t.Fatalf("len(PerfTraceSnapshot()) = %d, want 3", len(snap))
	}
	if len(hooked) != 3 {
		t.Fatalf("len(hooked) = %d, want 3", len(hooked))
	}

	if snap[0].Track != "Render" || snap[0].Label != "mount" || snap[0].StartMs != 10.5 || snap[0].EndMs != 25.0 || snap[0].Marker {
		t.Errorf("snap[0] = %+v, unexpected", snap[0])
	}
	if snap[1].StartMs != 30.0 || snap[1].EndMs != 30.0 || snap[1].Marker {
		t.Errorf("snap[1] (clamped) = %+v, want StartMs=30 EndMs=30 Marker=false", snap[1])
	}
	if snap[2].Track != "Go GC" || snap[2].Label != "GC #1" || snap[2].StartMs != 42.25 || snap[2].EndMs != 42.25 || !snap[2].Marker {
		t.Errorf("snap[2] (marker) = %+v, unexpected", snap[2])
	}

	// Ring wraparound past 128 spans (record 160 -> oldest 32 evicted, 32..159 remain).
	SetPerfHook(nil)
	ResetPerfTrace()
	const total = 160
	for i := 0; i < total; i++ {
		now = float64(i + 1)
		TraceSpan("Batch", strconv.Itoa(i), "primary", float64(i), "")
	}
	snap = PerfTraceSnapshot()
	if len(snap) != perfRingSize {
		t.Fatalf("len(PerfTraceSnapshot()) after wrap = %d, want %d", len(snap), perfRingSize)
	}
	for i, sp := range snap {
		want := strconv.Itoa(i + (total - perfRingSize))
		if sp.Label != want {
			t.Fatalf("wrapped snap[%d].Label = %q, want %q", i, sp.Label, want)
		}
	}

	ResetPerfTrace()
	if snap := PerfTraceSnapshot(); snap != nil {
		t.Fatalf("PerfTraceSnapshot() after ResetPerfTrace = %v, want nil", snap)
	}
}

func TestDOMFlashHook(t *testing.T) {
	t.Cleanup(func() { SetDOMFlashHook(nil) })

	// No hook set must be safe.
	NotifyDOMUpdate("node-0", "noop")

	var gotEl any
	var gotLabel string
	SetDOMFlashHook(func(el any, label string) {
		gotEl = el
		gotLabel = label
	})
	NotifyDOMUpdate("div#app", "text")
	if gotEl != "div#app" || gotLabel != "text" {
		t.Fatalf("flash hook got (%v, %q), want (div#app, text)", gotEl, gotLabel)
	}
}

func TestOwnerDOMFallbackAndHooks(t *testing.T) {
	type fakeNode struct{ id int }
	nodeA := &fakeNode{id: 1}
	nodeB := &fakeNode{id: 2}

	t.Cleanup(func() {
		SetOwnerDOMHooks(nil, nil, nil)
		UnregisterOwnerDOM(nodeA)
		UnregisterOwnerDOM(nodeB)
	})

	// Fallback map with comparable pointer keys.
	sigs := []string{"count", "name"}
	RegisterOwnerDOM(nodeA, OwnerMeta{ID: 7, Name: "Counter", ParentID: 1, Signals: sigs, BindCount: 3})
	sigs[0] = "mutated" // verify defensive copy

	meta, ok := LookupOwnerDOM(nodeA)
	if !ok || meta.ID != 7 || meta.Name != "Counter" || meta.ParentID != 1 || meta.BindCount != 3 {
		t.Fatalf("LookupOwnerDOM(nodeA) = (%+v, %v), want Counter #7", meta, ok)
	}
	if len(meta.Signals) != 2 || meta.Signals[0] != "count" {
		t.Fatalf("meta.Signals = %v, want [count name]", meta.Signals)
	}

	if _, ok := LookupOwnerDOM(nodeB); ok {
		t.Fatalf("LookupOwnerDOM(unregistered) = true, want false")
	}

	// Nil and non-comparable keys (slice, map) must never panic.
	RegisterOwnerDOM(nil, OwnerMeta{ID: 1, Name: "nil"})
	if _, ok := LookupOwnerDOM(nil); ok {
		t.Fatalf("LookupOwnerDOM(nil) = true, want false")
	}
	UnregisterOwnerDOM(nil)

	nonComparableSlice := []int{1, 2, 3}
	RegisterOwnerDOM(nonComparableSlice, OwnerMeta{ID: 2, Name: "slice"})
	if _, ok := LookupOwnerDOM(nonComparableSlice); ok {
		t.Fatalf("LookupOwnerDOM(slice) = true, want false")
	}
	UnregisterOwnerDOM(nonComparableSlice)

	nonComparableMap := map[string]int{"a": 1}
	RegisterOwnerDOM(nonComparableMap, OwnerMeta{ID: 3, Name: "map"})
	if _, ok := LookupOwnerDOM(nonComparableMap); ok {
		t.Fatalf("LookupOwnerDOM(map) = true, want false")
	}
	UnregisterOwnerDOM(nonComparableMap)

	UnregisterOwnerDOM(nodeA)
	if _, ok := LookupOwnerDOM(nodeA); ok {
		t.Fatalf("LookupOwnerDOM(nodeA) after Unregister = true, want false")
	}

	// Custom hooks (simulating JS WeakMap on wasm).
	backing := make(map[any]OwnerMeta)
	regCalls, unregCalls, lookupCalls := 0, 0, 0
	SetOwnerDOMHooks(
		func(el any, m OwnerMeta) {
			regCalls++
			backing[el] = m
		},
		func(el any) {
			unregCalls++
			delete(backing, el)
		},
		func(el any) (OwnerMeta, bool) {
			lookupCalls++
			m, found := backing[el]
			return m, found
		},
	)

	RegisterOwnerDOM(nodeB, OwnerMeta{ID: 99, Name: "Sidebar", BindCount: 5})
	got, ok := LookupOwnerDOM(nodeB)
	if !ok || got.ID != 99 || got.Name != "Sidebar" {
		t.Fatalf("hooked LookupOwnerDOM(nodeB) = (%+v, %v), want Sidebar #99", got, ok)
	}
	UnregisterOwnerDOM(nodeB)
	if _, ok := LookupOwnerDOM(nodeB); ok {
		t.Fatalf("hooked LookupOwnerDOM(nodeB) after Unregister = true, want false")
	}
	if regCalls != 1 || unregCalls != 1 || lookupCalls != 2 {
		t.Fatalf("hook call counts = (%d, %d, %d), want (1, 1, 2)", regCalls, unregCalls, lookupCalls)
	}
}

func TestScaleProfileRecordingAndBounds(t *testing.T) {
	t.Cleanup(ResetScaleProfile)
	ResetScaleProfile()

	if snap := ScaleProfileSnapshot(); len(snap.ListCopies) != 0 || len(snap.Recomputes) != 0 {
		t.Fatalf("ScaleProfileSnapshot() after reset = %+v, want empty", snap)
	}

	RecordListCopy("", 10)
	RecordListCopy("orders", 50)
	RecordListCopy("orders", 120)
	RecordListCopy("small", -5)

	RecordRecompute("fast", 0.75)
	RecordRecompute("slow", 4.5)
	RecordRecompute("slow", 2.0)
	RecordRecompute("", -1.0)

	snap := ScaleProfileSnapshot()
	if len(snap.ListCopies) != 3 {
		t.Fatalf("len(ListCopies) = %d, want 3 (%+v)", len(snap.ListCopies), snap.ListCopies)
	}
	if snap.ListCopies[0] != (ListCopyStat{Key: "orders", Copies: 2, TotalRows: 170, MaxRows: 120}) {
		t.Fatalf("ListCopies[0] = %+v, want orders(2, 170, 120)", snap.ListCopies[0])
	}
	if snap.ListCopies[1] != (ListCopyStat{Key: "(unnamed KeyedList)", Copies: 1, TotalRows: 10, MaxRows: 10}) {
		t.Fatalf("ListCopies[1] = %+v, want (unnamed KeyedList)(1, 10, 10)", snap.ListCopies[1])
	}
	if snap.ListCopies[2] != (ListCopyStat{Key: "small", Copies: 1, TotalRows: 0, MaxRows: 0}) {
		t.Fatalf("ListCopies[2] = %+v, want small(1, 0, 0)", snap.ListCopies[2])
	}

	if len(snap.Recomputes) != 3 {
		t.Fatalf("len(Recomputes) = %d, want 3 (%+v)", len(snap.Recomputes), snap.Recomputes)
	}
	if snap.Recomputes[0] != (RecomputeStat{Name: "slow", Runs: 2, TotalMs: 6.5, MaxMs: 4.5}) {
		t.Fatalf("Recomputes[0] = %+v, want slow(2, 6.5, 4.5)", snap.Recomputes[0])
	}
	if snap.Recomputes[1].Name != "fast" || snap.Recomputes[1].MaxMs != 0.75 {
		t.Fatalf("Recomputes[1] = %+v, want fast(0.75)", snap.Recomputes[1])
	}
	if snap.Recomputes[2].Name != "(unnamed comp)" || snap.Recomputes[2].MaxMs != 0 {
		t.Fatalf("Recomputes[2] = %+v, want (unnamed comp)(0)", snap.Recomputes[2])
	}

	// Verify bounded map caps (128 list keys, 256 recompute entries).
	ResetScaleProfile()
	for i := 0; i < maxScaleListCopyKeys+32; i++ {
		RecordListCopy("list-"+strconv.Itoa(i), i+1)
	}
	for i := 0; i < maxScaleRecomputeKeys+32; i++ {
		RecordRecompute("comp#"+strconv.Itoa(i), float64(i)+0.5)
	}
	bounded := ScaleProfileSnapshot()
	if len(bounded.ListCopies) != maxScaleListCopyKeys {
		t.Fatalf("len(ListCopies) = %d, want cap %d", len(bounded.ListCopies), maxScaleListCopyKeys)
	}
	if len(bounded.Recomputes) != maxScaleRecomputeKeys {
		t.Fatalf("len(Recomputes) = %d, want cap %d", len(bounded.Recomputes), maxScaleRecomputeKeys)
	}

	ResetScaleProfile()
	if after := ScaleProfileSnapshot(); len(after.ListCopies) != 0 || len(after.Recomputes) != 0 {
		t.Fatalf("ScaleProfileSnapshot() after second reset = %+v, want empty", after)
	}
}

func TestOwnerLifetimesAndLeakDetection(t *testing.T) {
	t.Cleanup(func() {
		ResetOwnerLifetimes()
		SetNowMsHook(nil)
	})
	ResetOwnerLifetimes()

	if got := OwnerLifetimes(); got != nil {
		t.Fatalf("OwnerLifetimes() after reset = %+v, want nil", got)
	}

	now := 100.0
	SetNowMsHook(func() float64 { return now })

	// Create root owner #1 and three sibling children #10, #11, #12.
	RecordOwnerCreate(1, 0, "AppRoot")
	now = 150.0
	RecordOwnerCreate(10, 1, "RowA")
	RecordOwnerCreate(11, 1, "RowB")
	RecordOwnerCreate(12, 1, "RowLeak")

	// Register cleanups: RowA=1, RowB=1, RowLeak=8 (sibling outlier: 8 >= 3*1 and delta >= 4).
	RecordOwnerCleanup(10, "rowA:sub")
	RecordOwnerCleanup(11, "rowB:sub")
	for i := 0; i < 8; i++ {
		RecordOwnerCleanup(12, "rowLeak:listener#"+strconv.Itoa(i))
	}

	// Create owner #20 hitting the hard leak threshold (>= 16).
	RecordOwnerCreate(20, 0, "HeavyOwner")
	for i := 0; i < leakCleanupThreshold+4; i++ {
		RecordOwnerCleanup(20, "heavy:cb#"+strconv.Itoa(i))
	}

	// Auto-create via RecordOwnerCleanup for unknown owner #30 (zero ID ignored).
	RecordOwnerCleanup(0, "ignored")
	RecordOwnerCleanup(30, "orphan:cb")

	// Advance clock to verify AgeMS calculation.
	now = 450.0
	snap := OwnerLifetimes()
	if len(snap) != 6 {
		t.Fatalf("len(OwnerLifetimes()) = %d, want 6 (%+v)", len(snap), snap)
	}

	// Sorted order: LeakSuspect first, then CleanupCount descending.
	if snap[0].OwnerID != 20 || !snap[0].LeakSuspect || snap[0].CleanupCount != leakCleanupThreshold+4 {
		t.Fatalf("snap[0] = %+v, want HeavyOwner #20 leak suspect with %d cleanups", snap[0], leakCleanupThreshold+4)
	}
	if snap[0].AgeMS != 300 {
		t.Fatalf("snap[0].AgeMS = %d, want 300", snap[0].AgeMS)
	}
	if snap[1].OwnerID != 12 || !snap[1].LeakSuspect || snap[1].CleanupCount != 8 {
		t.Fatalf("snap[1] = %+v, want RowLeak #12 sibling-outlier leak suspect with 8 cleanups", snap[1])
	}

	byID := make(map[uint64]OwnerLifetimeInfo, len(snap))
	for _, info := range snap {
		byID[info.OwnerID] = info
	}
	if byID[1].ChildCount != 3 || byID[1].AgeMS != 350 || byID[1].LeakSuspect {
		t.Fatalf("AppRoot #1 = %+v, want ChildCount=3 AgeMS=350 LeakSuspect=false", byID[1])
	}
	if byID[10].LeakSuspect || byID[11].LeakSuspect {
		t.Fatalf("RowA/RowB unexpectedly flagged: %+v / %+v", byID[10], byID[11])
	}
	if byID[30].CleanupCount != 1 || len(byID[30].CleanupLabels) != 1 || byID[30].CleanupLabels[0] != "orphan:cb" {
		t.Fatalf("orphan #30 = %+v, want auto-created with 1 cleanup", byID[30])
	}

	// Verify defensive copy of CleanupLabels.
	snap[0].CleanupLabels[0] = "mutated"
	again := OwnerLifetimes()
	if again[0].CleanupLabels[0] == "mutated" {
		t.Fatal("OwnerLifetimes() did not return a defensive copy of CleanupLabels")
	}

	// Verify label cap doesn't stop CleanupCount from incrementing.
	RecordOwnerCreate(40, 0, "ManyLabels")
	for i := 0; i < maxOwnerCleanupLabels+10; i++ {
		RecordOwnerCleanup(40, "lbl#"+strconv.Itoa(i))
	}
	for _, info := range OwnerLifetimes() {
		if info.OwnerID == 40 {
			if info.CleanupCount != maxOwnerCleanupLabels+10 {
				t.Fatalf("owner #40 CleanupCount = %d, want %d", info.CleanupCount, maxOwnerCleanupLabels+10)
			}
			if len(info.CleanupLabels) != maxOwnerCleanupLabels {
				t.Fatalf("owner #40 len(CleanupLabels) = %d, want cap %d", len(info.CleanupLabels), maxOwnerCleanupLabels)
			}
		}
	}

	// Disposing RowLeak removes it cleanly and updates AppRoot's ChildCount.
	RecordOwnerDispose(12)
	RecordOwnerDispose(20)
	RecordOwnerDispose(30)
	RecordOwnerDispose(40)
	RecordOwnerDispose(0) // no-op
	afterDispose := OwnerLifetimes()
	if len(afterDispose) != 3 {
		t.Fatalf("len(OwnerLifetimes()) after dispose = %d, want 3 (%+v)", len(afterDispose), afterDispose)
	}
	for _, info := range afterDispose {
		if info.OwnerID == 12 || info.OwnerID == 20 {
			t.Fatalf("disposed owner #%d still present in snapshot", info.OwnerID)
		}
		if info.OwnerID == 1 && info.ChildCount != 2 {
			t.Fatalf("AppRoot ChildCount after disposing child = %d, want 2", info.ChildCount)
		}
	}

	// DOM bridge: RegisterOwnerDOM/UnregisterOwnerDOM automatically track lifetime.
	type domStub struct{ name string }
	el := &domStub{name: "card"}
	RegisterOwnerDOM(el, OwnerMeta{ID: 77, Name: "Card", ParentID: 1})
	found77 := false
	for _, info := range OwnerLifetimes() {
		if info.OwnerID == 77 && info.Label == "Card" && info.ParentID == 1 {
			found77 = true
		}
	}
	if !found77 {
		t.Fatal("RegisterOwnerDOM did not register owner #77 in OwnerLifetimes")
	}
	UnregisterOwnerDOM(el)
	for _, info := range OwnerLifetimes() {
		if info.OwnerID == 77 {
			t.Fatal("UnregisterOwnerDOM did not remove owner #77 from OwnerLifetimes")
		}
	}

	ResetOwnerLifetimes()
	if got := OwnerLifetimes(); got != nil {
		t.Fatalf("OwnerLifetimes() after final reset = %+v, want nil", got)
	}
}
