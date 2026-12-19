package app

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestComputeMemoryPressure(t *testing.T) {
	opts := MemoryPressureOptions{
		ThresholdBytes: 2 << 30,
		LimitBytes:     4 << 30,
	}

	low := computeMemoryPressure(100<<20, 512<<20, 256<<20, opts)
	if low.High {
		t.Fatalf("expected High=false, got %+v", low)
	}
	if low.Ratio != 0.125 {
		t.Fatalf("Ratio = %v, want 0.125", low.Ratio)
	}

	// Uses max(HeapSys, WasmMemoryBytes).
	wasmHigh := computeMemoryPressure(100<<20, 512<<20, 3<<30, opts)
	if !wasmHigh.High {
		t.Fatalf("expected High=true when WasmMemoryBytes >= threshold, got %+v", wasmHigh)
	}
	if wasmHigh.Ratio != 0.75 {
		t.Fatalf("Ratio = %v, want 0.75", wasmHigh.Ratio)
	}

	// Zero options fall back to 2 GiB threshold / 4 GiB limit.
	defaults := computeMemoryPressure(1<<30, 2<<30, 0, MemoryPressureOptions{})
	if defaults.LimitBytes != 4<<30 || !defaults.High || defaults.Ratio != 0.5 {
		t.Fatalf("unexpected defaults result: %+v", defaults)
	}
}

func TestSampleMemoryPressure(t *testing.T) {
	st := SampleMemoryPressure(MemoryPressureOptions{})
	if st.LimitBytes != 4<<30 {
		t.Fatalf("LimitBytes = %d, want %d", st.LimitBytes, uint64(4<<30))
	}
	if st.HeapSysBytes == 0 {
		t.Fatalf("expected non-zero HeapSysBytes on native runtime")
	}
}

func TestWatchMemoryPressureTransitionsAndOwnerCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		type sample struct {
			ha, hs, wm uint64
		}
		samples := []sample{
			{100, 100, 0}, // normal
			{200, 200, 0}, // normal (bytes changed)
			{300, 600, 0}, // transition -> High
			{350, 700, 0}, // still High (OnPressure must NOT re-fire)
			{100, 150, 0}, // recovered -> normal
			{100, 800, 0}, // transition -> High again (OnPressure fires again)
		}
		var idx atomic.Int32
		sampleFn := func() (uint64, uint64, uint64) {
			i := int(idx.Add(1) - 1)
			if i >= len(samples) {
				i = len(samples) - 1
			}
			s := samples[i]
			return s.ha, s.hs, s.wm
		}

		pressureCh := make(chan MemoryPressureStatus, 4)
		ctx, owner := rx.NewRootContext(context.Background())

		sig := watchMemoryPressureWith(ctx, MemoryPressureOptions{
			ThresholdBytes: 500,
			LimitBytes:     1000,
			Interval:       5 * time.Millisecond,
			OnPressure: func(st MemoryPressureStatus) {
				pressureCh <- st
			},
		}, sampleFn)

		if got := sig.Peek(); got.High || got.HeapSysBytes != 100 {
			t.Fatalf("initial sample = %+v, want HeapSys=100 High=false", got)
		}

		// Wait for both transitions to High.
		var fires []MemoryPressureStatus
		deadline := time.After(2 * time.Second)
		for len(fires) < 2 {
			select {
			case st := <-pressureCh:
				fires = append(fires, st)
			case <-deadline:
				t.Fatalf("timed out waiting for 2 OnPressure transitions; got %d (%+v)", len(fires), fires)
			}
		}
		if fires[0].HeapSysBytes != 600 || !fires[0].High {
			t.Fatalf("first OnPressure = %+v, want HeapSys=600 High=true", fires[0])
		}
		if fires[1].HeapSysBytes != 800 || !fires[1].High {
			t.Fatalf("second OnPressure = %+v, want HeapSys=800 High=true", fires[1])
		}

		// Allow one more tick to confirm no spurious third fire while staying High.
		time.Sleep(25 * time.Millisecond)
		select {
		case extra := <-pressureCh:
			t.Fatalf("unexpected extra OnPressure callback: %+v", extra)
		default:
		}

		// Disposing the owner stops the watcher goroutine.
		beforeDispose := runtime.NumGoroutine()
		owner.Dispose()
		time.Sleep(25 * time.Millisecond)
		countAfterDispose := idx.Load()
		time.Sleep(25 * time.Millisecond)
		if idx.Load() != countAfterDispose {
			t.Fatalf("sampler kept running after owner.Dispose(): %d -> %d", countAfterDispose, idx.Load())
		}
		afterDispose := runtime.NumGoroutine()
		if afterDispose > beforeDispose+1 {
			t.Fatalf("goroutines grew after dispose: before=%d after=%d", beforeDispose, afterDispose)
		}
	})
}

func TestWatchMemoryPressureCanceledContextNoGoroutine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		var calls atomic.Int32
		sig := watchMemoryPressureWith(ctx, MemoryPressureOptions{
			ThresholdBytes: 500,
			LimitBytes:     1000,
			Interval:       5 * time.Millisecond,
		}, func() (uint64, uint64, uint64) {
			calls.Add(1)
			return 600, 600, 0
		})

		if !sig.Peek().High {
			t.Fatalf("expected initial sample to be recorded even on canceled ctx")
		}
		time.Sleep(20 * time.Millisecond)
		if calls.Load() != 1 {
			t.Fatalf("expected exactly 1 sample on canceled ctx, got %d", calls.Load())
		}
	})
}
