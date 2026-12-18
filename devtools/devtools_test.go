package devtools_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestDevtoolsDefaultAndFWDev(t *testing.T) {
	devtools.Install(context.Background())

	if devtools.TrackGroup != "GoWebFrameWerks" {
		t.Fatalf("TrackGroup = %q, want %q", devtools.TrackGroup, "GoWebFrameWerks")
	}

	if !devhook.Enabled {
		if got := devtools.Signals(); got != nil {
			t.Errorf("Signals() in !fwdev = %v, want nil", got)
		}
		if got := devtools.CausalTrace(); got != nil {
			t.Errorf("CausalTrace() in !fwdev = %v, want nil", got)
		}
		devtools.RecordLastError([]byte(`{"code":"FW-TEST"}`))
		if got := devtools.LastError(); got != nil {
			t.Errorf("LastError() in !fwdev = %v, want nil", got)
		}
		if devtools.SetSignal("k", "v") {
			t.Error("SetSignal() in !fwdev = true, want false")
		}
		if got := devtools.Memory(); got != (devtools.MemoryStats{}) {
			t.Errorf("Memory() in !fwdev = %+v, want zero", got)
		}
		if got := devtools.NowMs(); got != 0 {
			t.Errorf("NowMs() in !fwdev = %v, want 0", got)
		}
		devtools.TraceSpan("Render", "mount", "primary", 1.0, "root")
		devtools.TraceMarker("Go GC", "GC #1", "error", "pause=10us")
		if got := devtools.PerfTrace(); got != nil {
			t.Errorf("PerfTrace() in !fwdev = %v, want nil", got)
		}
		devtools.ResetPerfTrace()
		devtools.SetPerfTracksEnabled(true)
		if devtools.PerfTracksEnabled() {
			t.Error("PerfTracksEnabled() in !fwdev = true, want false")
		}
		devtools.SetTraceUpdatesEnabled(true)
		if devtools.TraceUpdatesEnabled() {
			t.Error("TraceUpdatesEnabled() in !fwdev = true, want false")
		}
		return
	}

	// fwdev enabled:
	devhook.ResetCausal()
	devtools.ResetPerfTrace()
	devtools.RecordLastError(nil)
	if got := devtools.LastError(); got != nil {
		t.Fatalf("LastError() before record = %v, want nil", got)
	}
	if got := devtools.CausalTrace(); got != nil {
		t.Fatalf("CausalTrace() before record = %v, want nil", got)
	}
	if got := devtools.PerfTrace(); got != nil {
		t.Fatalf("PerfTrace() before record = %v, want nil", got)
	}

	valA := "hello"
	valB := 42
	devhook.RegisterSignal("b.count", func() any { return valB }, func(v any) bool {
		n, ok := v.(int)
		if !ok {
			return false
		}
		valB = n
		return true
	}, "int")
	devhook.RegisterSignal("a.name", func() any { return valA }, func(v any) bool {
		s, ok := v.(string)
		if !ok {
			return false
		}
		valA = s
		return true
	}, "string")
	t.Cleanup(func() {
		devhook.UnregisterSignal("a.name")
		devhook.UnregisterSignal("b.count")
		devhook.ResetCausal()
		devhook.SetNowMsHook(nil)
		devtools.ResetPerfTrace()
		devtools.RecordLastError(nil)
		devtools.SetPerfTracksEnabled(true)
		devtools.SetTraceUpdatesEnabled(false)
	})

	sigs := devtools.Signals()
	if len(sigs) < 2 {
		t.Fatalf("len(Signals()) = %d, want >= 2", len(sigs))
	}
	// Verify sorted order ("a.name" before "b.count").
	idxA, idxB := -1, -1
	for i, s := range sigs {
		if s.Key == "a.name" {
			idxA = i
		}
		if s.Key == "b.count" {
			idxB = i
		}
	}
	if idxA < 0 || idxB < 0 || idxA >= idxB {
		t.Fatalf("Signals() not sorted or missing keys: %+v", sigs)
	}

	if !devtools.SetSignal("a.name", "world") || valA != "world" {
		t.Errorf("SetSignal(a.name) failed, valA = %q", valA)
	}
	if devtools.SetSignal("", "x") || devtools.SetSignal("missing", "x") {
		t.Error("SetSignal with empty/missing key returned true")
	}

	devhook.RecordCausal(devhook.CausalEvent{Kind: "signal", Target: "a.name", Detail: "set"})
	trace := devtools.CausalTrace()
	if len(trace) != 1 || trace[0].Kind != "signal" || trace[0].Target != "a.name" {
		t.Fatalf("CausalTrace() = %+v, want 1 signal event", trace)
	}

	// Memory stats populated in fwdev.
	mem := devtools.Memory()
	if mem.HeapAllocBytes == 0 || mem.HeapSysBytes == 0 || mem.Goroutines < 1 {
		t.Fatalf("Memory() in fwdev = %+v, want non-zero heap & goroutines", mem)
	}

	// Toggle defaults and setters.
	if !devtools.PerfTracksEnabled() {
		t.Error("PerfTracksEnabled() default in fwdev = false, want true")
	}
	devtools.SetPerfTracksEnabled(false)
	if devtools.PerfTracksEnabled() {
		t.Error("PerfTracksEnabled() after Set(false) = true, want false")
	}
	devtools.SetPerfTracksEnabled(true)
	if !devtools.PerfTracksEnabled() {
		t.Error("PerfTracksEnabled() after Set(true) = false, want true")
	}

	if devtools.TraceUpdatesEnabled() {
		t.Error("TraceUpdatesEnabled() default in fwdev = true, want false")
	}
	devtools.SetTraceUpdatesEnabled(true)
	if !devtools.TraceUpdatesEnabled() {
		t.Error("TraceUpdatesEnabled() after Set(true) = false, want true")
	}
	devtools.SetTraceUpdatesEnabled(false)

	// PerfTrace / TraceSpan / TraceMarker / NowMs.
	now := 100.0
	devhook.SetNowMsHook(func() float64 { return now })
	if got := devtools.NowMs(); got != 100.0 {
		t.Fatalf("NowMs() = %v, want 100.0", got)
	}
	now = 112.5
	devtools.TraceSpan("Render", "mount", "primary", 100.0, "root")
	now = 120.0
	devtools.TraceMarker("Go GC", "GC #1", "error", "pause=50us")

	spans := devtools.PerfTrace()
	if len(spans) != 2 {
		t.Fatalf("len(PerfTrace()) = %d, want 2", len(spans))
	}
	if spans[0].Track != "Render" || spans[0].StartMs != 100.0 || spans[0].EndMs != 112.5 || spans[0].Marker {
		t.Errorf("spans[0] = %+v, unexpected", spans[0])
	}
	if spans[1].Track != "Go GC" || spans[1].Label != "GC #1" || spans[1].StartMs != 120.0 || spans[1].EndMs != 120.0 || !spans[1].Marker {
		t.Errorf("spans[1] = %+v, unexpected", spans[1])
	}
	devtools.ResetPerfTrace()
	if got := devtools.PerfTrace(); got != nil {
		t.Fatalf("PerfTrace() after Reset = %v, want nil", got)
	}

	payload := []byte(`{"code":"FW-CONC-PANIC"}`)
	devtools.RecordLastError(payload)
	payload[0] = 'X' // mutate caller slice
	gotErr := devtools.LastError()
	if string(gotErr) != `{"code":"FW-CONC-PANIC"}` {
		t.Fatalf("LastError() = %q, want original JSON", gotErr)
	}
	gotErr[0] = 'Y' // mutate returned slice
	if string(devtools.LastError()) != `{"code":"FW-CONC-PANIC"}` {
		t.Fatal("LastError() did not return a defensive copy")
	}
	devtools.RecordLastError(nil)
	if devtools.LastError() != nil {
		t.Fatal("RecordLastError(nil) did not clear lastError")
	}
}

