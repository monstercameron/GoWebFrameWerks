package main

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
	benchTimestamp       = "2026-12-18T06:07Z · Headless Chromium --target=all · 3 warmups · 15 iters · v0.2.2 (default prod)"
	benchMountGeoVsReact = "0.54× vs React · 3.00× vs Vanilla"
	benchMountSummary    = "Honest v0.2.2 (0.x) tradeoff in single-session --target=all: bulk 1k-row Wasm initial mount is down -18.6%/-32.7% vs v0.2.1 (129.8 / 117.2 ms) yet still lags native JS (50.9 ms React / 42.1 ms Vanilla). Use virtual.List & router.KeepAlive() today."
	benchUpdateHeadline  = "1.88× GeoMean · Up to 12.31× vs React"
	benchUpdateSummary   = "Zero VDOM diffing beats fair React.memo React on 14/16 update scenarios (1.28× overall GeoMean across all 23): 12.31× swap, 4.00× deep refresh, 3.44× clear-1k, 3.00× deep leaf, 2.89× enterprise subtree, 1.97× remove-row."
	benchParityCount     = 23
	benchTotalScenarios  = 23
	benchReactVersion    = "React 19.2.4 (React.memo)"
	benchFWVersion       = "FW 0.2.2"
	benchVanillaVersion  = "Vanilla JS (ES2022)"
)

