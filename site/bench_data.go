package main

import "math"

// benchRow stores real headless Chromium timings from bench/vs-react/results-compare.json.
type benchRow struct {
	ID            string
	Label         string
	Category      string // "mount", "update", "krause", "primitive"
	IsMountSubset bool
	VanillaMs     float64
	ReactMs       float64
	FWMs          float64
	ReactP95Ms    float64
	FWP95Ms       float64
	SpeedupVsR    float64
	DomNodes      int
	DomParity     bool
}

// simdBenchRow stores native ARM64 NEON vs. scalar microbenchmarks for internal/simdfast.
type simdBenchRow struct {
	Kernel     string
	InputSize  string
	ScalarNs   string
	NeonNs     string
	Throughput string
	Speedup    string
}

const (
	benchTimestamp       = "2026-12-18T16:41Z · Headless Chromium --target=all · 3 warmups · 15 iters · v1.2.0 (d28d50d39f51, fwWasmSha256: 2ceb0059e337, 4,620,833 B, 0 sanity warnings)"
	benchMountGeoVsReact = "1.02× vs React · 1.38× vs Vanilla"
	benchMountSummary    = "Linux x86_64 CI (v1.2.0, -tags production -trimpath -ldflags='-s -w'): Mount / First-Paint Subset reaches 1.02× GeoMean vs React 19.2.4 (5/7 faster-or-tied) and 1.38× vs Vanilla JS (6/7 within 1.50×, down from 3.999× in v1.0.0). Use virtual.List & router.KeepAlive() for 1k+ datasets."
	benchUpdateHeadline  = "3.24× GeoMean · Up to 12.97× vs React"
	benchUpdateSummary   = "Zero VDOM diffing beats fair React.memo React 19.2.4 on 16/16 update scenarios (2.20× overall GeoMean vs React, 1.38× overall vs Vanilla across all 23, 21/23 faster-or-tied, 12/23 >= 2×): 12.97× swap, 11.00× deep leaf, 6.00× enterprise subtree, 4.00× primitive remove, 3.71× clear-1k, 3.15× content update, 3.00× core filter."
	benchParityCount     = 23
	benchTotalScenarios  = 23
	benchReactVersion    = "React 19.2.4 (React.memo)"
	benchFWVersion       = "FW 1.2.0"
	benchVanillaVersion  = "Vanilla JS (ES2022)"
)

