//go:build !js || !wasm

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func TestBinaryWireCodecsRoundTrip(t *testing.T) {
	req := QueryRequest{
		TotalRows:      100000,
		SectorFilter:   2,
		SeverityFilter: 3,
		WindowOffset:   1500,
		WindowLimit:    500,
		SortMode:       SortByLatencyDesc,
		Search:         "  NVDA ",
	}
	rawReq := encodeQueryRequest(req)
	gotReq, err := decodeQueryRequest(rawReq)
	if err != nil {
		t.Fatalf("decodeQueryRequest error: %v", err)
	}
	if gotReq.TotalRows != req.TotalRows ||
		gotReq.SectorFilter != req.SectorFilter ||
		gotReq.SeverityFilter != req.SeverityFilter ||
		gotReq.WindowOffset != req.WindowOffset ||
		gotReq.WindowLimit != req.WindowLimit ||
		gotReq.SortMode != req.SortMode ||
		gotReq.Search != "nvda" {
		t.Fatalf("round-trip query request mismatch: got %+v", gotReq)
	}

	if _, err := decodeQueryRequest(parallel.Bytes{1, 2, 3}); err == nil {
		t.Fatal("expected error for truncated query request")
	}

	cReq := ComputeChunkReq{ChunkID: 7, Start: 10000, Count: 500, Rounds: 1000}
	gotCReq, err := decodeComputeChunkReq(encodeComputeChunkReq(cReq))
	if err != nil {
		t.Fatalf("decodeComputeChunkReq error: %v", err)
	}
	if gotCReq != cReq {
		t.Fatalf("compute chunk req mismatch: got %+v, want %+v", gotCReq, cReq)
	}

	cResp := ComputeChunkResp{ChunkID: 7, PrimeCount: 42, Hash: 0x123456789abcdef0, Checksum: 99999, WorkerUs: 321}
	gotCResp, err := decodeComputeChunkResp(encodeComputeChunkResp(cResp))
	if err != nil {
		t.Fatalf("decodeComputeChunkResp error: %v", err)
	}
	if gotCResp != cResp {
		t.Fatalf("compute chunk resp mismatch: got %+v, want %+v", gotCResp, cResp)
	}
}

func TestWorkerDataset100kQueryAndSorting(t *testing.T) {
	pool := parallel.NewPool(ScaleReg, parallel.WithMaxWorkers(2))
	defer func() { _ = pool.Close() }()

	ctx := pool.BindRuntime(context.Background())

	// 1. Full 100,000-row unfiltered scan
	raw, err := QueryWindowTask.Run(ctx, encodeQueryRequest(QueryRequest{
		TotalRows:      100000,
		SectorFilter:   -1,
		SeverityFilter: -1,
		WindowOffset:   0,
		WindowLimit:    500,
		SortMode:       SortByID,
	}))
	if err != nil {
		t.Fatalf("QueryWindowTask.Run error: %v", err)
	}
	resp, err := decodeQueryResponse(raw)
	if err != nil {
		t.Fatalf("decodeQueryResponse error: %v", err)
	}
	if resp.TotalRows != 100000 || resp.MatchedCount != 100000 {
		t.Fatalf("got total=%d matched=%d, want 100000/100000", resp.TotalRows, resp.MatchedCount)
	}
	if len(resp.Rows) != 500 {
		t.Fatalf("got %d rows, want 500", len(resp.Rows))
	}
	var histSum uint32
	for _, c := range resp.Histogram {
		histSum += c
	}
	if histSum != resp.MatchedCount {
		t.Fatalf("histogram sum=%d, want matched=%d", histSum, resp.MatchedCount)
	}
	if resp.P95LatUs < resp.MinLatUs || resp.P95LatUs > resp.MaxLatUs {
		t.Fatalf("invalid p95=%d outside [%d, %d]", resp.P95LatUs, resp.MinLatUs, resp.MaxLatUs)
	}

	// 2. Sort by latency descending with sector + search filter
	rawLat, err := QueryWindowTask.Run(ctx, encodeQueryRequest(QueryRequest{
		TotalRows:      100000,
		SectorFilter:   1, // EDGE
		SeverityFilter: -1,
		WindowOffset:   0,
		WindowLimit:    200,
		SortMode:       SortByLatencyDesc,
		Search:         "nvda",
	}))
	if err != nil {
		t.Fatalf("QueryWindowTask latency sort error: %v", err)
	}
	respLat, err := decodeQueryResponse(rawLat)
	if err != nil {
		t.Fatalf("decodeQueryResponse latency sort error: %v", err)
	}
	if respLat.MatchedCount == 0 || len(respLat.Rows) == 0 {
		t.Fatal("expected non-empty matches for sector=EDGE search=nvda")
	}
	for i := 1; i < len(respLat.Rows); i++ {
		if respLat.Rows[i].LatencyUs > respLat.Rows[i-1].LatencyUs {
			t.Fatalf("latency sort violated at %d: %d > %d", i, respLat.Rows[i].LatencyUs, respLat.Rows[i-1].LatencyUs)
		}
		if respLat.Rows[i].Sector != 1 {
			t.Fatalf("sector filter violated: got %d, want 1", respLat.Rows[i].Sector)
		}
	}

	// 3. Numeric ID search
	rawID, err := QueryWindowTask.Run(ctx, encodeQueryRequest(QueryRequest{
		TotalRows:      100000,
		SectorFilter:   -1,
		SeverityFilter: -1,
		WindowOffset:   0,
		WindowLimit:    50,
		SortMode:       SortByID,
		Search:         "99999",
	}))
	if err != nil {
		t.Fatalf("QueryWindowTask numeric search error: %v", err)
	}
	respID, err := decodeQueryResponse(rawID)
	if err != nil {
		t.Fatalf("decodeQueryResponse numeric search error: %v", err)
	}
	if respID.MatchedCount != 1 || len(respID.Rows) != 1 || respID.Rows[0].ID != 99999 {
		t.Fatalf("expected exact row #99999, got matched=%d rows=%+v", respID.MatchedCount, respID.Rows)
	}
}