// benchResults holds all 23 scenarios directly transcribed from
// bench/vs-react/results-compare.json (2026-12-18T06:07:38Z, 23/23 DOM parity).
var benchResults = []benchRow{
	// Mount / First-Paint Subset (7 scenarios — led transparently per AGENTS.md §3.4)
	{
		ID: "krause-create-1k", Label: "Create 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 42.1, ReactMs: 50.9, FWMs: 129.8, ReactP95Ms: 73.1, FWP95Ms: 224.6,
		SpeedupVsR: 0.39, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-replace-1k", Label: "Replace 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 33.5, ReactMs: 50.9, FWMs: 117.2, ReactP95Ms: 65.4, FWP95Ms: 128.4,
		SpeedupVsR: 0.43, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "core-list-render", Label: "Core List Render (200 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 4.7, ReactMs: 6.3, FWMs: 11.0, ReactP95Ms: 9.6, FWP95Ms: 72.5,
		SpeedupVsR: 0.57, DomNodes: 601, DomParity: true,
	},
	{
		ID: "deep-render", Label: "Deep Tree Render (255 nodes)", Category: "mount", IsMountSubset: true,
		VanillaMs: 4.0, ReactMs: 5.9, FWMs: 6.9, ReactP95Ms: 6.7, FWP95Ms: 51.0,
		SpeedupVsR: 0.85, DomNodes: 511, DomParity: true,
	},
	{
		ID: "content-render", Label: "Content Grid Render (60 cards)", Category: "mount", IsMountSubset: true,
		VanillaMs: 5.5, ReactMs: 6.3, FWMs: 9.0, ReactP95Ms: 9.9, FWP95Ms: 34.8,
		SpeedupVsR: 0.70, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-append", Label: "Core List Append (+100 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 1.9, ReactMs: 3.9, FWMs: 6.6, ReactP95Ms: 4.8, FWP95Ms: 55.6,
		SpeedupVsR: 0.59, DomNodes: 901, DomParity: true,
	},
	{
		ID: "primitive-append", Label: "Primitive Append (+50 rows)", Category: "primitive", IsMountSubset: true,
		VanillaMs: 1.0, ReactMs: 3.3, FWMs: 8.9, ReactP95Ms: 5.1, FWP95Ms: 74.5,
		SpeedupVsR: 0.37, DomNodes: 751, DomParity: true,
	},

	// Krause 1k Interactive Updates & Reconciliations
	{
		ID: "krause-swap-rows", Label: "Swap 2 Rows (in 1,000)", Category: "krause",
		VanillaMs: 2.6, ReactMs: 39.4, FWMs: 3.2, ReactP95Ms: 50.7, FWP95Ms: 5.3,
		SpeedupVsR: 12.31, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-clear-1k", Label: "Clear 1,000 Rows", Category: "krause",
		VanillaMs: 2.7, ReactMs: 12.4, FWMs: 3.6, ReactP95Ms: 15.9, FWP95Ms: 3.9,
		SpeedupVsR: 3.44, DomNodes: 2, DomParity: true,
	},
	{
		ID: "krause-remove-row", Label: "Remove 1 Row (from 1,000)", Category: "krause",
		VanillaMs: 2.5, ReactMs: 6.9, FWMs: 3.5, ReactP95Ms: 7.8, FWP95Ms: 63.6,
		SpeedupVsR: 1.97, DomNodes: 7994, DomParity: true,
	},
	{
		ID: "krause-update-10th", Label: "Update Every 10th Row (100/1k)", Category: "krause",
		VanillaMs: 13.9, ReactMs: 20.4, FWMs: 11.8, ReactP95Ms: 27.2, FWP95Ms: 16.4,
		SpeedupVsR: 1.73, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-select-row", Label: "Select Row O(1) (in 1,000)", Category: "krause",
		VanillaMs: 12.3, ReactMs: 18.6, FWMs: 11.2, ReactP95Ms: 23.2, FWP95Ms: 14.3,
		SpeedupVsR: 1.66, DomNodes: 8002, DomParity: true,
	},

	// Fine-Grained Updates, Deep Trees & Subtrees
	{
		ID: "deep-refresh", Label: "Deep Tree No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 1.2, FWMs: 0.3, ReactP95Ms: 4.3, FWP95Ms: 0.7,
		SpeedupVsR: 4.00, DomNodes: 511, DomParity: true,
	},
	{
		ID: "deep-update", Label: "Deep Tree Leaf Update (255 nodes)", Category: "update",
		VanillaMs: 0.1, ReactMs: 2.1, FWMs: 0.7, ReactP95Ms: 4.2, FWP95Ms: 1.0,
		SpeedupVsR: 3.00, DomNodes: 511, DomParity: true,
	},
	{
		ID: "enterprise-subtree-update", Label: "Enterprise Subtree Metric Tick", Category: "update",
		VanillaMs: 0.4, ReactMs: 2.6, FWMs: 0.9, ReactP95Ms: 3.6, FWP95Ms: 2.1,
		SpeedupVsR: 2.89, DomNodes: 497, DomParity: true,
	},
	{
		ID: "core-filter", Label: "Core List Filter (200 -> 66)", Category: "update",
		VanillaMs: 0.3, ReactMs: 3.0, FWMs: 2.2, ReactP95Ms: 5.5, FWP95Ms: 2.8,
		SpeedupVsR: 1.36, DomNodes: 199, DomParity: true,
	},
	{
		ID: "core-update", Label: "Core List Partial Update (50/200)", Category: "update",
		VanillaMs: 0.9, ReactMs: 3.0, FWMs: 2.4, ReactP95Ms: 4.4, FWP95Ms: 35.2,
		SpeedupVsR: 1.25, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-stress-update", Label: "Core Stress Update (100/200)", Category: "update",
		VanillaMs: 1.2, ReactMs: 3.5, FWMs: 2.8, ReactP95Ms: 5.2, FWP95Ms: 3.9,
		SpeedupVsR: 1.25, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-refresh", Label: "Core List No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.6, FWMs: 0.5, ReactP95Ms: 1.0, FWP95Ms: 0.8,
		SpeedupVsR: 1.20, DomNodes: 601, DomParity: true,
	},
	{
		ID: "content-update", Label: "Content Grid Status Update (60)", Category: "update",
		VanillaMs: 1.5, ReactMs: 3.9, FWMs: 3.7, ReactP95Ms: 6.2, FWP95Ms: 5.4,
		SpeedupVsR: 1.05, DomNodes: 601, DomParity: true,
	},

	// Primitive DOM Scenarios
	{
		ID: "primitive-attribute-update", Label: "Primitive Attribute Update (100)", Category: "primitive",
		VanillaMs: 0.6, ReactMs: 3.4, FWMs: 2.9, ReactP95Ms: 5.3, FWP95Ms: 4.4,
		SpeedupVsR: 1.17, DomNodes: 601, DomParity: true,
	},
	{
		ID: "primitive-remove", Label: "Primitive Remove (-50 rows)", Category: "primitive",
		VanillaMs: 0.2, ReactMs: 2.5, FWMs: 2.6, ReactP95Ms: 5.9, FWP95Ms: 5.8,
		SpeedupVsR: 0.96, DomNodes: 451, DomParity: true,
	},
	{
		ID: "primitive-text-update", Label: "Primitive Text Update (200 rows)", Category: "primitive",
		VanillaMs: 1.2, ReactMs: 5.4, FWMs: 5.7, ReactP95Ms: 8.1, FWP95Ms: 10.5,
		SpeedupVsR: 0.95, DomNodes: 601, DomParity: true,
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
