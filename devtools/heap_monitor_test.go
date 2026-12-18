package devtools

import (
	"context"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeHeapTicker struct {
	ch      chan time.Time
	stopped atomic.Bool
}

func newFakeHeapTicker() *fakeHeapTicker {
	return &fakeHeapTicker{ch: make(chan time.Time, 8)}
}

func (f *fakeHeapTicker) Chan() <-chan time.Time { return f.ch }
func (f *fakeHeapTicker) Stop()                  { f.stopped.Store(true) }

func TestMonitorHeapBudgetNativeNoOpSafety(t *testing.T) {
	stopNil := MonitorHeapBudget(nil, HeapBudgetConfig{})
	if stopNil == nil {
		t.Fatal("MonitorHeapBudget(nil, ...) returned nil stop func")
	}
	stopNil()
	stopNil()

	ctx, cancel := context.WithCancel(context.Background())
	stopActive := MonitorHeapBudget(ctx, HeapBudgetConfig{WarnBytes: 1024})
	if stopActive == nil {
		t.Fatal("MonitorHeapBudget(active, ...) returned nil stop func")
	}
	cancel()
	stopActive()

	stopCancelled := MonitorHeapBudget(ctx, HeapBudgetConfig{})
	if stopCancelled == nil {
		t.Fatal("MonitorHeapBudget(cancelled, ...) returned nil stop func")
	}
	stopCancelled()
}

func TestHeapBudgetConfigDefaults(t *testing.T) {
	norm := normalizeHeapBudgetConfig(HeapBudgetConfig{})
	if norm.WarnBytes != DefaultHeapWarnBytes {
		t.Fatalf("WarnBytes = %d, want %d", norm.WarnBytes, DefaultHeapWarnBytes)
	}
	if DefaultHeapWarnBytes != 64<<20 {
		t.Fatalf("DefaultHeapWarnBytes = %d, want %d (64 MiB)", DefaultHeapWarnBytes, 64<<20)
	}
	if norm.Interval != DefaultHeapCheckInterval {
		t.Fatalf("Interval = %v, want %v", norm.Interval, DefaultHeapCheckInterval)
	}
	if DefaultHeapCheckInterval != 5*time.Second {
		t.Fatalf("DefaultHeapCheckInterval = %v, want 5s", DefaultHeapCheckInterval)
	}

	custom := normalizeHeapBudgetConfig(HeapBudgetConfig{
		WarnBytes: 32 << 20,
		Interval:  2 * time.Second,
	})
	if custom.WarnBytes != 32<<20 || custom.Interval != 2*time.Second {
		t.Fatalf("custom config was unexpectedly modified: %+v", custom)
	}
}

func TestHeapBudgetTrackerHighWaterAndDoubling(t *testing.T) {
	const base = uint64(64 << 20)
	tracker := newHeapBudgetTracker(base)
	ts := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// Below 64 MiB -> no warning, high-water advances.
	snap, exceeded, _ := tracker.observe(runtime.MemStats{
		HeapAlloc: 40 << 20,
		HeapInuse: 44 << 20,
		Sys:       50 << 20,
		NumGC:     1,
	}, ts)
	if exceeded {
		t.Fatalf("unexpected warning below threshold: %+v", snap)
	}
	if snap.HighWaterBytes != 44<<20 {
		t.Fatalf("HighWaterBytes = %d, want %d", snap.HighWaterBytes, 44<<20)
	}

	// Cross 64 MiB -> warn once at threshold 64 MiB.
	snap, exceeded, threshold := tracker.observe(runtime.MemStats{
		HeapAlloc: 65 << 20,
		HeapInuse: 70 << 20,
		Sys:       80 << 20,
		NumGC:     2,
	}, ts.Add(5*time.Second))
	if !exceeded || threshold != base {
		t.Fatalf("expected crossing at %d, got exceeded=%v threshold=%d", base, exceeded, threshold)
	}
	if snap.HighWaterBytes != 70<<20 || snap.AllocBytes != 65<<20 || snap.HeapInuseBytes != 70<<20 || snap.SysBytes != 80<<20 || snap.NumGC != 2 {
		t.Fatalf("unexpected snapshot fields: %+v", snap)
	}
	msg := formatHeapBudgetWarning(snap, threshold)
	if !strings.Contains(msg, HeapBudgetWarningCode) {
		t.Fatalf("warning missing code %q: %q", HeapBudgetWarningCode, msg)
	}
	if !strings.Contains(msg, HeapBudgetWarningAdvice) {
		t.Fatalf("warning missing advice %q: %q", HeapBudgetWarningAdvice, msg)
	}

	// Drop after GC, then rise again below 128 MiB -> high-water stays 100 MiB, no warning.
	snap, exceeded, _ = tracker.observe(runtime.MemStats{
		HeapAlloc: 20 << 20,
		HeapInuse: 30 << 20,
		Sys:       80 << 20,
		NumGC:     3,
	}, ts.Add(10*time.Second))
	if exceeded {
		t.Fatalf("unexpected warning on post-GC drop: %+v", snap)
	}
	if snap.HighWaterBytes != 70<<20 {
		t.Fatalf("HighWaterBytes shrunk after GC: got %d, want %d", snap.HighWaterBytes, 70<<20)
	}

	snap, exceeded, _ = tracker.observe(runtime.MemStats{
		HeapAlloc: 100 << 20,
		HeapInuse: 110 << 20,
		Sys:       128 << 20,
		NumGC:     4,
	}, ts.Add(15*time.Second))
	if exceeded {
		t.Fatalf("unexpected warning before 2x threshold: %+v", snap)
	}
	if snap.HighWaterBytes != 110<<20 {
		t.Fatalf("HighWaterBytes = %d, want %d", snap.HighWaterBytes, 110<<20)
	}

	// Cross 128 MiB (2x) -> warns once.
	snap, exceeded, threshold = tracker.observe(runtime.MemStats{
		HeapAlloc: 130 << 20,
		HeapInuse: 132 << 20,
		Sys:       160 << 20,
		NumGC:     5,
	}, ts.Add(20*time.Second))
	if !exceeded || threshold != 2*base {
		t.Fatalf("expected crossing at 2x (%d), got exceeded=%v threshold=%d", 2*base, exceeded, threshold)
	}

	// Stay under 256 MiB -> no warning.
	_, exceeded, _ = tracker.observe(runtime.MemStats{
		HeapAlloc: 200 << 20,
		HeapInuse: 210 << 20,
		Sys:       240 << 20,
		NumGC:     6,
	}, ts.Add(25*time.Second))
	if exceeded {
		t.Fatal("unexpected warning between 2x and 4x threshold")
	}

	// Cross 256 MiB (4x) -> warns once.
	_, exceeded, threshold = tracker.observe(runtime.MemStats{
		HeapAlloc: 260 << 20,
		HeapInuse: 260 << 20,
		Sys:       300 << 20,
		NumGC:     7,
	}, ts.Add(30*time.Second))
	if !exceeded || threshold != 4*base {
		t.Fatalf("expected crossing at 4x (%d), got exceeded=%v threshold=%d", 4*base, exceeded, threshold)
	}
}

func TestHeapBudgetTrackerOverflowSaturation(t *testing.T) {
	tracker := newHeapBudgetTracker(math.MaxUint64/2 + 1024)
	_, exceeded, threshold := tracker.observe(runtime.MemStats{
		HeapAlloc: math.MaxUint64/2 + 2048,
	}, time.Now())
	if !exceeded || threshold != math.MaxUint64/2+1024 {
		t.Fatalf("expected initial crossing near MaxUint64, got exceeded=%v threshold=%d", exceeded, threshold)
	}
	_, exceededAgain, _ := tracker.observe(runtime.MemStats{
		HeapAlloc: math.MaxUint64,
	}, time.Now())
	if exceededAgain {
		t.Fatal("expected saturated tracker not to overflow and re-warn")
	}
}

func TestStartHeapMonitorLoopStopsOnStopAndContext(t *testing.T) {
	t.Run("stop_func", func(t *testing.T) {
		samples := []runtime.MemStats{
			{HeapAlloc: 10 << 20, HeapInuse: 12 << 20, Sys: 20 << 20, NumGC: 1},
			{HeapAlloc: 70 << 20, HeapInuse: 72 << 20, Sys: 90 << 20, NumGC: 2},
			{HeapAlloc: 90 << 20, HeapInuse: 95 << 20, Sys: 110 << 20, NumGC: 3},
			{HeapAlloc: 140 << 20, HeapInuse: 144 << 20, Sys: 160 << 20, NumGC: 4},
		}
		var idx atomic.Int32
		ticker := newFakeHeapTicker()

		var (
			mu       sync.Mutex
			warnings []string
			snaps    []HeapSnapshot
		)
		warnedTwice := make(chan struct{})

		ctx := context.Background()
		stop, done := startHeapMonitorWithDeps(
			ctx,
			HeapBudgetConfig{
				WarnBytes: 64 << 20,
				Interval:  10 * time.Millisecond,
				OnBudgetExceeded: func(snap HeapSnapshot) {
					mu.Lock()
					snaps = append(snaps, snap)
					n := len(snaps)
					mu.Unlock()
					if n == 2 {
						close(warnedTwice)
					}
				},
			},
			func(ms *runtime.MemStats) {
				i := int(idx.Add(1) - 1)
				if i >= len(samples) {
					i = len(samples) - 1
				}
				*ms = samples[i]
			},
			func() time.Time { return time.Unix(1700000000, 0) },
			func(d time.Duration) heapMonitorTicker {
				if d != 10*time.Millisecond {
					t.Errorf("ticker interval = %v, want 10ms", d)
				}
				return ticker
			},
			func(_ HeapSnapshot, _ uint64, msg string) {
				mu.Lock()
				warnings = append(warnings, msg)
				mu.Unlock()
			},
		)

		// Drive 3 ticks to process samples[1], samples[2], samples[3].
		for range 3 {
			ticker.ch <- time.Now()
		}

		select {
		case <-warnedTwice:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for 2 budget-exceeded warnings")
		}

		stop()
		stop() // idempotent

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("monitor goroutine did not exit after stop()")
		}

		if !ticker.stopped.Load() {
			t.Fatal("expected ticker.Stop() to be called")
		}

		mu.Lock()
		defer mu.Unlock()
		if len(warnings) != 2 || len(snaps) != 2 {
			t.Fatalf("got %d warnings / %d callbacks, want 2/2: %v", len(warnings), len(snaps), warnings)
		}
		if snaps[0].HighWaterBytes != 72<<20 || snaps[1].HighWaterBytes != 144<<20 {
			t.Fatalf("unexpected callback high-water sequence: %+v", snaps)
		}
		for _, w := range warnings {
			if !strings.Contains(w, HeapBudgetWarningCode) || !strings.Contains(w, HeapBudgetWarningAdvice) {
				t.Fatalf("warning missing required code/advice: %q", w)
			}
		}
	})

	t.Run("context_cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		ticker := newFakeHeapTicker()
		var gotInterval time.Duration

		_, done := startHeapMonitorWithDeps(
			ctx,
			HeapBudgetConfig{}, // verifies defaults (64 MiB / 5s)
			func(ms *runtime.MemStats) { *ms = runtime.MemStats{HeapAlloc: 1 << 20} },
			time.Now,
			func(d time.Duration) heapMonitorTicker {
				gotInterval = d
				return ticker
			},
			nil,
		)

		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("monitor goroutine did not exit on ctx.Done()")
		}
		if gotInterval != DefaultHeapCheckInterval {
			t.Fatalf("default interval = %v, want %v", gotInterval, DefaultHeapCheckInterval)
		}
		if !ticker.stopped.Load() {
			t.Fatal("expected ticker.Stop() on ctx cancel")
		}
	})
}
