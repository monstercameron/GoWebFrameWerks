package devtools_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func TestOverlayAndProfilerDefaultAndFWDev(t *testing.T) {
	// Safe across all build tags with nil, active, and cancelled contexts.
	devtools.MountOverlay(nil)
	ctx, cancel := context.WithCancel(context.Background())
	devtools.MountOverlay(ctx)
	cancel()
	devtools.MountOverlay(ctx)

	if !devhook.Enabled {
		devtools.EnableOverlay()
		if devtools.OverlayEnabled() {
			t.Fatal("OverlayEnabled() in !fwdev = true, want false")
		}
		devtools.DisableOverlay()
		if devtools.ActiveOwnerCount() != 0 {
			t.Fatalf("ActiveOwnerCount() in !fwdev = %d, want 0", devtools.ActiveOwnerCount())
		}
		if got := devtools.ProfilerSnapshot(); got.FlushCount != 0 || got.EffectRunCount != 0 || len(got.TopHotSignals) != 0 || len(got.TopHotFlushes) != 0 {
			t.Fatalf("ProfilerSnapshot() in !fwdev = %+v, want zero", got)
		}
		devtools.ResetProfiler()
		return
	}

	// fwdev enabled:
	t.Cleanup(func() {
		devtools.DisableOverlay()
		devtools.ResetProfiler()
		devhook.SetNowMsHook(nil)
		devhook.UnregisterSignal("prof.counter")
		devhook.UnregisterSignal("prof.filter")
	})

	devtools.DisableOverlay()
	if devtools.OverlayEnabled() {
		t.Fatal("OverlayEnabled() after DisableOverlay = true, want false")
	}
	devtools.EnableOverlay()
	if !devtools.OverlayEnabled() {
		t.Fatal("OverlayEnabled() after EnableOverlay = false, want true")
	}
	devtools.DisableOverlay()
	if devtools.OverlayEnabled() {
		t.Fatal("OverlayEnabled() after second DisableOverlay = true, want false")
	}

	devtools.ResetProfiler()
	valCounter := 1
	valFilter := "all"
	devhook.RegisterSignal("prof.counter", func() any { return valCounter }, nil, "int")
	devhook.RegisterSignal("prof.filter", func() any { return valFilter }, nil, "string")

	now := 10.0
	devhook.SetNowMsHook(func() float64 { return now })

	// Emit three reactive flush spans with distinct durations and computation counts.
	now = 12.5
	devtools.TraceSpan("Reactivity", "rx.Flush", "primary", 10.0, "3 computations")
	now = 20.0
	devtools.TraceSpan("Reactivity", "rx.Flush", "primary", 13.0, "5 computations")
	now = 21.5
	devtools.TraceSpan("Reactivity", "rx.Flush", "primary", 20.0, "2 computations")

	// Emit causal writes: prof.counter (3x), prof.filter (1x).
	devhook.RecordCausal(devhook.CausalEvent{Kind: "signal", Target: "prof.counter", Detail: "set"})
	devhook.RecordCausal(devhook.CausalEvent{Kind: "signal", Target: "prof.counter", Detail: "set"})
	devhook.RecordCausal(devhook.CausalEvent{Kind: "signal", Target: "prof.filter", Detail: "set"})
	devhook.RecordCausal(devhook.CausalEvent{Kind: "signal", Target: "prof.counter", Detail: "set"})

	snap := devtools.ProfilerSnapshot()
	if snap.FlushCount != 3 {
		t.Fatalf("FlushCount = %d, want 3", snap.FlushCount)
	}
	if snap.LastFlushMs != 1.5 {
		t.Fatalf("LastFlushMs = %v, want 1.5", snap.LastFlushMs)
	}
	if snap.MaxFlushMs != 7.0 {
		t.Fatalf("MaxFlushMs = %v, want 7.0", snap.MaxFlushMs)
	}
	if snap.EffectRunCount != 10 {
		t.Fatalf("EffectRunCount = %d, want 10 (3+5+2)", snap.EffectRunCount)
	}
	if snap.SignalCount < 2 {
		t.Fatalf("SignalCount = %d, want >= 2", snap.SignalCount)
	}
	if len(snap.TopHotSignals) < 2 || snap.TopHotSignals[0].Key != "prof.counter" || snap.TopHotSignals[0].Count != 3 {
		t.Fatalf("TopHotSignals = %+v, want prof.counter(3) first", snap.TopHotSignals)
	}
	if len(snap.TopHotFlushes) != 3 || snap.TopHotFlushes[0].DurationMs != 7.0 {
		t.Fatalf("TopHotFlushes = %+v, want slowest 7.0ms first", snap.TopHotFlushes)
	}

	devtools.ResetProfiler()
	after := devtools.ProfilerSnapshot()
	if after.FlushCount != 0 || after.MaxFlushMs != 0 || after.EffectRunCount != 0 || len(after.TopHotSignals) != 0 || len(after.TopHotFlushes) != 0 {
		t.Fatalf("ProfilerSnapshot() after ResetProfiler = %+v, want cleared", after)
	}
}
