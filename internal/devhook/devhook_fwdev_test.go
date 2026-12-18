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