// benchResults holds all 23 scenarios directly transcribed from
// bench/vs-react/results-compare.json (2026-12-18T16:41Z, commit d28d50d39f51,
// fwWasmSha256 2ceb0059e337, 4,620,833 bytes, 23/23 DOM parity, 0 sanity warnings).
var benchResults = []benchRow{
	// Mount / First-Paint Subset (7 scenarios — led transparently per AGENTS.md §3.4)
	{
		ID: "krause-create-1k", Label: "Create 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 40.2, ReactMs: 40.9, FWMs: 49.3, ReactP95Ms: 65.6, FWP95Ms: 89.3,
		SpeedupVsR: 0.830, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-replace-1k", Label: "Replace 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 28.8, ReactMs: 42.3, FWMs: 40.6, ReactP95Ms: 58.3, FWP95Ms: 54.0,
		SpeedupVsR: 1.042, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "core-list-render", Label: "Core List Render (200 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 2.9, ReactMs: 4.0, FWMs: 4.3, ReactP95Ms: 5.5, FWP95Ms: 7.8,
		SpeedupVsR: 0.930, DomNodes: 601, DomParity: true,
	},
	{
		ID: "deep-render", Label: "Deep Tree Render (255 nodes)", Category: "mount", IsMountSubset: true,
		VanillaMs: 2.8, ReactMs: 3.6, FWMs: 3.6, ReactP95Ms: 4.5, FWP95Ms: 4.3,
		SpeedupVsR: 1.000, DomNodes: 511, DomParity: true,
	},
	{
		ID: "content-render", Label: "Content Grid Render (60 cards)", Category: "mount", IsMountSubset: true,
		VanillaMs: 4.1, ReactMs: 5.0, FWMs: 4.7, ReactP95Ms: 6.4, FWP95Ms: 5.0,
		SpeedupVsR: 1.064, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-append", Label: "Core List Append (+100 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 1.5, ReactMs: 2.3, FWMs: 2.2, ReactP95Ms: 2.8, FWP95Ms: 4.9,
		SpeedupVsR: 1.045, DomNodes: 901, DomParity: true,
	},
	{
		ID: "primitive-append", Label: "Primitive Append (+50 rows)", Category: "primitive", IsMountSubset: true,
		VanillaMs: 0.8, ReactMs: 1.8, FWMs: 1.4, ReactP95Ms: 5.3, FWP95Ms: 15.8,
		SpeedupVsR: 1.286, DomNodes: 751, DomParity: true,
	},

	// Krause 1k Interactive Updates & Reconciliations
	{
		ID: "krause-swap-rows", Label: "Swap 2 Rows (in 1,000)", Category: "krause",
		VanillaMs: 2.1, ReactMs: 41.5, FWMs: 3.2, ReactP95Ms: 53.6, FWP95Ms: 3.7,
		SpeedupVsR: 12.969, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-clear-1k", Label: "Clear 1,000 Rows", Category: "krause",
		VanillaMs: 2.4, ReactMs: 11.5, FWMs: 3.1, ReactP95Ms: 15.0, FWP95Ms: 6.1,
		SpeedupVsR: 3.710, DomNodes: 2, DomParity: true,
	},
	{
		ID: "krause-remove-row", Label: "Remove 1 Row (from 1,000)", Category: "krause",
		VanillaMs: 1.9, ReactMs: 7.0, FWMs: 2.8, ReactP95Ms: 8.4, FWP95Ms: 7.1,
		SpeedupVsR: 2.500, DomNodes: 7994, DomParity: true,
	},
	{
		ID: "krause-update-10th", Label: "Update Every 10th Row (100/1k)", Category: "krause",
		VanillaMs: 10.1, ReactMs: 22.2, FWMs: 15.3, ReactP95Ms: 28.0, FWP95Ms: 17.7,
		SpeedupVsR: 1.451, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-select-row", Label: "Select Row O(1) (in 1,000)", Category: "krause",
		VanillaMs: 10.8, ReactMs: 23.0, FWMs: 13.3, ReactP95Ms: 25.8, FWP95Ms: 17.0,
		SpeedupVsR: 1.729, DomNodes: 8002, DomParity: true,
	},

	// Fine-Grained Updates, Deep Trees & Subtrees
	{
		ID: "deep-update", Label: "Deep Tree Leaf Update (255 nodes)", Category: "update",
		VanillaMs: 0.0, ReactMs: 1.1, FWMs: 0.1, ReactP95Ms: 1.5, FWP95Ms: 0.2,
		SpeedupVsR: 11.000, DomNodes: 511, DomParity: true,
	},
	{
		ID: "enterprise-subtree-update", Label: "Enterprise Subtree Metric Tick", Category: "update",
		VanillaMs: 0.1, ReactMs: 0.6, FWMs: 0.1, ReactP95Ms: 1.0, FWP95Ms: 0.2,
		SpeedupVsR: 6.000, DomNodes: 497, DomParity: true,
	},
	{
		ID: "deep-refresh", Label: "Deep Tree No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.5, FWMs: 0.0, ReactP95Ms: 0.6, FWP95Ms: 0.2,
		SpeedupVsR: math.Inf(1), DomNodes: 511, DomParity: true,
	},
	{
		ID: "core-filter", Label: "Core List Filter (200 -> 66)", Category: "update",
		VanillaMs: 0.3, ReactMs: 1.8, FWMs: 0.6, ReactP95Ms: 2.6, FWP95Ms: 0.8,
		SpeedupVsR: 3.000, DomNodes: 199, DomParity: true,
	},
	{
		ID: "content-update", Label: "Content Grid Status Update (60)", Category: "update",
		VanillaMs: 1.1, ReactMs: 4.1, FWMs: 1.3, ReactP95Ms: 5.5, FWP95Ms: 1.9,
		SpeedupVsR: 3.154, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-update", Label: "Core List Partial Update (50/200)", Category: "update",
		VanillaMs: 0.6, ReactMs: 1.9, FWMs: 0.8, ReactP95Ms: 2.3, FWP95Ms: 1.0,
		SpeedupVsR: 2.375, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-stress-update", Label: "Core Stress Update (100/200)", Category: "update",
		VanillaMs: 1.0, ReactMs: 2.3, FWMs: 1.3, ReactP95Ms: 3.1, FWP95Ms: 1.5,
		SpeedupVsR: 1.769, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-refresh", Label: "Core List No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.2, FWMs: 0.0, ReactP95Ms: 0.3, FWP95Ms: 0.3,
		SpeedupVsR: math.Inf(1), DomNodes: 601, DomParity: true,
	},

	// Primitive DOM Scenarios
	{
		ID: "primitive-remove", Label: "Primitive Remove (-50 rows)", Category: "primitive",
		VanillaMs: 0.2, ReactMs: 1.2, FWMs: 0.3, ReactP95Ms: 1.6, FWP95Ms: 0.5,
		SpeedupVsR: 4.000, DomNodes: 451, DomParity: true,
	},
	{
		ID: "primitive-attribute-update", Label: "Primitive Attribute Update (100)", Category: "primitive",
		VanillaMs: 0.4, ReactMs: 1.7, FWMs: 0.7, ReactP95Ms: 2.2, FWP95Ms: 1.0,
		SpeedupVsR: 2.429, DomNodes: 601, DomParity: true,
	},
	{
		ID: "primitive-text-update", Label: "Primitive Text Update (200 rows)", Category: "primitive",
		VanillaMs: 1.4, ReactMs: 2.7, FWMs: 1.5, ReactP95Ms: 3.2, FWP95Ms: 2.1,
		SpeedupVsR: 1.800, DomNodes: 601, DomParity: true,
	},
}

// simdBenchResults holds native ARM64 NEON vs. scalar results (go1.27.3 windows/arm64, 0 allocs/op).
var simdBenchResults = []simdBenchRow{
	{Kernel: "FindCSSUnsafeByte", InputSize: "576 B", ScalarNs: "435.9 ns", NeonNs: "17.96 ns", Throughput: "32.1 GB/s", Speedup: "24.27×"},
	{Kernel: "CountMatchingUint8", InputSize: "100 KB", ScalarNs: "40,219 ns", NeonNs: "2,837 ns", Throughput: "35.3 GB/s", Speedup: "14.18×"},
	{Kernel: "FindURLSpecialByte", InputSize: "525 B", ScalarNs: "242.2 ns", NeonNs: "19.94 ns", Throughput: "26.3 GB/s", Speedup: "12.15×"},
	{Kernel: "FindHTMLEscapeText", InputSize: "550 B", ScalarNs: "223.9 ns", NeonNs: "19.00 ns", Throughput: "29.0 GB/s", Speedup: "11.78×"},
	{Kernel: "FindHTMLEscapeAttr", InputSize: "590 B", ScalarNs: "226.8 ns", NeonNs: "23.12 ns", Throughput: "25.5 GB/s", Speedup: "9.81×"},
	{Kernel: "SumUint32", InputSize: "100k u32", ScalarNs: "30,875 ns", NeonNs: "11,791 ns", Throughput: "33.9 GB/s", Speedup: "2.62×"},
}