func TestDevtoolsConcurrentInstall(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithCancel(context.Background())
			devtools.Install(ctx)
			cancel()
		}()
	}
	wg.Wait()
}

func TestScaleProfileDefaultAndFWDev(t *testing.T) {
	type item struct {
		ID   int
		Name string
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	orders := rx.NewKeyedList([]item{
		{ID: 1, Name: "alpha"},
		{ID: 2, Name: "beta"},
		{ID: 3, Name: "gamma"},
	}, func(it item) int { return it.ID }).DevKey("orders")
	unnamed := rx.NewKeyedList([]item{
		{ID: 10, Name: "ten"},
		{ID: 20, Name: "twenty"},
	}, func(it item) int { return it.ID })

	if !devhook.Enabled {
		_ = orders.All(rx.Untracked())
		_ = unnamed.All(rx.Untracked())
		if got := devtools.ScaleProfile(); len(got.ListCopies) != 0 || len(got.Recomputes) != 0 {
			t.Fatalf("ScaleProfile() in !fwdev = %+v, want empty", got)
		}
		devtools.ResetScaleProfile()
		return
	}

	t.Cleanup(func() {
		devtools.ResetScaleProfile()
		devhook.SetNowMsHook(nil)
	})
	devtools.ResetScaleProfile()

	// KeyedList.All(t) increments ListCopies for both dev-keyed and unnamed lists.
	_ = orders.All(rx.Untracked())
	_ = orders.All(rx.Untracked())
	_ = unnamed.All(rx.Untracked())

	// Exercise runCompLocked timing: sub-0.5ms recompute is skipped, >= 0.5ms is recorded.
	now := 100.0
	devhook.SetNowMsHook(func() float64 { return now })

	fastSig := rx.New(0)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if fastSig.Get(tr) > 0 {
			now += 0.1
		}
	})
	fastSig.Set(1)

	slowSig := rx.New(0)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		switch slowSig.Get(tr) {
		case 1:
			now += 2.5
		case 2:
			now += 1.0
		}
	})
	slowSig.Set(1)
	slowSig.Set(2)

	report := devtools.ScaleProfile()
	if len(report.ListCopies) != 2 {
		t.Fatalf("len(ListCopies) = %d, want 2 (%+v)", len(report.ListCopies), report.ListCopies)
	}
	if report.ListCopies[0] != (devtools.ListCopyHotspot{Key: "orders", Copies: 2, TotalRows: 6, MaxRows: 3}) {
		t.Fatalf("ListCopies[0] = %+v, want orders(2, 6, 3)", report.ListCopies[0])
	}
	if report.ListCopies[1] != (devtools.ListCopyHotspot{Key: "(unnamed KeyedList)", Copies: 1, TotalRows: 2, MaxRows: 2}) {
		t.Fatalf("ListCopies[1] = %+v, want (unnamed KeyedList)(1, 2, 2)", report.ListCopies[1])
	}

	if len(report.Recomputes) != 1 {
		t.Fatalf("len(Recomputes) = %d, want 1 (fast <0.5ms skipped), got %+v", len(report.Recomputes), report.Recomputes)
	}
	rc := report.Recomputes[0]
	if !strings.HasPrefix(rc.Name, "comp#") || rc.Runs != 2 || rc.MaxMs != 2.5 || rc.TotalMs != 3.5 {
		t.Fatalf("Recomputes[0] = %+v, want comp#* with Runs=2 MaxMs=2.5 TotalMs=3.5", rc)
	}

	devtools.ResetScaleProfile()
	after := devtools.ScaleProfile()
	if len(after.ListCopies) != 0 || len(after.Recomputes) != 0 {
		t.Fatalf("ScaleProfile() after ResetScaleProfile = %+v, want empty", after)
	}
}

