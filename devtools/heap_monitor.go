package devtools

import (
	"context"
	"math"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	// DefaultHeapWarnBytes is the default heap high-water mark threshold (64 MiB).
	DefaultHeapWarnBytes uint64 = 64 << 20

	// DefaultHeapCheckInterval is the default polling interval for MonitorHeapBudget.
	DefaultHeapCheckInterval = 5 * time.Second

	// HeapBudgetWarningCode is the canonical diagnostic code emitted when heap
	// growth crosses a monitored budget threshold.
	HeapBudgetWarningCode = string(errcode.PerfHeapBudget)

	// HeapBudgetWarningAdvice explains why Wasm linear memory must be budgeted
	// and how to offload large datasets.
	HeapBudgetWarningAdvice = "Wasm linear memory does not shrink; move large datasets to IndexedDB or Web Workers"
)

// HeapBudgetConfig configures dev-mode heap high-water mark monitoring.
type HeapBudgetConfig struct {
	// WarnBytes sets the initial heap threshold in bytes. Zero defaults to 64 MiB.
	// After each warning, the threshold doubles so warnings fire at most once
	// per doubling (e.g. 64 MiB, 128 MiB, 256 MiB, ...).
	WarnBytes uint64

	// Interval sets the polling cadence for runtime.ReadMemStats. Values <= 0
	// default to 5s.
	Interval time.Duration

	// OnBudgetExceeded is invoked (if non-nil) once per threshold doubling when
	// the tracked heap high-water mark reaches or exceeds the current threshold.
	OnBudgetExceeded func(HeapSnapshot)
}

// HeapSnapshot captures a point-in-time Go runtime heap reading together with
// the monotonically non-decreasing high-water mark observed by the monitor.
type HeapSnapshot struct {
	AllocBytes     uint64
	HeapInuseBytes uint64
	SysBytes       uint64
	HighWaterBytes uint64
	NumGC          uint32
	Timestamp      time.Time
}

// heapMonitorStartPlatform is wired by heap_monitor_wasm_fwdev.go in
// js && wasm && fwdev builds; in default and -tags production Wasm builds,
// devhook.Enabled is false so MonitorHeapBudget compiles to a zero-cost no-op.
var heapMonitorStartPlatform func(ctx context.Context, cfg HeapBudgetConfig) func()

func noopHeapMonitorStop() {}

// MonitorHeapBudget monitors the Go runtime heap high-water mark in
// js/wasm -tags fwdev builds and warns once per threshold doubling with code
// FW-PERF-HEAP-BUDGET. Outside js/wasm -tags fwdev builds (including default
// and -tags production Wasm builds), it is a zero-cost no-op.
//
// Platform limit: WebAssembly linear memory (WebAssembly.Memory.grow) is
// strictly monotonic and never shrinks back to the OS after a heap spike — Go's
// garbage collector reuses freed spans internally, but the browser tab retains
// the peak high-water mark until full-document navigation or Web Worker
// termination. Keep large or transient datasets out of the main UI Wasm heap by
// storing them in IndexedDB (web/storage/idb) or offloading them to Web Workers
// (web/workers) that can be terminated to reclaim 100% of their linear memory.
// See docs/13-performance-and-scaling-playbook.md for heap budgets, GOGC
// tuning, and worker/IndexedDB offloading guidance.
func MonitorHeapBudget(ctx context.Context, cfg HeapBudgetConfig) (stop func()) {
	if !devhook.Enabled || heapMonitorStartPlatform == nil {
		return noopHeapMonitorStop
	}
	return heapMonitorStartPlatform(ctx, cfg)
}

func normalizeHeapBudgetConfig(cfg HeapBudgetConfig) HeapBudgetConfig {
	if cfg.WarnBytes == 0 {
		cfg.WarnBytes = DefaultHeapWarnBytes
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultHeapCheckInterval
	}
	return cfg
}

type heapBudgetTracker struct {
	nextThreshold uint64
	highWater     uint64
	saturated     bool
}

func newHeapBudgetTracker(warnBytes uint64) *heapBudgetTracker {
	if warnBytes == 0 {
		warnBytes = DefaultHeapWarnBytes
	}
	return &heapBudgetTracker{
		nextThreshold: warnBytes,
	}
}