func TestParallelMapSingleVsMultiWorkerParity(t *testing.T) {
	pool := parallel.NewPool(ScaleReg, parallel.WithMaxWorkers(4))
	defer func() { _ = pool.Close() }()

	ctx := pool.BindRuntime(context.Background())

	makeWork := func() []parallel.Bytes {
		items := make([]parallel.Bytes, 8)
		for i := range items {
			items[i] = encodeComputeChunkReq(ComputeChunkReq{
				ChunkID: uint32(i + 1),
				Start:   uint32(10000 + i*2000),
				Count:   2000,
				Rounds:  15000,
			})
		}
		return items
	}

	singleOut, err := parallel.Map(ctx, makeWork(), ComputeChunkTask, parallel.WithConcurrency(1))
	if err != nil {
		t.Fatalf("single-worker Map error: %v", err)
	}
	multiOut, err := parallel.Map(ctx, makeWork(), ComputeChunkTask, parallel.WithConcurrency(4))
	if err != nil {
		t.Fatalf("multi-worker Map error: %v", err)
	}
	if len(singleOut) != len(multiOut) {
		t.Fatalf("len mismatch: %d vs %d", len(singleOut), len(multiOut))
	}

	for i := range singleOut {
		a, err := decodeComputeChunkResp(singleOut[i])
		if err != nil {
			t.Fatalf("decode single[%d]: %v", i, err)
		}
		b, err := decodeComputeChunkResp(multiOut[i])
		if err != nil {
			t.Fatalf("decode multi[%d]: %v", i, err)
		}
		if a.ChunkID != b.ChunkID || a.PrimeCount != b.PrimeCount || a.Hash != b.Hash || a.Checksum != b.Checksum {
			t.Fatalf("parity mismatch on chunk %d: single=%+v multi=%+v", i, a, b)
		}
	}
}

func TestScaleWorkbenchAppRendersAllRoutesWithoutPanic(t *testing.T) {
	pool := parallel.NewPool(ScaleReg, parallel.WithMaxWorkers(2))
	defer func() { _ = pool.Close() }()

	a := newScaleAppWithPool(pool)
	if a == nil {
		t.Fatal("newScaleAppWithPool returned nil")
	}

	routes := []string{"/", "/grid", "/compute", "/memory"}
	for _, path := range routes {
		t.Run(path, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			ctx = pool.BindRuntime(ctx)

			res, err := a.Mux().Resolve(ctx, path)
			if err != nil {
				t.Fatalf("Resolve(%q) error: %v", path, err)
			}
			node, renderErr := res.Render(ctx)
			if renderErr != nil {
				t.Fatalf("Render(%q) error: %v", path, renderErr)
			}
			if node == nil {
				t.Fatalf("Render(%q) returned nil node", path)
			}
		})
	}
}

