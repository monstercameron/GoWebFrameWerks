//go:build !fwdev

package devhook

import (
	"context"
	"testing"
)

func TestNoOpStubs(t *testing.T) {
	if Enabled {
		t.Fatalf("Enabled = true under !fwdev build, want false")
	}

	called := false
	RegisterSignal("counter", func() any {
		called = true
		return 1
	}, func(any) bool {
		called = true
		return true
	}, "int")
	if sigs := Signals(); sigs != nil {
		t.Fatalf("Signals() = %v, want nil", sigs)
	}
	UnregisterSignal("counter")
	RecordCausal(CausalEvent{Kind: "set", Target: "counter", Detail: "1"})
	if snap := CausalSnapshot(); snap != nil {
		t.Fatalf("CausalSnapshot() = %v, want nil", snap)
	}
	ResetCausal()

	SetNowMsHook(func() float64 {
		called = true
		return 123.4
	})
	if got := NowMs(); got != 0 {
		t.Fatalf("NowMs() = %v, want 0", got)
	}
	SetPerfHook(func(PerfSpan) {
		called = true
	})
	TraceSpan("Render", "mount", "primary", 1.0, "root")
	TraceMarker("Go GC", "GC #1", "error", "pause=10us")
	if spans := PerfTraceSnapshot(); spans != nil {
		t.Fatalf("PerfTraceSnapshot() = %v, want nil", spans)
	}
	ResetPerfTrace()

	SetDOMFlashHook(func(any, string) {
		called = true
	})
	NotifyDOMUpdate("el", "text")

	SetOwnerDOMHooks(
		func(any, OwnerMeta) { called = true },
		func(any) { called = true },
		func(any) (OwnerMeta, bool) {
			called = true
			return OwnerMeta{ID: 1, Name: "App"}, true
		},
	)
	RegisterOwnerDOM("el", OwnerMeta{ID: 1, Name: "App", Signals: []string{"count"}, BindCount: 2})
	if meta, ok := LookupOwnerDOM("el"); ok || meta.ID != 0 || meta.Name != "" {
		t.Fatalf("LookupOwnerDOM() = (%+v, %v), want (zero, false)", meta, ok)
	}
	UnregisterOwnerDOM("el")

	if called {
		t.Fatalf("callbacks were invoked under !fwdev build")
	}

	AssertNotInEventDispatch(context.Background(), "blocking.op")

	RecordListCopy("items", 250)
	RecordRecompute("comp#1", 3.5)
	if sp := ScaleProfileSnapshot(); len(sp.ListCopies) != 0 || len(sp.Recomputes) != 0 {
		t.Fatalf("ScaleProfileSnapshot() = %+v under !fwdev build, want empty", sp)
	}
	ResetScaleProfile()

	RecordOwnerCreate(1, 0, "Root")
	RecordOwnerCleanup(1, "listener")
	if got := OwnerLifetimes(); got != nil {
		t.Fatalf("OwnerLifetimes() = %+v under !fwdev build, want nil", got)
	}
	RecordOwnerDispose(1)
	ResetOwnerLifetimes()
}

func TestComponentStubsAreNoOps(t *testing.T) {
	called := false
	RecordComponent(1, 0, ComponentMeta{
		Name:  "c",
		Reads: func() []ComponentRead { called = true; return nil },
	})
	if RenameComponent(1, "x", "f.go", 1) {
		t.Errorf("RenameComponent() = true, want false")
	}
	if HasComponent(1) {
		t.Errorf("HasComponent() = true, want false")
	}
	if got := Components(); got != nil {
		t.Errorf("Components() = %v, want nil", got)
	}
	if _, ok := ComponentByID(1); ok {
		t.Errorf("ComponentByID() found a component")
	}
	if got := FuncLocation(TestComponentStubsAreNoOps); got != (FuncLoc{}) {
		t.Errorf("FuncLocation() = %+v, want zero", got)
	}
	if file, line := CallerLocation(0); file != "" || line != 0 {
		t.Errorf("CallerLocation() = %q:%d, want empty", file, line)
	}
	if called {
		t.Errorf("a Reads callback ran, want none")
	}
}

func TestStyleAndFuncStubsReturnZeroValues(t *testing.T) {
	ResetStyles()
	RecordStyle(StyleMeta{Class: "c1", Parts: []string{"c0"}})
	if HasStyle("c1") {
		t.Errorf("HasStyle() = true, want false")
	}
	if HasStyleParts("c1") {
		t.Errorf("HasStyleParts() = true, want false")
	}
	if got := Styles(); got != nil {
		t.Errorf("Styles() = %v, want nil", got)
	}
	ResetComponents()
	if got := FuncPC(TestStyleAndFuncStubsReturnZeroValues); got != 0 {
		t.Errorf("FuncPC() = %d, want 0", got)
	}
	if got := SnapshotSignalsJSON(); got != nil {
		t.Errorf("SnapshotSignalsJSON() = %q, want nil", got)
	}
	if got := RestoreSignalsJSON([]byte(`{"a":1}`)); got != 0 {
		t.Errorf("RestoreSignalsJSON() = %d, want 0", got)
	}
	called := false
	SetWarnHook(func(string) { called = true })
	Warn("x")
	if called {
		t.Errorf("the warn hook ran, want it ignored")
	}
}
