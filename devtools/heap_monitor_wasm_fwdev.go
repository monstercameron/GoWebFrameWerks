//go:build js && wasm && fwdev

package devtools

import (
	"context"
	"runtime"
	"strconv"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func init() {
	heapMonitorStartPlatform = startWasmHeapMonitor
}

func startWasmHeapMonitor(ctx context.Context, cfg HeapBudgetConfig) func() {
	stop, _ := startHeapMonitorWithDeps(
		ctx,
		cfg,
		runtime.ReadMemStats,
		time.Now,
		newStdHeapMonitorTicker,
		emitWasmHeapBudgetWarning,
	)
	return stop
}

func emitWasmHeapBudgetWarning(snap HeapSnapshot, thresholdBytes uint64, msg string) {
	detail := "highWater=" + formatBytesMiB(snap.HighWaterBytes) +
		" threshold=" + formatBytesMiB(thresholdBytes) +
		" numGC=" + strconv.FormatUint(uint64(snap.NumGC), 10)
	devhook.TraceMarker("Go GC", HeapBudgetWarningCode, "error", detail)

	global := js.Global()
	if cons := global.Get("console"); isJSObject(cons) {
		if cons.Get("warn").Type() == js.TypeFunction {
			safeCall(cons, "warn", msg)
			return
		}
		if cons.Get("log").Type() == js.TypeFunction {
			safeCall(cons, "log", msg)
		}
	}
}
