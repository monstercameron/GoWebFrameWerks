package app

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultMemoryPressureThresholdBytes uint64 = 2 << 30 // 2 GiB
	defaultMemoryPressureLimitBytes     uint64 = 4 << 30 // 4 GiB
	defaultMemoryPressureInterval              = 5 * time.Second
)

// MemoryPressureStatus describes a sampled memory footprint relative to the
// configured limit and high-water threshold (for example, warning before the
// 4 GiB wasm32 linear memory ceiling).
type MemoryPressureStatus struct {
	HeapAllocBytes  uint64
	HeapSysBytes    uint64
	WasmMemoryBytes uint64
	LimitBytes      uint64
	Ratio           float64
	High            bool
}

// MemoryPressureOptions configures WatchMemoryPressure and SampleMemoryPressure.
type MemoryPressureOptions struct {
	// ThresholdBytes triggers High = true when max(HeapSysBytes, WasmMemoryBytes)
	// reaches or exceeds this value. Defaults to 2 GiB.
	ThresholdBytes uint64
	// LimitBytes is the nominal memory ceiling used to compute Ratio.
	// Defaults to 4 GiB.
	LimitBytes uint64
	// Interval controls how often WatchMemoryPressure polls memory usage.
	// Defaults to 5s.
	Interval time.Duration
	// OnPressure is invoked when pressure transitions from normal to High
	// (including on the initial sample if already High).
	OnPressure func(MemoryPressureStatus)
}

func (o MemoryPressureOptions) normalized() MemoryPressureOptions {
	if o.ThresholdBytes == 0 {
		o.ThresholdBytes = defaultMemoryPressureThresholdBytes
	}
	if o.LimitBytes == 0 {
		o.LimitBytes = defaultMemoryPressureLimitBytes
	}
	if o.Interval <= 0 {
		o.Interval = defaultMemoryPressureInterval
	}
	return o
}

func computeMemoryPressure(heapAlloc, heapSys, wasmBytes uint64, opts MemoryPressureOptions) MemoryPressureStatus {
	opts = opts.normalized()
	used := heapSys
	if wasmBytes > used {
		used = wasmBytes
	}
	ratio := 0.0
	if opts.LimitBytes > 0 {
		ratio = float64(used) / float64(opts.LimitBytes)
	}
	return MemoryPressureStatus{
		HeapAllocBytes:  heapAlloc,
		HeapSysBytes:    heapSys,
		WasmMemoryBytes: wasmBytes,
		LimitBytes:      opts.LimitBytes,
		Ratio:           ratio,
		High:            used >= opts.ThresholdBytes,
	}
}

// SampleMemoryPressure takes an immediate memory-pressure snapshot using the
// current platform's runtime/memory sampler.
func SampleMemoryPressure(opts MemoryPressureOptions) MemoryPressureStatus {
	heapAlloc, heapSys, wasmBytes := sampleMemoryBytes()
	return computeMemoryPressure(heapAlloc, heapSys, wasmBytes, opts)
}

// WatchMemoryPressure polls memory usage on opts.Interval and exposes a reactive
// signal updated whenever sampled bytes or High status changes. It cancels
// automatically when ctx is done or its owning rx.Owner is disposed.
//
// Because WatchMemoryPressure is a standalone function, apps that do not call
// it pay zero bytes in Wasm output.
func WatchMemoryPressure(ctx context.Context, opts MemoryPressureOptions) *rx.Signal[MemoryPressureStatus] {
	return watchMemoryPressureWith(ctx, opts, sampleMemoryBytes)
}

func watchMemoryPressureWith(
	ctx context.Context,
	opts MemoryPressureOptions,
	sampleFn func() (heapAlloc, heapSys, wasmBytes uint64),
) *rx.Signal[MemoryPressureStatus] {
	opts = opts.normalized()
	if ctx == nil {
		ctx = context.Background()
	}

	heapAlloc, heapSys, wasmBytes := sampleFn()
	initial := computeMemoryPressure(heapAlloc, heapSys, wasmBytes, opts)
	sig := rx.New(initial)
	wasHigh := initial.High
	if initial.High && opts.OnPressure != nil {
		opts.OnPressure(initial)
	}

	stopCtx, cancel := context.WithCancel(ctx)
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(cancel)
	}

	// If already cancelled (e.g. disposed owner or done ctx), release the cancel
	// handle immediately and do not spawn a goroutine.
	if stopCtx.Err() != nil {
		cancel()
		return sig
	}

	go func() {
		defer cancel()
		ticker := time.NewTicker(opts.Interval)
		defer ticker.Stop()
		prev := initial
		for {
			select {
			case <-stopCtx.Done():
				return
			case <-ticker.C:
				ha, hs, wm := sampleFn()
				next := computeMemoryPressure(ha, hs, wm, opts)
				if next != prev {
					prev = next
					sig.Set(next)
				}
				if !wasHigh && next.High && opts.OnPressure != nil {
					opts.OnPressure(next)
				}
				wasHigh = next.High
			}
		}
	}()

	return sig
}