func TestOwnerLifetimesDefaultAndFWDev(t *testing.T) {
	if !devhook.Enabled {
		devhook.RecordOwnerCreate(1, 0, "Root")
		devhook.RecordOwnerCleanup(1, "cleanup")
		if got := devtools.OwnerLifetimes(); got != nil {
			t.Fatalf("OwnerLifetimes() in !fwdev = %+v, want nil", got)
		}
		devhook.RecordOwnerDispose(1)
		return
	}

	t.Cleanup(func() {
		devhook.ResetOwnerLifetimes()
		devhook.SetNowMsHook(nil)
	})
	devhook.ResetOwnerLifetimes()

	now := 50.0
	devhook.SetNowMsHook(func() float64 { return now })

	devhook.RecordOwnerCreate(1, 0, "App")
	devhook.RecordOwnerCreate(2, 1, "Dialog")
	devhook.RecordOwnerCleanup(2, "dialog:esc")
	for i := 0; i < 16; i++ {
		devhook.RecordOwnerCleanup(2, "dialog:sub")
	}

	now = 250.0
	snap := devtools.OwnerLifetimes()
	if len(snap) != 2 {
		t.Fatalf("len(devtools.OwnerLifetimes()) = %d, want 2 (%+v)", len(snap), snap)
	}
	if snap[0].OwnerID != 2 || snap[0].Label != "Dialog" || !snap[0].LeakSuspect || snap[0].CleanupCount != 17 || snap[0].AgeMS != 200 {
		t.Fatalf("snap[0] = %+v, want Dialog #2 LeakSuspect=true CleanupCount=17 AgeMS=200", snap[0])
	}
	if snap[1].OwnerID != 1 || snap[1].ChildCount != 1 || snap[1].LeakSuspect {
		t.Fatalf("snap[1] = %+v, want App #1 ChildCount=1 LeakSuspect=false", snap[1])
	}

	// Disposal removes owner & cleanups cleanly.
	devhook.RecordOwnerDispose(2)
	after := devtools.OwnerLifetimes()
	if len(after) != 1 || after[0].OwnerID != 1 || after[0].ChildCount != 0 {
		t.Fatalf("OwnerLifetimes() after dispose = %+v, want only App #1 with ChildCount=0", after)
	}
}