func TestTelemetryAccumulatorTracksFrameDropsAndGCWall(t *testing.T) {
	acc := &telemetryAccumulator{}
	acc.ObserveFrame(16.4)
	acc.ObserveFrame(24.8)
	acc.ObserveFrame(16.7)
	acc.ObserveFrame(31.2)

	maxMs, drops, gcWall := acc.Snapshot(1, 16.6, 0.05)
	if maxMs != 31.2 {
		t.Fatalf("maxFrameMs = %.1f, want 31.2", maxMs)
	}
	if drops != 2 {
		t.Fatalf("droppedFrames = %d, want 2", drops)
	}
	if gcWall != 31.2 {
		t.Fatalf("lastGCWallMs on GC increment = %.1f, want 31.2", gcWall)
	}

	acc.RecordGCWall(14.2, 2)
	snap := readTelemetryNow(acc, 16.6, []float64{16.4, 24.8})
	if snap.MaxFrameMs < 31.2 {
		t.Fatalf("snap.MaxFrameMs = %.1f, want >= 31.2", snap.MaxFrameMs)
	}
	if snap.DroppedFrames != 2 {
		t.Fatalf("snap.DroppedFrames = %d, want 2", snap.DroppedFrames)
	}
	if snap.LastGCWallMs != 14.2 {
		t.Fatalf("snap.LastGCWallMs = %.1f, want 14.2", snap.LastGCWallMs)
	}
	if snap.GCCPUPct < 0 {
		t.Fatalf("snap.GCCPUPct = %.2f, want >= 0", snap.GCCPUPct)
	}
}

func TestMeasureGCWallMsReportsRealDuration(t *testing.T) {
	// A single runtime.GC() can finish inside the OS clock resolution (Windows
	// time.Now is coarse), which reads as 0 ms. Allocate fresh garbage before each
	// collection and require at least one measurement to register a real duration.
	var best float64
	for attempt := 0; attempt < 10 && best <= 0; attempt++ {
		tmp := make([][]byte, 2048)
		for i := range tmp {
			tmp[i] = make([]byte, 256)
		}
		tmp = nil
		best = max(best, measureGCWallMs())
	}
	if best <= 0 {
		t.Fatalf("measureGCWallMs() = %v over 10 attempts, want > 0", best)
	}
}

func TestScaleInteropChartWidgetLifecycle(t *testing.T) {
	var (
		mountCalls   int
		updateThemes []string
		destroyCalls int
	)

	handle := map[string]func(args ...any) any{
		"update": func(args ...any) any {
			if len(args) > 0 {
				if m, ok := args[0].(map[string]any); ok {
					if theme, ok := m["theme"].(string); ok {
						updateThemes = append(updateThemes, theme)
					}
				}
			}
			return nil
		},
		"destroy": func(_ ...any) any {
			destroyCalls++
			return nil
		},
	}

	bridge := map[string]func(args ...any) any{
		"mount": func(args ...any) any {
			mountCalls++
			return handle
		},
	}

	restore := interop.SetMockGlobal("__FW_SCALE_CHART__", bridge)
	defer restore()

	themeSig := rx.New("dark")
	mountedSig := rx.New(true)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.If(mountedSig.Get, func(wCtx context.Context) h.Node {
			return renderInteropChartWidget(wCtx, func(tr *rx.Track) ChartPayload {
				return ChartPayload{
					Theme:   themeSig.Get(tr),
					Matched: 100000,
					P95Us:   420,
					FPS:     60,
				}
			})
		})
	})
	dom.Flush()

	if mountCalls != 1 {
		t.Fatalf("mountCalls = %d, want 1", mountCalls)
	}
	if len(updateThemes) != 1 || updateThemes[0] != "dark" {
		t.Fatalf("initial updateThemes = %v, want [dark]", updateThemes)
	}

	themeSig.Set("light")
	dom.Flush()
	if len(updateThemes) != 2 || updateThemes[1] != "light" {
		t.Fatalf("after theme change updateThemes = %v, want [dark light]", updateThemes)
	}

	mountedSig.Set(false)
	dom.Flush()
	if destroyCalls != 1 {
		t.Fatalf("destroyCalls = %d, want 1", destroyCalls)
	}
}

func TestScaleThemeGlobalsAndHandoffSeed(t *testing.T) {
	globalCSS := css.RenderGlobalCSS(scaleThemeGlobals())
	if !strings.Contains(globalCSS, "fw-scale-canvas") ||
		!strings.Contains(globalCSS, "width:100%") ||
		!strings.Contains(globalCSS, "height:100%") ||
		!strings.Contains(globalCSS, "display:block") {
		t.Fatalf("scaleThemeGlobals() missing fw-scale-canvas HiDPI rules, got: %s", globalCSS)
	}

	pool := parallel.NewPool(ScaleReg, parallel.WithMaxWorkers(1))
	t.Cleanup(func() { _ = pool.Close() })

	store := router.NewMemoryHandoffStore()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	ctx = router.WithHandoffStore(ctx, store)
	ctx = pool.BindRuntime(ctx)
	if err := router.WriteHandoff(ctx, scaleHandoffKey, map[string]string{"theme": "light"}); err != nil {
		t.Fatalf("WriteHandoff error: %v", err)
	}

	html := app.RenderNodeSSR(ctx, renderScaleWorkbench(ctx, pool), nil, nil, nil)
	if !strings.Contains(html, `data-theme="light"`) {
		t.Fatalf("expected scale workbench seeded with data-theme=\"light\" from handoff")
	}
}
