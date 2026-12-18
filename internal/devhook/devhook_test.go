//go:build !fwdev

package devhook

import "testing"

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

	EnterEventDispatch()
	if InEventDispatch() {
		t.Fatalf("InEventDispatch() = true under !fwdev build, want false")
	}
	AssertNotInEventDispatch("blocking.op")
	LeaveEventDispatch()
	LeaveEventDispatch()
	if InEventDispatch() {
		t.Fatalf("InEventDispatch() = true after Leave under !fwdev build, want false")
	}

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
