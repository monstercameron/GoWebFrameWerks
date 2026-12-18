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
	benchTimestamp       = "2026-12-18T15:28Z · Headless Chromium --target=all · 3 warmups · 15 iters · v1.1.0 (ec38bc7eb3a8, fwWasmSha256: 43bb73ea6628, 4,571,378 B, 0 sanity warnings)"
	benchMountGeoVsReact = "0.99× vs React · 1.66× vs Vanilla"
	benchMountSummary    = "Linux x86_64 CI (v1.1.0, -tags production -trimpath -ldflags='-s -w'): Mount / First-Paint Subset reaches 0.99× GeoMean vs React 19.2.4 (4/7 faster-or-tied) and 1.66× vs Vanilla JS (down from 3.999× in v1.0.0). Use virtual.List & router.KeepAlive() for 1k+ datasets."
	benchUpdateHeadline  = "3.43× GeoMean · Up to 14.28× vs React"
	benchUpdateSummary   = "Zero VDOM diffing beats fair React.memo React 19.2.4 on 16/16 update scenarios (2.31× overall GeoMean vs React, 1.41× overall vs Vanilla across all 23, 20/23 faster-or-tied, 13/23 >= 2×): 14.28× swap, 9.00× deep leaf, 8.00× enterprise subtree, 5.00× deep refresh, 4.20× core filter, 3.35× clear-1k."
	benchParityCount     = 23
	benchTotalScenarios  = 23
	benchReactVersion    = "React 19.2.4 (React.memo)"
	benchFWVersion       = "FW 1.1.0"
	benchVanillaVersion  = "Vanilla JS (ES2022)"
)