// observe updates the monotonic high-water mark from ms and reports whether
// a new doubling threshold was crossed on this sample.
func (t *heapBudgetTracker) observe(ms runtime.MemStats, now time.Time) (snap HeapSnapshot, exceeded bool, crossedThreshold uint64) {
	observed := ms.HeapAlloc
	if ms.HeapInuse > observed {
		observed = ms.HeapInuse
	}
	if observed > t.highWater {
		t.highWater = observed
	}

	snap = HeapSnapshot{
		AllocBytes:     ms.HeapAlloc,
		HeapInuseBytes: ms.HeapInuse,
		SysBytes:       ms.Sys,
		HighWaterBytes: t.highWater,
		NumGC:          ms.NumGC,
		Timestamp:      now,
	}

	if t.saturated || t.highWater < t.nextThreshold {
		return snap, false, 0
	}

	crossedThreshold = t.nextThreshold
	for !t.saturated && t.nextThreshold <= t.highWater {
		if t.nextThreshold > math.MaxUint64/2 {
			t.nextThreshold = math.MaxUint64
			t.saturated = true
			break
		}
		t.nextThreshold *= 2
	}
	return snap, true, crossedThreshold
}

func formatHeapBudgetWarning(snap HeapSnapshot, thresholdBytes uint64) string {
	return "[" + HeapBudgetWarningCode + "] heap high-water mark exceeded " +
		formatBytesMiB(thresholdBytes) +
		" (highWater=" + formatBytesMiB(snap.HighWaterBytes) +
		", alloc=" + formatBytesMiB(snap.AllocBytes) +
		", inuse=" + formatBytesMiB(snap.HeapInuseBytes) +
		", sys=" + formatBytesMiB(snap.SysBytes) +
		", numGC=" + strconv.FormatUint(uint64(snap.NumGC), 10) +
		"): " + HeapBudgetWarningAdvice
}

func formatBytesMiB(b uint64) string {
	mib := float64(b) / (1024.0 * 1024.0)
	return strconv.FormatFloat(mib, 'f', 2, 64) + " MiB"
}

type heapMonitorTicker interface {
	Chan() <-chan time.Time
	Stop()
}

type stdHeapMonitorTicker struct {
	t *time.Ticker
}

func (s stdHeapMonitorTicker) Chan() <-chan time.Time { return s.t.C }
func (s stdHeapMonitorTicker) Stop()                  { s.t.Stop() }

func newStdHeapMonitorTicker(d time.Duration) heapMonitorTicker {
	return stdHeapMonitorTicker{t: time.NewTicker(d)}
}

func startHeapMonitorWithDeps(
	ctx context.Context,
	cfg HeapBudgetConfig,
	readStats func(*runtime.MemStats),
	nowFn func() time.Time,
	newTicker func(time.Duration) heapMonitorTicker,
	warnFn func(snap HeapSnapshot, threshold uint64, msg string),
) (stop func(), done <-chan struct{}) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		closed := make(chan struct{})
		close(closed)
		return noopHeapMonitorStop, closed
	}

	norm := normalizeHeapBudgetConfig(cfg)
	monCtx, cancel := context.WithCancel(ctx)
	doneCh := make(chan struct{})
	tracker := newHeapBudgetTracker(norm.WarnBytes)

	sample := func() {
		var ms runtime.MemStats
		readStats(&ms)
		snap, exceeded, threshold := tracker.observe(ms, nowFn())
		if !exceeded {
			return
		}
		if warnFn != nil {
			warnFn(snap, threshold, formatHeapBudgetWarning(snap, threshold))
		}
		if norm.OnBudgetExceeded != nil {
			norm.OnBudgetExceeded(snap)
		}
	}

	go func() {
		defer close(doneCh)
		ticker := newTicker(norm.Interval)
		defer ticker.Stop()

		sample()

		for {
			select {
			case <-monCtx.Done():
				return
			case <-ticker.Chan():
				if monCtx.Err() != nil {
					return
				}
				sample()
			}
		}
	}()

	var stopOnce sync.Once
	return func() {
		stopOnce.Do(cancel)
	}, doneCh
}
