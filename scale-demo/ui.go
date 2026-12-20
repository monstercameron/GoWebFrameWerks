package main

import (
	"context"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

const scaleHandoffKey = "fw:handoff:./scale/"

// TelemetrySnapshot holds live Go runtime memory stats, WebAssembly linear
// memory bytes, and requestAnimationFrame smoothness metrics.
type TelemetrySnapshot struct {
	HeapAllocBytes  uint64
	HeapSysBytes    uint64
	NumGC           uint32
	LastGCPauseMs   float64
	LastGCWallMs    float64
	GCCPUPct        float64
	WasmLinearBytes uint64
	FrameDeltaMs    float64
	MaxFrameMs      float64
	DroppedFrames   uint64
	FPS             float64
	FrameHistory    []float64
}

// telemetryAccumulator tracks worst rAF frame spikes, dropped frames (>20ms),
// and main-thread wall-clock GC latency on single-threaded WebAssembly.
type telemetryAccumulator struct {
	mu            sync.Mutex
	maxFrameMs    float64
	droppedFrames uint64
	lastGCWallMs  float64
	lastGCNum     uint32
	windowMaxMs   float64
}

func (a *telemetryAccumulator) ObserveFrame(dt float64) {
	if a == nil || dt <= 0 {
		return
	}
	a.mu.Lock()
	if dt > a.maxFrameMs {
		a.maxFrameMs = dt
	}
	if dt > a.windowMaxMs {
		a.windowMaxMs = dt
	}
	if dt > 20.0 {
		a.droppedFrames++
	}
	a.mu.Unlock()
}

func (a *telemetryAccumulator) RecordGCWall(wallMs float64, numGC uint32) {
	if a == nil {
		return
	}
	if wallMs < 0 {
		wallMs = 0
	}
	a.mu.Lock()
	a.lastGCWallMs = wallMs
	if numGC > a.lastGCNum {
		a.lastGCNum = numGC
	}
	if wallMs > a.maxFrameMs {
		a.maxFrameMs = wallMs
	}
	if wallMs > 20.0 {
		a.droppedFrames++
	}
	a.mu.Unlock()
}

func (a *telemetryAccumulator) Snapshot(numGC uint32, currentDt, fallbackPauseMs float64) (maxFrameMs float64, droppedFrames uint64, lastGCWallMs float64) {
	if a == nil {
		return currentDt, 0, fallbackPauseMs
	}
	a.mu.Lock()
	if a.maxFrameMs == 0 && currentDt > 0 {
		a.maxFrameMs = currentDt
	}
	if numGC > a.lastGCNum {
		if a.windowMaxMs > 0 {
			a.lastGCWallMs = a.windowMaxMs
		} else if a.lastGCWallMs == 0 {
			a.lastGCWallMs = fallbackPauseMs
		}
		a.lastGCNum = numGC
	}
	a.windowMaxMs = 0
	maxFrameMs = a.maxFrameMs
	droppedFrames = a.droppedFrames
	lastGCWallMs = a.lastGCWallMs
	a.mu.Unlock()
	return maxFrameMs, droppedFrames, lastGCWallMs
}

// ChartPayload is pushed reactively to the Strict-CSP external Canvas widget.
type ChartPayload struct {
	Theme       string
	Buckets     [histBucketCount]uint32
	P95Us       uint32
	AvgUs       uint32
	MaxUs       uint32
	Matched     uint32
	FrameDeltas []float64
	FPS         float64
}

func chartPayloadEqual(a, b ChartPayload) bool {
	if a.Theme != b.Theme ||
		a.P95Us != b.P95Us ||
		a.AvgUs != b.AvgUs ||
		a.MaxUs != b.MaxUs ||
		a.Matched != b.Matched ||
		a.FPS != b.FPS ||
		a.Buckets != b.Buckets ||
		len(a.FrameDeltas) != len(b.FrameDeltas) {
		return false
	}
	for i := range a.FrameDeltas {
		if a.FrameDeltas[i] != b.FrameDeltas[i] {
			return false
		}
	}
	return true
}

func chartPayloadToJSMap(p ChartPayload) map[string]any {
	buckets := make([]uint32, len(p.Buckets))
	copy(buckets, p.Buckets[:])
	return map[string]any{
		"theme":       p.Theme,
		"buckets":     buckets,
		"p95Us":       p.P95Us,
		"avgUs":       p.AvgUs,
		"maxUs":       p.MaxUs,
		"matched":     p.Matched,
		"frameDeltas": p.FrameDeltas,
		"fps":         p.FPS,
	}
}

func renderInteropChartWidget(ctx context.Context, payload rx.Getter[ChartPayload]) h.Node {
	attrs := []h.Item{
		chartHostStyle,
		h.TestID("scale-chart-host"),
	}
	if !interop.IsBrowser() {
		attrs = append(attrs, h.Div(
			css.Style(
				css.Padding(css.Rem(1)),
				css.FontMono(),
				css.FontSizeXS(),
				css.Color(tokMuted),
			),
			h.Text(func(t *rx.Track) string {
				p := payload(t)
				return "Canvas Widget SSR Fallback · theme=" + p.Theme +
					" · matched=" + strconv.FormatUint(uint64(p.Matched), 10) +
					" · p95=" + strconv.FormatUint(uint64(p.P95Us), 10) + "us"
			}),
		))
	}

	return interop.Widget(ctx, interop.WidgetConfig[ChartPayload]{
		Name: "scale-chart",
		Tag:  "div",
		Script: &interop.ScriptPolicy{
			Src: "./chart_widget.js",
		},
		Props: payload,
		Equal: chartPayloadEqual,
		Attrs: attrs,
		Mount: func(_ context.Context, el *h.ElRef, initial ChartPayload) (any, error) {
			bridge, ok := interop.JSGlobal("__FW_SCALE_CHART__")
			if !ok {
				return nil, nil
			}
			handle, ok := interop.Call(bridge, "mount", el)
			if !ok || handle == nil {
				return nil, nil
			}
			interop.Call(handle, "update", chartPayloadToJSMap(initial))
			return handle, nil
		},
		Update: func(inst any, next ChartPayload) {
			if inst == nil {
				return
			}
			interop.Call(inst, "update", chartPayloadToJSMap(next))
		},
		Unmount: func(inst any) {
			if inst == nil {
				return
			}
			interop.Call(inst, "destroy")
		},
	})
}

// BenchResult stores a side-by-side 1-worker vs N-worker parallel.Map run.
type BenchResult struct {
	RunID        int
	WorkersUsed  int
	Chunks       int
	SingleMs     float64
	MultiMs      float64
	Speedup      float64
	TotalPrimes  uint64
	CombinedHash uint64
	ParityOK     bool
	UsingWorkers bool
}

// MemLabReport records before/peak/post-GC telemetry for the interactive Memory Lab.
type MemLabReport struct {
	Kind           string
	Summary        string
	HeapBeforeMB   float64
	HeapPeakMB     float64
	HeapAfterMB    float64
	LinearBeforeMB float64
	LinearAfterMB  float64
	GCWallMs       float64
	GCCPUPct       float64
	DurationMs     float64
	HasResult      bool
}

type memLabNode struct {
	next    *memLabNode
	prev    *memLabNode
	label   string
	payload [4]uint64
}

// Prevent compiler dead-store elimination during the interactive GC experiment.
var memLabSink uint64

func newScaleApp() *app.App {
	pool := parallel.NewPool(ScaleReg, parallel.WithWarmWorkers(2))
	return newScaleAppWithPool(pool)
}

func newScaleAppWithPool(pool *parallel.Pool) *app.App {
	mux := router.New(router.WithHashMode())

	page := func(ctx context.Context, _ *router.Context) h.Node {
		return renderScaleWorkbench(ctx, pool)
	}

	mux.NotFound(page)
	mux.HandleIndex(page)
	mux.Handle("/grid", page)
	mux.Handle("/compute", page)
	mux.Handle("/memory", page)

	return app.New(
		mux,
		app.WithBuildHash("1.0.0-scale"),
		app.WithParallel(pool),
		app.WithGlobalCSS(scaleThemeGlobals()...),
	)
}

func formatMB(bytes uint64) string {
	return strconv.FormatFloat(float64(bytes)/(1024*1024), 'f', 2, 64) + " MB"
}

func formatMs(ms float64) string {
	return strconv.FormatFloat(ms, 'f', 2, 64) + " ms"
}

func formatMs1(ms float64) string {
	return strconv.FormatFloat(ms, 'f', 1, 64) + " ms"
}

func measureGCWallMs() float64 {
	start := time.Now()
	runtime.GC()
	elapsed := time.Since(start)
	return float64(elapsed.Nanoseconds()) / 1e6
}

func formatPrice(cents uint32) string {
	dollars := cents / 100
	rem := cents % 100
	remStr := strconv.FormatUint(uint64(rem), 10)
	if rem < 10 {
		remStr = "0" + remStr
	}
	return "$" + strconv.FormatUint(uint64(dollars), 10) + "." + remStr
}

func formatCommaUint(v uint32) string {
	s := strconv.FormatUint(uint64(v), 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + len(s)/3)
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func formatHex32(v uint32) string {
	s := strconv.FormatUint(uint64(v), 16)
	for len(s) < 8 {
		s = "0" + s
	}
	return "0x" + strings.ToUpper(s)
}

func formatHex64(v uint64) string {
	s := strconv.FormatUint(v, 16)
	for len(s) < 16 {
		s = "0" + s
	}
	return "0x" + strings.ToUpper(s)
}

func safeName(table []string, idx uint8) string {
	if int(idx) < len(table) {
		return table[idx]
	}
	return "UNK"
}

func renderScaleWorkbench(ctx context.Context, pool *parallel.Pool) h.Node {
	rc := router.From(ctx)
	reducedMotion := anim.MotionPreference(ctx)

	// Theme state seeded from main showcase handoff (if present) and synced to document root
	initialTheme := "dark"
	if handoff, ok := router.ReadHandoff(ctx, scaleHandoffKey); ok {
		if t := handoff["theme"]; t == "light" || t == "dark" {
			initialTheme = t
		}
	}
	theme := rx.New(initialTheme)
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		syncDocumentTheme(theme.Get(t))
	})

	// Active focus filter derived from hash router path via router.From(ctx)
	activeSection := rx.NewMemo(ctx, func(t *rx.Track) string {
		if rc == nil {
			return "all"
		}
		switch rc.Location(t).Path {
		case "/grid":
			return "grid"
		case "/compute":
			return "compute"
		case "/memory":
			return "memory"
		default:
			return "all"
		}
	})

	navigateSection := func(path string) {
		if rc != nil {
			rc.Navigate(path)
		}
	}

	// Live Telemetry HUD state
	telAcc := &telemetryAccumulator{}
	telemetry := rx.NewEqual(readTelemetryNow(telAcc, 16.6, nil), func(_, _ TelemetrySnapshot) bool { return false })
	startTelemetryLoop(ctx, telAcc, func(snap TelemetrySnapshot) {
		telemetry.Set(snap)
	})

	// Dataset query controls (10k / 50k / 100k worker-resident rows)
	datasetSize := rx.New(uint32(100000))
	sectorFilter := rx.New(int32(-1))
	severityFilter := rx.New(int32(-1))
	sortMode := rx.New(SortByID)
	searchInput := rx.New("")
	windowOffset := rx.New(uint32(0))

	// Active visible window in rx.KeyedList + O(1) rx.Selector highlight
	rowsList := rx.NewKeyedList([]RowRecord{}, func(r RowRecord) uint32 { return r.ID })
	selectedRowID := rx.New(uint32(0))
	isSelected := rx.NewSelector(ctx, selectedRowID.Get)
	inspectedRow := rx.NewEqual[RowRecord](RowRecord{}, func(a, b RowRecord) bool { return a == b })
	drawerOpen := rx.New(false)
	pinnedRows := rx.NewKeyedList([]RowRecord{}, func(r RowRecord) uint32 { return r.ID })

	// Real mounted DOM row counter (updated via h.OnMount + rx.OnCleanup on virtual.List rows)
	mountedDOMRows := rx.New(0)

	// Latest worker query response summary
	queryMeta := rx.NewEqual(QueryResponse{TotalRows: 100000}, func(_, _ QueryResponse) bool { return false })

	// Third-party Canvas widget mount toggle (proves clean rx.OnCleanup disposal)
	chartMounted := rx.New(true)

	// Fault injection signal for isolated h.ErrorBoundary
	faultySandbox := rx.New(false)

	// Worker-backed 100k dataset query action (ActionLatest cancels stale queries cleanly)
	queryAction := rx.NewAction(
		ctx,
		func(actCtx context.Context, req QueryRequest) (QueryResponse, error) {
			rawReq := encodeQueryRequest(req)
			rawResp, err := QueryWindowTask.Run(actCtx, rawReq)
			if err != nil {
				return QueryResponse{}, err
			}
			return decodeQueryResponse(rawResp)
		},
		rx.WithConcurrency(rx.ActionLatest),
	)

	// queryLoaded flips once the first worker response lands, so the empty
	// state never claims "No rows matched" before a query has returned.
	queryLoaded := rx.New(false)

	// Apply query results in a single glitch-free rx.Batch
	rx.WatchSync(ctx, func(t *rx.Track) {
		resp, ok := queryAction.Data(t)
		if !ok {
			return
		}
		rx.Batch(ctx, func() {
			queryLoaded.Set(true)
			queryMeta.Set(resp)
			if resp.WindowOffset != windowOffset.Peek() {
				windowOffset.Set(resp.WindowOffset)
			}
			rowsList.SetAll(resp.Rows)
		})
	})

	dispatchQuery := func(resetOffset bool) {
		off := windowOffset.Peek()
		if resetOffset {
			off = 0
			windowOffset.Set(0)
		}
		queryAction.Submit(QueryRequest{
			TotalRows:      datasetSize.Peek(),
			SectorFilter:   sectorFilter.Peek(),
			SeverityFilter: severityFilter.Peek(),
			WindowOffset:   off,
			WindowLimit:    defaultPageSize,
			SortMode:       sortMode.Peek(),
			Search:         searchInput.Peek(),
		})
	}

	// Kick off initial 100,000-row worker query immediately after mount
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		// Read untracked so manual controls / explicit triggers govern queries cleanly.
		_ = datasetSize.Get(rx.Untracked())
		dispatchQuery(false)
	})

	// Multi-core 1-worker vs N-worker speedup benchmark action + history
	benchHistory := rx.NewKeyedList([]BenchResult{}, func(r BenchResult) int { return r.RunID })
	latestBench := rx.NewEqual(BenchResult{}, func(_, _ BenchResult) bool { return false })
	benchRunSeq := rx.New(0)

	benchAction := rx.NewAction(
		ctx,
		func(actCtx context.Context, _ struct{}) (BenchResult, error) {
			const (
				numChunks   = 16
				chunkStart  = uint32(120000)
				chunkStride = uint32(12000)
				fnvRounds   = uint32(220000)
			)

			buildInputs := func() []parallel.Bytes {
				items := make([]parallel.Bytes, numChunks)
				for i := 0; i < numChunks; i++ {
					items[i] = encodeComputeChunkReq(ComputeChunkReq{
						ChunkID: uint32(i + 1),
						Start:   chunkStart + uint32(i)*chunkStride,
						Count:   chunkStride,
						Rounds:  fnvRounds,
					})
				}
				return items
			}

			// 1) Baseline: strictly 1 worker concurrency
			t1 := time.Now()
			singleRaw, err := parallel.Map(actCtx, buildInputs(), ComputeChunkTask, parallel.WithConcurrency(1))
			if err != nil {
				return BenchResult{}, err
			}
			singleMs := float64(time.Since(t1).Microseconds()) / 1000.0
			if singleMs < 0.01 {
				singleMs = 0.01
			}

			var singlePrimes uint64
			var singleHash uint64
			for _, raw := range singleRaw {
				r, derr := decodeComputeChunkResp(raw)
				if derr != nil {
					return BenchResult{}, derr
				}
				singlePrimes += uint64(r.PrimeCount)
				singleHash ^= r.Hash
			}

			// 2) Parallel: full pool.WorkerCount() concurrency
			workers := 1
			usingWorkers := false
			if pool != nil {
				if wc := pool.WorkerCount(); wc > 0 {
					workers = wc
				}
				usingWorkers = pool.IsUsingWebWorkers()
			}

			tN := time.Now()
			multiRaw, err := parallel.Map(actCtx, buildInputs(), ComputeChunkTask, parallel.WithConcurrency(workers))
			if err != nil {
				return BenchResult{}, err
			}
			multiMs := float64(time.Since(tN).Microseconds()) / 1000.0
			if multiMs < 0.01 {
				multiMs = 0.01
			}

			var multiPrimes uint64
			var multiHash uint64
			for _, raw := range multiRaw {
				r, derr := decodeComputeChunkResp(raw)
				if derr != nil {
					return BenchResult{}, derr
				}
				multiPrimes += uint64(r.PrimeCount)
				multiHash ^= r.Hash
			}

			runID := benchRunSeq.Peek() + 1
			benchRunSeq.Set(runID)

			return BenchResult{
				RunID:        runID,
				WorkersUsed:  workers,
				Chunks:       numChunks,
				SingleMs:     singleMs,
				MultiMs:      multiMs,
				Speedup:      singleMs / multiMs,
				TotalPrimes:  multiPrimes,
				CombinedHash: multiHash,
				ParityOK:     singlePrimes == multiPrimes && singleHash == multiHash,
				UsingWorkers: usingWorkers,
			}, nil
		},
		rx.WithConcurrency(rx.ActionDrop),
	)

	rx.WatchSync(ctx, func(t *rx.Track) {
		res, ok := benchAction.Data(t)
		if !ok || res.RunID == 0 {
			return
		}
		rx.Batch(ctx, func() {
			latestBench.Set(res)
			benchHistory.Prepend(res)
			if benchHistory.PeekLen() > 5 {
				all := benchHistory.PeekAll()
				benchHistory.SetAll(all[:5])
			}
		})
	})

	// Spring-animated KPI bars (css.BindPercent) + marker (css.BindPx)
	singleBarSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		b := latestBench.Get(t)
		if b.RunID == 0 {
			return 12
		}
		return 100
	})

	multiBarSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		b := latestBench.Get(t)
		if b.RunID == 0 || b.SingleMs <= 0 {
			return 12
		}
		pct := (b.MultiMs / b.SingleMs) * 100.0
		if pct < 8 {
			pct = 8
		}
		if pct > 100 {
			pct = 100
		}
		return pct
	})

	heapRatioSpring := anim.NewSpringSignal(ctx, anim.SpringDefault, func(t *rx.Track) float64 {
		snap := telemetry.Get(t)
		if snap.WasmLinearBytes == 0 {
			return 20
		}
		pct := (float64(snap.HeapAllocBytes) / float64(snap.WasmLinearBytes)) * 100.0
		if pct < 4 {
			pct = 4
		}
		if pct > 100 {
			pct = 100
		}
		return pct
	})

	speedupPxSpring := anim.NewSpringSignal(ctx, anim.SpringBouncy, func(t *rx.Track) float64 {
		b := latestBench.Get(t)
		if b.RunID == 0 {
			return 0
		}
		px := math.Min(160, b.Speedup*34.0)
		if px < 10 {
			px = 10
		}
		return px
	})

	// Live Memory & GC Lab interactive experiments
	memLabReport := rx.NewEqual(MemLabReport{}, func(_, _ MemLabReport) bool { return false })

	workerQueryLabAction := rx.NewAction(
		ctx,
		func(actCtx context.Context, _ struct{}) (MemLabReport, error) {
			cur := telemetry.Peek()
			before := readTelemetryNow(telAcc, cur.FrameDeltaMs, cur.FrameHistory)
			t0 := time.Now()
			rawResp, err := QueryWindowTask.Run(actCtx, encodeQueryRequest(QueryRequest{
				TotalRows:      100000,
				SectorFilter:   sectorFilter.Peek(),
				SeverityFilter: severityFilter.Peek(),
				WindowOffset:   windowOffset.Peek(),
				WindowLimit:    defaultPageSize,
				SortMode:       sortMode.Peek(),
				Search:         searchInput.Peek(),
			}))
			if err != nil {
				return MemLabReport{}, err
			}
			resp, err := decodeQueryResponse(rawResp)
			if err != nil {
				return MemLabReport{}, err
			}
			durMs := float64(time.Since(t0).Microseconds()) / 1000.0
			after := readTelemetryNow(telAcc, cur.FrameDeltaMs, cur.FrameHistory)

			rx.Batch(ctx, func() {
				datasetSize.Set(100000)
				telemetry.Set(after)
				queryMeta.Set(resp)
				rowsList.SetAll(resp.Rows)
			})

			return MemLabReport{
				Kind:           "WORKER-100K",
				Summary:        "Scanned 100,000 flat worker-resident records off-thread and transferred only " + strconv.Itoa(len(resp.Rows)) + " rows (~" + strconv.Itoa(len(rawResp)/1024) + " KB) via Transferable parallel.Bytes. Main-thread Go Heap and Wasm Linear Memory remained flat!",
				HeapBeforeMB:   float64(before.HeapAllocBytes) / (1024 * 1024),
				HeapPeakMB:     float64(after.HeapAllocBytes) / (1024 * 1024),
				HeapAfterMB:    float64(after.HeapAllocBytes) / (1024 * 1024),
				LinearBeforeMB: float64(before.WasmLinearBytes) / (1024 * 1024),
				LinearAfterMB:  float64(after.WasmLinearBytes) / (1024 * 1024),
				GCWallMs:       after.LastGCWallMs,
				GCCPUPct:       after.GCCPUPct,
				DurationMs:     durMs,
				HasResult:      true,
			}, nil
		},
		rx.WithConcurrency(rx.ActionDrop),
	)

	gcSpikeLabAction := rx.NewAction(
		ctx,
		func(_ context.Context, _ struct{}) (MemLabReport, error) {
			cur := telemetry.Peek()
			before := readTelemetryNow(telAcc, cur.FrameDeltaMs, cur.FrameHistory)
			t0 := time.Now()

			const nodeCount = 200000
			nodes := make([]*memLabNode, nodeCount)
			var prev *memLabNode
			var checksum uint64
			for i := 0; i < nodeCount; i++ {
				n := &memLabNode{
					prev:    prev,
					label:   "node-" + strconv.Itoa(i),
					payload: [4]uint64{uint64(i), uint64(i * 3), uint64(i ^ 0x55aa), uint64(i + 17)},
				}
				if prev != nil {
					prev.next = n
				}
				nodes[i] = n
				prev = n
				checksum ^= n.payload[0] + uint64(len(n.label))
			}
			memLabSink ^= checksum
			peak := readTelemetryNow(telAcc, cur.FrameDeltaMs, cur.FrameHistory)

			// Release entire pointer graph and measure real monotonic wall-clock time across runtime.GC().
			prev = nil
			nodes = nil
			gcWallMs := measureGCWallMs()

			var msAfter runtime.MemStats
			runtime.ReadMemStats(&msAfter)
			telAcc.RecordGCWall(gcWallMs, msAfter.NumGC)

			after := readTelemetryNow(telAcc, cur.FrameDeltaMs, cur.FrameHistory)
			durMs := float64(time.Since(t0).Microseconds()) / 1000.0
			telemetry.Set(after)

			heapBeforeMB := float64(before.HeapAllocBytes) / (1024 * 1024)
			heapPeakMB := float64(peak.HeapAllocBytes) / (1024 * 1024)
			heapAfterMB := float64(after.HeapAllocBytes) / (1024 * 1024)
			linearBeforeMB := float64(before.WasmLinearBytes) / (1024 * 1024)
			linearAfterMB := float64(after.WasmLinearBytes) / (1024 * 1024)

			return MemLabReport{
				Kind: "MAIN-THREAD-GC-SPIKE",
				Summary: "runtime.GC() main-thread wall: " + formatMs(gcWallMs) +
					" · Heap: " + strconv.FormatFloat(heapPeakMB, 'f', 2, 64) +
					" -> " + strconv.FormatFloat(heapAfterMB, 'f', 2, 64) +
					" MB · Wasm Linear: " + strconv.FormatFloat(linearAfterMB, 'f', 2, 64) +
					" MB (never shrinks)",
				HeapBeforeMB:   heapBeforeMB,
				HeapPeakMB:     heapPeakMB,
				HeapAfterMB:    heapAfterMB,
				LinearBeforeMB: linearBeforeMB,
				LinearAfterMB:  linearAfterMB,
				GCWallMs:       gcWallMs,
				GCCPUPct:       after.GCCPUPct,
				DurationMs:     durMs,
				HasResult:      true,
			}, nil
		},
		rx.WithConcurrency(rx.ActionDrop),
	)

	rx.WatchSync(ctx, func(t *rx.Track) {
		if r, ok := workerQueryLabAction.Data(t); ok && r.HasResult {
			memLabReport.Set(r)
		}
	})
	rx.WatchSync(ctx, func(t *rx.Track) {
		if r, ok := gcSpikeLabAction.Data(t); ok && r.HasResult {
			memLabReport.Set(r)
		}
	})

	// Reactive payload for the Strict-CSP Canvas chart widget
	chartPayload := func(t *rx.Track) ChartPayload {
		q := queryMeta.Get(t)
		tel := telemetry.Get(t)
		return ChartPayload{
			Theme:       theme.Get(t),
			Buckets:     q.Histogram,
			P95Us:       q.P95LatUs,
			AvgUs:       q.AvgLatUs,
			MaxUs:       q.MaxLatUs,
			Matched:     q.MatchedCount,
			FrameDeltas: tel.FrameHistory,
			FPS:         tel.FPS,
		}
	}

	// Helper: open row inspector drawer
	openInspector := func(r RowRecord) {
		rx.Batch(ctx, func() {
			selectedRowID.Set(r.ID)
			inspectedRow.Set(r)
			drawerOpen.Set(true)
		})
	}

	togglePin := func(r RowRecord) {
		if _, exists := pinnedRows.Peek(r.ID); exists {
			pinnedRows.RemoveKey(r.ID)
			return
		}
		pinnedRows.Prepend(r)
	}

	// Worker pool live telemetry badge
	renderWorkerBadge := func() h.Node {
		usingWeb := false
		workerN := 1
		reason := ""
		if pool != nil {
			usingWeb = pool.IsUsingWebWorkers()
			workerN = pool.WorkerCount()
			reason = pool.FallbackReason()
		}
		if usingWeb {
			return h.Span(
				hudPillEmeraldStyle,
				h.TestID("hud-workers"),
				h.T(strconv.Itoa(workerN)+" Real Web Workers Active (Same-Binary)"),
			)
		}
		msg := "FW-PARALLEL-FALLBACK (" + strconv.Itoa(workerN) + " goroutine workers)"
		if reason != "" {
			msg = "FW-PARALLEL-FALLBACK: " + reason
		}
		return h.Span(
			hudPillWarnStyle,
			h.TestID("hud-workers"),
			h.T(msg),
		)
	}

	// Section navigation pills
	navTabBtn := func(path, secID, label string) h.Node {
		return h.Button(
			chipBtnStyle,
			h.Type("button"),
			h.BindAttr("aria-pressed", func(t *rx.Track) string {
				if activeSection.Get(t) == secID {
					return "true"
				}
				return "false"
			}),
			css.When(func(t *rx.Track) bool { return activeSection.Get(t) == secID },
				css.Bg(tokAccentTint),
				css.Color(tokCyanHi),
				css.BorderColor(tokBorderStrong),
			),
			h.Click(func() { navigateSection(path) }),
			h.T(label),
		)
	}

	// Section: 100k Virtualized Grid Card
	renderGridSection := func() h.Node {
		return h.Section(
			cardStyle,
			h.TestID("scale-grid-section"),
			h.Div(
				rowBetweenStyle,
				h.Div(
					colTightStyle,
					h.H2(sectionTitleStyle, h.T("1. Off-Thread 100,000-Row Worker Dataset & Virtualized Grid")),
					h.P(sectionSubStyle, h.T("The full 100,000-row flat pointer-free dataset lives inside Web Workers. Filters, search, O(N) counting sort, and P95 histograms execute off-thread; only a compact 500-row window crosses the wire as Transferable parallel.Bytes and virtual.List mounts ~20 live DOM nodes.")),
				),
				h.Div(
					rowWrapStyle,
					h.Span(badgeCyanStyle, h.T("virtual.List + rx.KeyedList + rx.Selector")),
					h.Span(badgeEmeraldStyle, h.Text(func(t *rx.Track) string {
						q := queryMeta.Get(t)
						return "Worker Scan: " + strconv.FormatFloat(float64(q.WorkerUs)/1000.0, 'f', 2, 64) + " ms"
					})),
				),
			),

			// Dataset size & live stats KPI strip
			h.Div(
				fourColKpiStyle,
				h.Div(
					subPanelStyle,
					h.Span(kpiLabelStyle, h.T("Worker-Resident Dataset")),
					h.Span(kpiValueStyle, h.Text(func(t *rx.Track) string {
						return formatCommaUint(queryMeta.Get(t).TotalRows) + " rows"
					})),
				),
				h.Div(
					subPanelStyle,
					h.Span(kpiLabelStyle, h.T("Matched After Filter")),
					h.Span(kpiValueStyle, h.Text(func(t *rx.Track) string {
						if !queryLoaded.Get(t) {
							return "..."
						}
						return formatCommaUint(queryMeta.Get(t).MatchedCount)
					})),
				),
				h.Div(
					subPanelStyle,
					h.Span(kpiLabelStyle, h.T("Live Mounted DOM Rows")),
					h.Div(
						rowWrapStyle,
						h.Span(css.Style(kpiValueStyle, css.Color(tokEmeraldHi)), h.TextInt(mountedDOMRows.Get)),
						h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.Text(func(t *rx.Track) string {
							return "/ " + formatCommaUint(queryMeta.Get(t).TotalRows)
						})),
					),
				),
				h.Div(
					subPanelStyle,
					h.Span(kpiLabelStyle, h.T("P95 / Avg Latency")),
					h.Span(kpiValueStyle, h.Text(func(t *rx.Track) string {
						q := queryMeta.Get(t)
						return strconv.FormatUint(uint64(q.P95LatUs), 10) + " / " + strconv.FormatUint(uint64(q.AvgLatUs), 10) + " us"
					})),
				),
			),

			// Controls bar: Dataset size, Sector, Severity, Sort, Search
			h.Div(
				subPanelStyle,
				h.Div(
					rowBetweenStyle,
					h.Div(
						rowWrapStyle,
						h.Span(kpiLabelStyle, h.T("Dataset Size:")),
						func() h.Node {
							sizes := []uint32{10000, 50000, 100000}
							items := make([]h.Item, 0, len(sizes)+1)
							items = append(items, rowWrapStyle)
							for _, sz := range sizes {
								sizeVal := sz
								items = append(items, h.Button(
									chipBtnStyle,
									h.Type("button"),
									h.TestID("size-"+strconv.FormatUint(uint64(sizeVal), 10)),
									h.BindAttr("aria-pressed", func(t *rx.Track) string {
										if datasetSize.Get(t) == sizeVal {
											return "true"
										}
										return "false"
									}),
									css.When(func(t *rx.Track) bool { return datasetSize.Get(t) == sizeVal },
										css.Bg(tokCyan),
										css.Color(tokCyanInk),
										css.BorderColor(tokCyan),
									),
									h.Click(func() {
										datasetSize.Set(sizeVal)
										dispatchQuery(true)
									}),
									h.T(formatCommaUint(sizeVal)),
								))
							}
							return h.Div(items...)
						}(),
					),
					h.Form(
						rowWrapStyle,
						h.Submit(func() { dispatchQuery(true) }),
						h.Input(
							inputStyle,
							h.Type("search"),
							h.Aria("label", "Search the 100,000-row dataset"),
							h.TestID("scale-search-input"),
							h.Placeholder("Search symbol, sector, region, or ID..."),
							h.BindValue(searchInput),
							h.On("input", func(_ h.Event) {
								dispatchQuery(true)
							}, h.Debounce(140*time.Millisecond)),
						),
						h.Button(btnPrimaryStyle, h.Type("submit"), h.T("Query Workers")),
						h.Button(btnBaseStyle, h.Type("button"), h.Click(func() {
							rx.Batch(ctx, func() {
								sectorFilter.Set(-1)
								severityFilter.Set(-1)
								sortMode.Set(SortByID)
								searchInput.Set("")
								windowOffset.Set(0)
							})
							dispatchQuery(true)
						}), h.T("Reset")),
					),
				),

				// Sector + Severity + Sort filters
				h.Div(
					rowBetweenStyle,
					h.Div(
						rowWrapStyle,
						h.Role("group"),
						h.Aria("label", "Sector"),
						h.Span(kpiLabelStyle, h.T("Sector:")),
						h.Button(
							chipBtnStyle,
							h.Type("button"),
							h.BindAttr("aria-pressed", func(t *rx.Track) string {
								if sectorFilter.Get(t) == -1 {
									return "true"
								}
								return "false"
							}),
							css.When(func(t *rx.Track) bool { return sectorFilter.Get(t) == -1 },
								css.Bg(tokAccentTint), css.Color(tokCyanHi), css.BorderColor(tokBorderStrong),
							),
							h.Click(func() {
								sectorFilter.Set(-1)
								dispatchQuery(true)
							}),
							h.T("ALL"),
						),
						func() h.Node {
							items := make([]h.Item, 0, len(sectorNames)+1)
							items = append(items, rowWrapStyle)
							for i, name := range sectorNames {
								secIdx := int32(i)
								secLabel := name
								items = append(items, h.Button(
									chipBtnStyle,
									h.Type("button"),
									h.BindAttr("aria-pressed", func(t *rx.Track) string {
										if sectorFilter.Get(t) == secIdx {
											return "true"
										}
										return "false"
									}),
									css.When(func(t *rx.Track) bool { return sectorFilter.Get(t) == secIdx },
										css.Bg(tokAccentTint), css.Color(tokCyanHi), css.BorderColor(tokBorderStrong),
									),
									h.Click(func() {
										sectorFilter.Set(secIdx)
										dispatchQuery(true)
									}),
									h.T(secLabel),
								))
							}
							return h.Div(items...)
						}(),
					),
					h.Div(
						rowWrapStyle,
						h.Role("group"),
						h.Aria("label", "Severity"),
						h.Span(kpiLabelStyle, h.T("Severity:")),
						h.Button(
							chipBtnStyle,
							h.Type("button"),
							h.BindAttr("aria-pressed", func(t *rx.Track) string {
								if severityFilter.Get(t) == -1 {
									return "true"
								}
								return "false"
							}),
							css.When(func(t *rx.Track) bool { return severityFilter.Get(t) == -1 },
								css.Bg(tokAccentTint), css.Color(tokCyanHi), css.BorderColor(tokBorderStrong),
							),
							h.Click(func() {
								severityFilter.Set(-1)
								dispatchQuery(true)
							}),
							h.T("ALL"),
						),
						func() h.Node {
							items := make([]h.Item, 0, len(severityNames)+1)
							items = append(items, rowWrapStyle)
							for i, name := range severityNames {
								sevIdx := int32(i)
								sevLabel := name
								items = append(items, h.Button(
									chipBtnStyle,
									h.Type("button"),
									h.BindAttr("aria-pressed", func(t *rx.Track) string {
										if severityFilter.Get(t) == sevIdx {
											return "true"
										}
										return "false"
									}),
									css.When(func(t *rx.Track) bool { return severityFilter.Get(t) == sevIdx },
										css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber),
									),
									h.Click(func() {
										severityFilter.Set(sevIdx)
										dispatchQuery(true)
									}),
									h.T(sevLabel),
								))
							}
							return h.Div(items...)
						}(),
					),
					h.Div(
						rowWrapStyle,
						h.Role("group"),
						h.Aria("label", "Sort"),
						h.Span(kpiLabelStyle, h.T("Sort:")),
						func() h.Node {
							items := make([]h.Item, 0, len(sortModeLabels)+1)
							items = append(items, rowWrapStyle)
							for i, label := range sortModeLabels {
								modeVal := uint8(i)
								modeLabel := label
								items = append(items, h.Button(
									chipBtnStyle,
									h.Type("button"),
									h.BindAttr("aria-pressed", func(t *rx.Track) string {
										if sortMode.Get(t) == modeVal {
											return "true"
										}
										return "false"
									}),
									css.When(func(t *rx.Track) bool { return sortMode.Get(t) == modeVal },
										css.Bg(tokEmeraldTint), css.Color(tokEmeraldHi), css.BorderColor(tokEmerald),
									),
									h.Click(func() {
										sortMode.Set(modeVal)
										dispatchQuery(true)
									}),
									h.T(modeLabel),
								))
							}
							return h.Div(items...)
						}(),
					),
				),
			),

			// Pinned watchlist (anim.ForFLIP)
			h.If(
				func(t *rx.Track) bool { return pinnedRows.Len(t) > 0 },
				func(_ context.Context) h.Node {
					return h.Div(
						subPanelStyle,
						h.Div(
							rowBetweenStyle,
							h.Span(kpiLabelStyle, h.T("Pinned Watchlist (anim.ForFLIP batched reordering):")),
							h.Div(
								rowWrapStyle,
								h.Button(btnBaseStyle, h.Type("button"), h.Click(func() {
									all := pinnedRows.PeekAll()
									for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
										all[i], all[j] = all[j], all[i]
									}
									pinnedRows.SetAll(all)
								}), h.T("Reverse FLIP")),
								h.Button(btnBaseStyle, h.Type("button"), h.Click(func() {
									pinnedRows.Clear()
								}), h.T("Clear Pins")),
							),
						),
						h.Div(
							pinnedListStyle,
							anim.ForFLIP(pinnedRows, flipOpts, func(_ context.Context, item rx.Read[RowRecord], _ rx.Read[int]) h.Node {
								rec := item.Peek()
								return h.Div(
									pinnedCardStyle,
									h.Span(h.T("#"+strconv.FormatUint(uint64(rec.ID), 10)+" "+safeName(symbolNames[:], rec.Symbol))),
									h.Span(css.Style(css.Color(tokCyanHi)), h.T(strconv.FormatUint(uint64(rec.LatencyUs), 10)+"us")),
									h.Button(btnBaseStyle, h.Type("button"), h.Click(func() { openInspector(item.Peek()) }), h.T("Inspect")),
									h.Button(btnDangerStyle, h.Type("button"), h.Click(func() { pinnedRows.RemoveKey(rec.ID) }), h.T("×")),
								)
							}),
						),
					)
				},
			),

			// Window Pager Bar across all 100k worker-resident rows
			h.Div(
				rowBetweenStyle,
				h.Span(
					css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)),
					h.Role("status"),
					h.Text(func(t *rx.Track) string {
						if !queryLoaded.Get(t) {
							if err := queryAction.Err(t); err != nil {
								return "The worker query failed: " + err.Error()
							}
							return "Loading 100,000 rows from the Web Workers..."
						}
						q := queryMeta.Get(t)
						if q.MatchedCount == 0 {
							return "No rows matched the current filter."
						}
						startRow := q.WindowOffset + 1
						endRow := q.WindowOffset + uint32(len(q.Rows))
						if endRow > q.MatchedCount {
							endRow = q.MatchedCount
						}
						return "Showing window #" + formatCommaUint(startRow) + "–#" + formatCommaUint(endRow) +
							" of " + formatCommaUint(q.MatchedCount) + " matched (click any row to open Portal Inspector)"
					}),
				),
				h.Div(
					rowWrapStyle,
					h.Button(btnBaseStyle, h.Type("button"), h.Click(func() {
						cur := windowOffset.Peek()
						if cur >= defaultPageSize {
							windowOffset.Set(cur - defaultPageSize)
						} else {
							windowOffset.Set(0)
						}
						dispatchQuery(false)
					}), h.T("← Prev 500")),
					h.Button(btnBaseStyle, h.Type("button"), h.Click(func() {
						matched := queryMeta.Peek().MatchedCount
						next := windowOffset.Peek() + defaultPageSize
						if next < matched {
							windowOffset.Set(next)
							dispatchQuery(false)
						}
					}), h.T("Next 500 →")),
					h.Button(chipBtnStyle, h.Type("button"), h.Click(func() {
						matched := queryMeta.Peek().MatchedCount
						if matched > defaultPageSize {
							windowOffset.Set(matched / 2)
							dispatchQuery(false)
						}
					}), h.T("Jump 50%")),
					h.Button(chipBtnStyle, h.Type("button"), h.Click(func() {
						matched := queryMeta.Peek().MatchedCount
						if matched > defaultPageSize {
							windowOffset.Set(matched - defaultPageSize)
							dispatchQuery(false)
						}
					}), h.T("Jump Tail")),
				),
			),

			// Virtualized Grid Table Frame
			h.Div(
				gridViewportFrameStyle,
				h.Div(
					gridHeaderRowStyle,
					h.Span(h.T("ROW ID")),
					h.Span(h.T("SYMBOL")),
					h.Span(h.T("SECTOR")),
					h.Span(h.T("REGION")),
					h.Span(h.T("SEVERITY")),
					h.Span(h.T("PRICE")),
					h.Span(h.T("VOLUME")),
					h.Span(h.T("LATENCY")),
					h.Span(h.T("ACTION")),
				),
				h.Div(
					gridScrollWrapStyle,
					virtual.List(
						ctx,
						rowsList,
						virtual.Options{
							ItemHeight:     40,
							Overscan:       4,
							ViewportHeight: 440,
						},
						func(rowCtx context.Context, item rx.Read[RowRecord], _ rx.Read[int]) h.Node {
							rowID := item.Peek().ID
							return h.Div(
								gridRowStyle,
								h.TestID("scale-virtual-row"),
								css.When(
									func(t *rx.Track) bool { return isSelected.IsSelected(t, rowID) },
									css.Bg(tokAccentTint),
									css.Color(tokFg),
								),
								h.OnMount(func(mCtx context.Context, _ *h.ElRef) {
									mountedDOMRows.Update(func(n int) int { return n + 1 })
									rx.OnCleanup(mCtx, func() {
										mountedDOMRows.Update(func(n int) int {
											if n > 0 {
												return n - 1
											}
											return 0
										})
									})
								}),
								h.Role("button"),
								h.TabIndex(0),
								h.Click(func() {
									openInspector(item.Peek())
								}),
								h.OnKeyDown(func(ev h.Event) {
									if ev.Key() == "Enter" || ev.Key() == " " {
										ev.PreventDefault()
										openInspector(item.Peek())
									}
								}),
								h.Span(css.Style(css.Color(tokMuted)), h.Text(func(t *rx.Track) string {
									return "#" + strconv.FormatUint(uint64(item.Get(t).ID), 10)
								})),
								h.Span(css.Style(css.FontBold(), css.Color(tokFg)), h.Text(func(t *rx.Track) string {
									return safeName(symbolNames[:], item.Get(t).Symbol)
								})),
								h.Span(h.Text(func(t *rx.Track) string {
									return safeName(sectorNames[:], item.Get(t).Sector)
								})),
								h.Span(css.Style(css.Color(tokMuted)), h.Text(func(t *rx.Track) string {
									return safeName(regionNames[:], item.Get(t).Region)
								})),
								h.Span(
									badgeEmeraldStyle,
									css.When(func(t *rx.Track) bool { return item.Get(t).Severity == 1 },
										css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber),
									),
									css.When(func(t *rx.Track) bool { return item.Get(t).Severity >= 2 },
										css.Bg(tokRoseTint), css.Color(tokRoseHi), css.BorderColor(tokRose),
									),
									h.Text(func(t *rx.Track) string {
										return safeName(severityNames[:], item.Get(t).Severity)
									}),
								),
								h.Span(h.Text(func(t *rx.Track) string {
									return formatPrice(item.Get(t).PriceCents)
								})),
								h.Span(h.Text(func(t *rx.Track) string {
									return formatCommaUint(item.Get(t).Volume)
								})),
								h.Span(
									css.Style(css.Color(tokCyanHi)),
									css.When(func(t *rx.Track) bool { return item.Get(t).LatencyUs >= 2400 },
										css.Color(tokAmberHi),
									),
									css.When(func(t *rx.Track) bool { return item.Get(t).LatencyUs >= 6600 },
										css.Color(tokRoseHi), css.FontBold(),
									),
									h.Text(func(t *rx.Track) string {
										return strconv.FormatUint(uint64(item.Get(t).LatencyUs), 10) + " us"
									}),
								),
								h.Button(
									btnBaseStyle,
									h.Type("button"),
									h.On("click", func(ev h.Event) {
										ev.StopPropagation()
										openInspector(item.Peek())
									}),
									h.T("Inspect"),
								),
							)
						},
					),
				),
			),
		)
	}

	// Section: Multi-Core 1 Worker vs N Workers Speedup Benchmark + Strict-CSP Canvas Widget
	renderComputeAndChartSection := func() h.Node {
		return h.Div(
			twoColGridStyle,
			// Left: 1 Worker vs N Workers Speedup Benchmark
			h.Section(
				cardStyle,
				h.TestID("scale-benchmark-section"),
				h.Div(
					rowBetweenStyle,
					h.Div(
						colTightStyle,
						h.H2(sectionTitleStyle, h.T("2. Multi-Core Speedup Benchmark (parallel.Map)")),
						h.P(sectionSubStyle, h.T("Runs 16 deterministic prime-sieve + iterative FNV-1a avalanche chunks with WithConcurrency(1) vs WithConcurrency(pool.WorkerCount()), proving real multi-core speedup and bit-identical checksum parity.")),
					),
					h.Button(
						btnPrimaryStyle,
						h.Type("button"),
						h.TestID("run-speedup-bench"),
						h.DisabledIf(benchAction.IsPending),
						h.Click(func() { benchAction.Submit(struct{}{}) }),
						h.Text(func(t *rx.Track) string {
							if benchAction.IsPending(t) {
								return "Crunching on Web Workers..."
							}
							return "Run 1 Worker vs N Workers Speedup Benchmark"
						}),
					),
				),

				anim.Presence(
					func(t *rx.Track) bool {
						return benchAction.IsPending(t) || latestBench.Get(t).RunID > 0
					},
					bannerTrans,
					func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
						return h.Div(
							statusBannerStyle,
							h.Span(h.Text(func(t *rx.Track) string {
								if benchAction.IsPending(t) {
									return "Executing 16 deterministic chunks across Web Workers while UI stays at 60fps..."
								}
								b := latestBench.Get(t)
								parity := "PARITY MATCH"
								if !b.ParityOK {
									parity = "MISMATCH"
								}
								return "Measured Speedup: " + strconv.FormatFloat(b.Speedup, 'f', 2, 64) +
									"x (" + strconv.Itoa(b.WorkersUsed) + " workers · " + parity + " · " +
									strconv.FormatUint(b.TotalPrimes, 10) + " primes)"
							})),
							h.Span(badgeCyanStyle, h.Text(func(t *rx.Track) string {
								return phase.Get(t).String()
							})),
						)
					},
				),

				// Spring-animated comparison bars (css.BindPercent + css.BindPx)
				h.Div(
					subPanelStyle,
					h.Div(
						rowBetweenStyle,
						h.Span(kpiLabelStyle, h.T("1 Worker Baseline (WithConcurrency(1))")),
						h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokAmberHi)), h.Text(func(t *rx.Track) string {
							b := latestBench.Get(t)
							if b.RunID == 0 {
								return "Not run yet"
							}
							return formatMs(b.SingleMs)
						})),
					),
					h.Div(
						meterTrackStyle,
						h.Div(
							meterFillSingleStyle,
							css.BindPercent("--scale-bar-single", singleBarSpring.Get),
						),
					),
					h.Div(
						rowBetweenStyle,
						h.Span(kpiLabelStyle, h.Text(func(t *rx.Track) string {
							wc := 1
							if pool != nil && pool.WorkerCount() > 0 {
								wc = pool.WorkerCount()
							}
							return strconv.Itoa(wc) + " Workers Parallel (WithConcurrency(pool.WorkerCount()))"
						})),
						h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokEmeraldHi)), h.Text(func(t *rx.Track) string {
							b := latestBench.Get(t)
							if b.RunID == 0 {
								return "Not run yet"
							}
							return formatMs(b.MultiMs) + " (" + strconv.FormatFloat(b.Speedup, 'f', 2, 64) + "x)"
						})),
					),
					h.Div(
						meterTrackStyle,
						h.Div(
							meterFillMultiStyle,
							css.BindPercent("--scale-bar-multi", multiBarSpring.Get),
						),
					),
					h.Div(
						rowBetweenStyle,
						h.Span(kpiLabelStyle, h.T("Spring Speedup Vector (css.BindPx):")),
						h.Div(
							css.Style(css.Width(css.Px(180)), css.Height(css.Px(16)), css.DisplayFlex(), css.ItemsCenter(), css.Bg(tokBg), css.RadiusFull(), css.PaddingX(css.Px(4)), css.Border("1px solid "+tokBorder)),
							h.Div(
								springMarkerDotStyle,
								css.BindPx("--scale-spring-px", speedupPxSpring.Get),
							),
						),
					),
				),

				// Run history using h.For
				h.If(
					func(t *rx.Track) bool { return benchHistory.Len(t) > 0 },
					func(_ context.Context) h.Node {
						return h.Div(
							colTightStyle,
							h.Span(kpiLabelStyle, h.T("Recent Benchmark Runs (h.For keyed list):")),
							h.For(benchHistory, func(_ context.Context, item rx.Read[BenchResult], _ rx.Read[int]) h.Node {
								return h.Div(
									css.Style(
										css.DisplayFlex(),
										css.JustifyBetween(),
										css.ItemsCenter(),
										css.PaddingX(css.Rem(0.65)),
										css.PaddingY(css.Rem(0.35)),
										css.Radius(css.Var("--fw-radius-sm")),
										css.Bg(tokBg),
										css.Border("1px solid "+tokBorder),
										css.FontMono(),
										css.FontSizeXS(),
									),
									h.Span(h.Text(func(t *rx.Track) string {
										r := item.Get(t)
										return "Run #" + strconv.Itoa(r.RunID) + " · 1w: " + formatMs(r.SingleMs) + " → " + strconv.Itoa(r.WorkersUsed) + "w: " + formatMs(r.MultiMs)
									})),
									h.Span(badgeEmeraldStyle, h.Text(func(t *rx.Track) string {
										r := item.Get(t)
										return strconv.FormatFloat(r.Speedup, 'f', 2, 64) + "x · " + formatHex64(r.CombinedHash)[:10]
									})),
								)
							}),
						)
					},
				),
			),

			// Right: Strict-CSP Third-Party JS Canvas Widget
			h.Section(
				cardStyle,
				h.TestID("scale-chart-section"),
				h.Div(
					rowBetweenStyle,
					h.Div(
						colTightStyle,
						h.H2(sectionTitleStyle, h.T("3. Strict-CSP Third-Party JS Canvas Widget")),
						h.P(sectionSubStyle, h.T("External vanilla JS widget (chart_widget.js, script-src 'self', zero eval, zero inline scripts) mounted via web/interop.Widget (h.OnMount + rx.WatchSync + rx.OnCleanup).")),
					),
					h.Button(
						btnBaseStyle,
						h.Type("button"),
						h.TestID("toggle-chart-mount"),
						h.Click(func() { chartMounted.Set(!chartMounted.Peek()) }),
						h.Text(func(t *rx.Track) string {
							if chartMounted.Get(t) {
								return "Unmount Widget (Test Cleanup)"
							}
							return "Remount Canvas Widget"
						}),
					),
				),
				h.IfElse(
					chartMounted.Get,
					func(wCtx context.Context) h.Node {
						return renderInteropChartWidget(wCtx, chartPayload)
					},
					func(_ context.Context) h.Node {
						return h.Div(
							subPanelStyle,
							h.Strong(css.Style(css.FontSizeSM(), css.Color(tokAmberHi)), h.T("Widget Unmounted via rx.OnCleanup")),
							h.P(sectionSubStyle, h.T("handle.destroy() disconnected ResizeObserver and removed the <canvas> node cleanly. Click 'Remount Canvas Widget' to verify idempotent remounting.")),
						)
					},
				),
				h.Div(
					rowBetweenStyle,
					h.Span(badgeCyanStyle, h.T("web/interop.Widget · h.OnMount + rx.WatchSync + rx.OnCleanup")),
					h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.Text(func(t *rx.Track) string {
						tel := telemetry.Get(t)
						return "rAF EMA: " + strconv.FormatFloat(tel.FrameDeltaMs, 'f', 1, 64) + " ms (" + strconv.FormatFloat(tel.FPS, 'f', 0, 64) + " FPS)"
					})),
				),
			),
		)
	}

	// Section: Live Memory & GC Lab + Isolated ErrorBoundary
	renderMemoryAndFaultSection := func() h.Node {
		return h.Div(
			twoColGridStyle,
			// Left: Interactive Main-Thread Memory & GC Lab
			h.Section(
				cardStyle,
				h.TestID("scale-memory-lab"),
				h.Div(
					colTightStyle,
					h.H2(sectionTitleStyle, h.T("4. Live Main-Thread Memory & GC Lab")),
					h.P(sectionSubStyle, h.T("Verify Go/WebAssembly memory physics firsthand: Go's GC reclaims HeapAlloc cleanly, but WebAssembly Linear Memory (memory.grow) NEVER shrinks. Keeping 100k records in flat worker-resident arrays avoids permanent main-thread high-water marks.")),
					h.P(sectionSubStyle, h.T("Single-threaded Wasm GC note: concurrent GC marking executes on the main thread and surfaces as rAF frame jitter (Max Frame / Drops >20ms) and runtime.GC() wall-clock time rather than stop-the-world MemStats.PauseNs.")),
				),
				h.Div(
					rowWrapStyle,
					h.Button(
						btnEmeraldStyle,
						h.Type("button"),
						h.TestID("lab-worker-query"),
						h.DisabledIf(workerQueryLabAction.IsPending),
						h.Click(func() { workerQueryLabAction.Submit(struct{}{}) }),
						h.Text(func(t *rx.Track) string {
							if workerQueryLabAction.IsPending(t) {
								return "Running 100k Worker Query..."
							}
							return "Run 100k Query in Web Workers (Zero Main-Thread Heap Spike)"
						}),
					),
					h.Button(
						btnAmberStyle,
						h.Type("button"),
						h.TestID("lab-gc-spike"),
						h.DisabledIf(gcSpikeLabAction.IsPending),
						h.Click(func() { gcSpikeLabAction.Submit(struct{}{}) }),
						h.Text(func(t *rx.Track) string {
							if gcSpikeLabAction.IsPending(t) {
								return "Allocating 200k Pointer Nodes..."
							}
							return "Allocate 200k Main-Thread Pointer Nodes + Force GC"
						}),
					),
				),
				h.Div(
					subPanelStyle,
					h.Div(
						rowBetweenStyle,
						h.Span(kpiLabelStyle, h.T("Live HeapAlloc / Wasm Linear Memory Utilization")),
						h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokCyanHi)), h.Text(func(t *rx.Track) string {
							s := telemetry.Get(t)
							return formatMB(s.HeapAllocBytes) + " / " + formatMB(s.WasmLinearBytes) +
								" · GC CPU: " + strconv.FormatFloat(s.GCCPUPct, 'f', 1, 64) + "%"
						})),
					),
					h.Div(
						meterTrackStyle,
						h.Div(
							meterFillHeapStyle,
							css.BindPercent("--scale-bar-heap", heapRatioSpring.Get),
						),
					),
				),
				anim.Presence(
					func(t *rx.Track) bool { return memLabReport.Get(t).HasResult },
					bannerTrans,
					func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
						return h.Div(
							subPanelStyle,
							h.Div(
								rowBetweenStyle,
								h.Span(
									badgeEmeraldStyle,
									css.When(func(t *rx.Track) bool { return memLabReport.Get(t).Kind == "MAIN-THREAD-GC-SPIKE" },
										css.Bg(tokAmberTint), css.Color(tokAmberHi), css.BorderColor(tokAmber),
									),
									h.Text(func(t *rx.Track) string { return memLabReport.Get(t).Kind }),
								),
								h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.Text(func(t *rx.Track) string {
									r := memLabReport.Get(t)
									return "Elapsed: " + formatMs(r.DurationMs) +
										" · Main-Thread GC Wall: " + formatMs(r.GCWallMs) +
										" · GC CPU: " + strconv.FormatFloat(r.GCCPUPct, 'f', 1, 64) + "%"
								})),
							),
							h.Div(
								css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokFg)),
								h.Text(func(t *rx.Track) string {
									r := memLabReport.Get(t)
									return "Go HeapAlloc: " + strconv.FormatFloat(r.HeapBeforeMB, 'f', 2, 64) +
										" MB → Peak " + strconv.FormatFloat(r.HeapPeakMB, 'f', 2, 64) +
										" MB → Post-GC " + strconv.FormatFloat(r.HeapAfterMB, 'f', 2, 64) + " MB"
								}),
							),
							h.Div(
								css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokCyanHi)),
								h.Text(func(t *rx.Track) string {
									r := memLabReport.Get(t)
									return "Wasm Linear Memory High-Water Mark: " + strconv.FormatFloat(r.LinearBeforeMB, 'f', 2, 64) +
										" MB → " + strconv.FormatFloat(r.LinearAfterMB, 'f', 2, 64) + " MB"
								}),
							),
							h.P(sectionSubStyle, h.Text(func(t *rx.Track) string { return memLabReport.Get(t).Summary })),
						)
					},
				),
			),

			// Right: Isolated h.ErrorBoundary Fault-Injection Sandbox
			h.Section(
				cardStyle,
				h.TestID("scale-fault-section"),
				h.Div(
					rowBetweenStyle,
					h.Div(
						colTightStyle,
						h.H2(sectionTitleStyle, h.T("5. Isolated ErrorBoundary Fault Containment")),
						h.P(sectionSubStyle, h.T("Trigger a deliberate runtime panic inside this isolated widget to confirm GoWebFrameWerks contains crashes locally without tearing down the 100k grid, Web Workers, or Telemetry HUD.")),
					),
					h.Button(
						btnDangerStyle,
						h.Type("button"),
						h.TestID("inject-fault-btn"),
						h.Click(func() { faultySandbox.Set(true) }),
						h.T("Inject Widget Panic"),
					),
				),
				h.ErrorBoundary(
					func(err error, reset func()) h.Node {
						return h.Div(
							css.Style(
								css.Padding(css.Rem(1)),
								css.Radius(css.Var("--fw-radius-md")),
								css.Bg(tokRoseTint),
								css.Border("1px solid "+tokRose),
								css.DisplayFlex(),
								css.FlexCol(),
								css.Gap(css.Var("--fw-space-sm")),
							),
							h.Span(badgeRoseStyle, h.T("ERROR BOUNDARY CONTAINED PANIC")),
							h.P(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokFg), css.Margin(css.Zero)), h.T(err.Error())),
							h.P(sectionSubStyle, h.T("Notice the 100,000-row virtualized grid, Web Worker pool, Canvas chart, and live Telemetry HUD stayed 100% operational!")),
							h.Div(
								rowWrapStyle,
								h.Button(
									btnEmeraldStyle,
									h.Type("button"),
									h.TestID("recover-fault-btn"),
									h.Click(func() {
										faultySandbox.Set(false)
										reset()
									}),
									h.T("Recover Isolated Widget"),
								),
							),
						)
					},
					func(bCtx context.Context) h.Node {
						if faultySandbox.Peek() {
							panic("scale-demo: simulated telemetry decoder fault")
						}
						rx.WatchSync(bCtx, func(t *rx.Track) {
							if faultySandbox.Get(t) {
								if owner, ok := rx.OwnerFromContext(bCtx); ok && owner != nil {
									owner.ReportError(&app.PanicError{Value: "scale-demo: simulated telemetry decoder fault"})
								}
							}
						})
						return h.Div(
							subPanelStyle,
							h.Div(
								rowBetweenStyle,
								h.Span(badgeEmeraldStyle, h.T("SANDBOX HEALTHY")),
								h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T("Owner Scope: Isolated")),
							),
							h.P(sectionSubStyle, h.T("All signals, reactive watchers, and child effects inside this ErrorBoundary own a dedicated rx.Owner subtree. Clicking 'Inject Widget Panic' escalates cleanly to the fallback boundary and can be reset deterministically.")),
							h.Div(
								css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokCyanHi)),
								h.Text(func(t *rx.Track) string {
									return "Live Grid Window Rows: " + strconv.Itoa(rowsList.Len(t)) +
										" · Pinned: " + strconv.Itoa(pinnedRows.Len(t)) +
										" · GC Count: " + strconv.FormatUint(uint64(telemetry.Get(t).NumGC), 10)
								}),
							),
						)
					},
				),
			),
		)
	}

	return h.Div(
		shellStyle,
		h.BindAttr("data-theme", theme.Get),

		// Sticky Header + Live Telemetry HUD
		h.Header(
			stickyHeaderStyle,
			h.Div(
				headerInnerStyle,
				h.Div(
					headerTopRowStyle,
					h.Div(
						brandGroupStyle,
						h.Img(brandLogoStyle, h.Src("../assets/logo.png"), h.Alt("GoWebFrameWerks logo")),
						h.Div(
							colTightStyle,
							h.H1(brandTitleStyle, h.T("GoWebFrameWerks · Scaling Workbench (Standalone Wasm Bundle)")),
							h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T("site-dist/scale/scale.wasm · Zero VDOM · Zero encoding/json · Zero rpc · Same-Binary Web Workers")),
						),
					),
					h.Div(
						rowWrapStyle,
						h.A(
							btnBaseStyle,
							h.Href("../"),
							h.T("← Main Showcase"),
						),
						h.Span(
							hudPillStyle,
							h.Text(func(t *rx.Track) string {
								if reducedMotion(t) {
									return "Motion: Reduced"
								}
								return "Motion: Full"
							}),
						),
						h.Button(
							btnBaseStyle,
							h.Type("button"),
							h.TestID("scale-theme-toggle"),
							h.Click(func() {
								if theme.Peek() == "dark" {
									theme.Set("light")
								} else {
									theme.Set("dark")
								}
							}),
							h.Text(func(t *rx.Track) string {
								if theme.Get(t) == "light" {
									return "☾ Dark Tokens"
								}
								return "☀ Light Tokens"
							}),
						),
					),
				),

				// Live Telemetry HUD Strip
				h.Div(
					hudStripStyle,
					h.TestID("telemetry-hud"),
					renderWorkerBadge(),
					h.Span(
						hudPillCyanStyle,
						h.TestID("hud-heap"),
						h.Text(func(t *rx.Track) string {
							s := telemetry.Get(t)
							return "Go Heap: " + formatMB(s.HeapAllocBytes) +
								" · GC #" + strconv.FormatUint(uint64(s.NumGC), 10) +
								" · Last GC Wall: " + formatMs(s.LastGCWallMs)
						}),
					),
					h.Span(
						hudPillStyle,
						h.TestID("hud-wasm-mem"),
						h.Text(func(t *rx.Track) string {
							return "Wasm Linear HWM: " + formatMB(telemetry.Get(t).WasmLinearBytes)
						}),
					),
					h.Span(
						hudPillStyle,
						h.TestID("hud-raf"),
						h.Text(func(t *rx.Track) string {
							s := telemetry.Get(t)
							return "Max Frame: " + formatMs1(s.MaxFrameMs) +
								" · Drops (>20ms): " + strconv.FormatUint(s.DroppedFrames, 10)
						}),
					),
				),
			),
		),

		// Main Content
		h.Main(
			mainContainerStyle,

			// Multi-Binary Area Split Architecture Banner + Hash-Router Section Switcher
			h.Div(
				archBannerStyle,
				h.Div(
					colTightStyle,
					h.Div(
						rowWrapStyle,
						h.Span(badgeCyanStyle, h.T("MULTI-BINARY AREA SPLIT")),
						h.Span(badgeEmeraldStyle, h.T("ZERO BLOAT IMPORTS")),
						h.Span(badgeAmberStyle, h.T("NO COOP/COEP NEEDED")),
					),
					h.P(sectionSubStyle, h.T("Standalone production Wasm bundle isolating heavy 100k-row worker compute, virtualized DOM rendering, live memory telemetry, and Strict-CSP canvas integration from the primary marketing bundle.")),
				),
				h.Nav(
					rowWrapStyle,
					h.Aria("label", "Workbench section focus"),
					navTabBtn("/", "all", "All Panels"),
					navTabBtn("/grid", "grid", "100k Grid"),
					navTabBtn("/compute", "compute", "Workers & Canvas"),
					navTabBtn("/memory", "memory", "Memory Lab & Faults"),
				),
			),

			// Route-aware h.Switch showing either full executive workbench or focused section
			h.Switch(
				activeSection.Get,
				h.Case("grid", func(_ context.Context) h.Node {
					return renderGridSection()
				}),
				h.Case("compute", func(_ context.Context) h.Node {
					return renderComputeAndChartSection()
				}),
				h.Case("memory", func(_ context.Context) h.Node {
					return renderMemoryAndFaultSection()
				}),
				h.Default[string](func(_ context.Context) h.Node {
					return h.Div(
						css.Style(css.DisplayFlex(), css.FlexCol(), css.Gap(css.Var("--fw-space-lg"))),
						renderGridSection(),
						renderComputeAndChartSection(),
						renderMemoryAndFaultSection(),
					)
				}),
			),
		),

		// Footer
		h.Footer(
			footerStyle,
			h.T("GoWebFrameWerks v1.0.0 · Standalone Scaling Workbench (scale-demo → site-dist/scale/scale.wasm) · 100% Pure Go + Strict-CSP External Canvas"),
		),

		// Slide-Over Row Inspector Drawer rendered via h.Portal("#modal-root") + anim.Presence
		h.Portal("#modal-root", func(_ context.Context) h.Node {
			return anim.Presence(
				drawerOpen.Get,
				drawerTrans,
				func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
					return h.Div(
						drawerBackdropStyle,
						h.BindAttr("data-theme", theme.Get),
						h.TestID("scale-inspector-backdrop"),
						h.Aria("hidden", "true"),
						h.Click(func() { drawerOpen.Set(false) }),
						h.Aside(
							drawerPanelStyle,
							h.TestID("scale-inspector-drawer"),
							h.On("click", func(ev h.Event) { ev.StopPropagation() }),
							h.Div(
								rowBetweenStyle,
								h.Div(
									colTightStyle,
									h.Span(badgeCyanStyle, h.T("PORTAL ROW INSPECTOR")),
									h.H3(sectionTitleStyle, h.Text(func(t *rx.Track) string {
										r := inspectedRow.Get(t)
										return safeName(symbolNames[:], r.Symbol) + " · Row #" + strconv.FormatUint(uint64(r.ID), 10)
									})),
								),
								h.Button(btnBaseStyle, h.Type("button"), h.Click(func() { drawerOpen.Set(false) }), h.T("Close ✕")),
							),
							h.Div(
								subPanelStyle,
								h.Span(kpiLabelStyle, h.T("Deterministic Telemetry Record (Worker-Resident Flat SoA)")),
								h.Div(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokFg)), h.Text(func(t *rx.Track) string {
									r := inspectedRow.Get(t)
									return "Sector: " + safeName(sectorNames[:], r.Sector) +
										" · Region: " + safeName(regionNames[:], r.Region) +
										" · Severity: " + safeName(severityNames[:], r.Severity)
								})),
								h.Div(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokCyanHi)), h.Text(func(t *rx.Track) string {
									r := inspectedRow.Get(t)
									return "Price: " + formatPrice(r.PriceCents) +
										" · Volume: " + formatCommaUint(r.Volume) +
										" · Latency: " + strconv.FormatUint(uint64(r.LatencyUs), 10) + " us"
								})),
								h.Div(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.Text(func(t *rx.Track) string {
									return "FNV-1a Checksum: " + formatHex32(inspectedRow.Get(t).Checksum)
								})),
							),
							h.Div(
								rowWrapStyle,
								h.Button(
									btnPrimaryStyle,
									h.Type("button"),
									h.Click(func() { togglePin(inspectedRow.Peek()) }),
									h.Text(func(t *rx.Track) string {
										_ = pinnedRows.Len(t)
										if _, ok := pinnedRows.Peek(inspectedRow.Get(t).ID); ok {
											return "Unpin from Watchlist"
										}
										return "Pin to FLIP Watchlist"
									}),
								),
								h.Span(hudPillStyle, h.Text(func(t *rx.Track) string {
									return "Presence phase: " + phase.Get(t).String()
								})),
							),
							h.P(sectionSubStyle, h.T("Mounted outside #app into #modal-root via h.Portal with reversible WAAPI anim.Presence transitions and inherited dark/light CSS design tokens.")),
						),
					)
				},
			)
		}),
	)
}