// benchResults holds all 23 scenarios directly transcribed from
// bench/vs-react/results-compare.json (2026-12-18T15:28Z, commit ec38bc7eb3a8,
// fwWasmSha256 43bb73ea6628, 4,571,378 bytes, 23/23 DOM parity, 0 sanity warnings).
var benchResults = []benchRow{
	// Mount / First-Paint Subset (7 scenarios — led transparently per AGENTS.md §3.4)
	{
		ID: "krause-create-1k", Label: "Create 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 39.7, ReactMs: 47.0, FWMs: 53.4, ReactP95Ms: 68.5, FWP95Ms: 75.2,
		SpeedupVsR: 0.880, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-replace-1k", Label: "Replace 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 29.3, ReactMs: 47.5, FWMs: 45.9, ReactP95Ms: 76.5, FWP95Ms: 65.3,
		SpeedupVsR: 1.035, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "core-list-render", Label: "Core List Render (200 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 2.8, ReactMs: 4.0, FWMs: 4.5, ReactP95Ms: 5.7, FWP95Ms: 9.6,
		SpeedupVsR: 0.889, DomNodes: 601, DomParity: true,
	},
	{
		ID: "deep-render", Label: "Deep Tree Render (255 nodes)", Category: "mount", IsMountSubset: true,
		VanillaMs: 2.7, ReactMs: 3.7, FWMs: 3.7, ReactP95Ms: 4.6, FWP95Ms: 6.8,
		SpeedupVsR: 1.000, DomNodes: 511, DomParity: true,
	},
	{
		ID: "content-render", Label: "Content Grid Render (60 cards)", Category: "mount", IsMountSubset: true,
		VanillaMs: 3.8, ReactMs: 5.2, FWMs: 5.3, ReactP95Ms: 7.3, FWP95Ms: 8.1,
		SpeedupVsR: 0.981, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-append", Label: "Core List Append (+100 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 1.3, ReactMs: 2.6, FWMs: 2.4, ReactP95Ms: 3.5, FWP95Ms: 5.0,
		SpeedupVsR: 1.083, DomNodes: 901, DomParity: true,
	},
	{
		ID: "primitive-append", Label: "Primitive Append (+50 rows)", Category: "primitive", IsMountSubset: true,
		VanillaMs: 0.7, ReactMs: 2.1, FWMs: 2.0, ReactP95Ms: 2.5, FWP95Ms: 20.5,
		SpeedupVsR: 1.050, DomNodes: 751, DomParity: true,
	},

	// Krause 1k Interactive Updates & Reconciliations
	{
		ID: "krause-swap-rows", Label: "Swap 2 Rows (in 1,000)", Category: "krause",
		VanillaMs: 2.7, ReactMs: 41.4, FWMs: 2.9, ReactP95Ms: 72.4, FWP95Ms: 3.4,
		SpeedupVsR: 14.276, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-clear-1k", Label: "Clear 1,000 Rows", Category: "krause",
		VanillaMs: 2.7, ReactMs: 11.4, FWMs: 3.4, ReactP95Ms: 13.1, FWP95Ms: 6.9,
		SpeedupVsR: 3.353, DomNodes: 2, DomParity: true,
	},
	{
		ID: "krause-remove-row", Label: "Remove 1 Row (from 1,000)", Category: "krause",
		VanillaMs: 2.3, ReactMs: 6.0, FWMs: 2.9, ReactP95Ms: 7.3, FWP95Ms: 3.1,
		SpeedupVsR: 2.069, DomNodes: 7994, DomParity: true,
	},
	{
		ID: "krause-update-10th", Label: "Update Every 10th Row (100/1k)", Category: "krause",
		VanillaMs: 11.6, ReactMs: 20.3, FWMs: 11.2, ReactP95Ms: 34.9, FWP95Ms: 11.8,
		SpeedupVsR: 1.813, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-select-row", Label: "Select Row O(1) (in 1,000)", Category: "krause",
		VanillaMs: 10.9, ReactMs: 19.6, FWMs: 11.3, ReactP95Ms: 23.6, FWP95Ms: 15.0,
		SpeedupVsR: 1.735, DomNodes: 8002, DomParity: true,
	},

	// Fine-Grained Updates, Deep Trees & Subtrees
	{
		ID: "deep-update", Label: "Deep Tree Leaf Update (255 nodes)", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.9, FWMs: 0.1, ReactP95Ms: 1.1, FWP95Ms: 0.2,
		SpeedupVsR: 9.000, DomNodes: 511, DomParity: true,
	},
	{
		ID: "enterprise-subtree-update", Label: "Enterprise Subtree Metric Tick", Category: "update",
		VanillaMs: 0.1, ReactMs: 0.8, FWMs: 0.1, ReactP95Ms: 0.9, FWP95Ms: 0.2,
		SpeedupVsR: 8.000, DomNodes: 497, DomParity: true,
	},
	{
		ID: "deep-refresh", Label: "Deep Tree No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.5, FWMs: 0.1, ReactP95Ms: 0.7, FWP95Ms: 0.1,
		SpeedupVsR: 5.000, DomNodes: 511, DomParity: true,
	},
	{
		ID: "core-filter", Label: "Core List Filter (200 -> 66)", Category: "update",
		VanillaMs: 0.3, ReactMs: 2.1, FWMs: 0.5, ReactP95Ms: 2.4, FWP95Ms: 0.6,
		SpeedupVsR: 4.200, DomNodes: 199, DomParity: true,
	},
	{
		ID: "content-update", Label: "Content Grid Status Update (60)", Category: "update",
		VanillaMs: 1.1, ReactMs: 3.9, FWMs: 1.3, ReactP95Ms: 7.0, FWP95Ms: 2.7,
		SpeedupVsR: 3.000, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-update", Label: "Core List Partial Update (50/200)", Category: "update",
		VanillaMs: 0.6, ReactMs: 2.0, FWMs: 0.8, ReactP95Ms: 2.4, FWP95Ms: 0.9,
		SpeedupVsR: 2.500, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-stress-update", Label: "Core Stress Update (100/200)", Category: "update",
		VanillaMs: 1.0, ReactMs: 2.7, FWMs: 1.4, ReactP95Ms: 3.2, FWP95Ms: 1.5,
		SpeedupVsR: 1.929, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-refresh", Label: "Core List No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.2, FWMs: 0.0, ReactP95Ms: 0.3, FWP95Ms: 0.2,
		SpeedupVsR: math.Inf(1), DomNodes: 601, DomParity: true,
	},

	// Primitive DOM Scenarios
	{
		ID: "primitive-remove", Label: "Primitive Remove (-50 rows)", Category: "primitive",
		VanillaMs: 0.2, ReactMs: 1.2, FWMs: 0.4, ReactP95Ms: 1.6, FWP95Ms: 0.5,
		SpeedupVsR: 3.000, DomNodes: 451, DomParity: true,
	},
	{
		ID: "primitive-attribute-update", Label: "Primitive Attribute Update (100)", Category: "primitive",
		VanillaMs: 0.4, ReactMs: 1.9, FWMs: 0.8, ReactP95Ms: 2.0, FWP95Ms: 0.9,
		SpeedupVsR: 2.375, DomNodes: 601, DomParity: true,
	},
	{
		ID: "primitive-text-update", Label: "Primitive Text Update (200 rows)", Category: "primitive",
		VanillaMs: 1.3, ReactMs: 3.1, FWMs: 1.4, ReactP95Ms: 3.7, FWP95Ms: 1.6,
		SpeedupVsR: 2.214, DomNodes: 601, DomParity: true,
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
