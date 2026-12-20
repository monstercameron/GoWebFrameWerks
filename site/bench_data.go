package main

// benchRow stores headless Chromium timings from bench/vs-react/results-compare.json.
type benchRow struct {
	ID            string
	Label         string
	Category      string // "mount", "update", "krause", "primitive"
	IsMountSubset bool
	VanillaMs     float64
	ReactMs       float64
	FWMs          float64
	FWP95Ms       float64
	SpeedupVsR    float64
	DomNodes      int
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

// benchBuild is the framework build the figures below were measured on.
// scripts/ci freshness reads it and fails when it is older than the previous
// minor release, so the benchmarks page cannot quietly go stale.
const benchBuild = "1.13.1"

// benchRun describes the recorded run shown on the benchmarks page.
const benchRun = "Recorded 20 December 2026 on Linux CI (GitHub Actions) with the " + benchBuild + " build (commit 8a5bfee). Median of five runs, each with 5 warm-ups and 15 iterations, and no sanity warnings. Refreshing a deep tree with no changes took under the 0.1 ms timer step; its ratio uses 0.1 ms, a lower bound."

// benchResults holds all 23 scenarios from bench/vs-react/results-compare.json
// (multi-run.mjs --runs=5, 2026-12-20T13:50Z, commit 8a5bfee796f1,
// fwWasmSha256 2c8077dd4e61, 4,837,930 bytes, 23/23 DOM parity, no sanity warnings). Mount
// scenarios lead, per AGENTS.md §3.4.
var benchResults = []benchRow{
	{
		ID: "krause-create-1k", Label: "Create 1,000 rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 43.2, ReactMs: 51.0, FWMs: 53.0, FWP95Ms: 99.6, SpeedupVsR: 0.962, DomNodes: 8002,
	},
	{
		ID: "krause-replace-1k", Label: "Replace 1,000 rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 33.9, ReactMs: 50.5, FWMs: 41.8, FWP95Ms: 57.8, SpeedupVsR: 1.208, DomNodes: 8002,
	},
	{
		ID: "core-list-render", Label: "Render a 200-row list", Category: "mount", IsMountSubset: true,
		VanillaMs: 3.2, ReactMs: 4.1, FWMs: 4.8, FWP95Ms: 5.6, SpeedupVsR: 0.872, DomNodes: 601,
	},
	{
		ID: "deep-render", Label: "Render a 255-node deep tree", Category: "mount", IsMountSubset: true,
		VanillaMs: 2.8, ReactMs: 4.0, FWMs: 3.9, FWP95Ms: 4.1, SpeedupVsR: 1.026, DomNodes: 511,
	},
	{
		ID: "content-render", Label: "Render a 60-card grid", Category: "mount", IsMountSubset: true,
		VanillaMs: 4.1, ReactMs: 5.1, FWMs: 5.3, FWP95Ms: 5.6, SpeedupVsR: 0.962, DomNodes: 601,
	},
	{
		ID: "core-append", Label: "Append 100 rows", Category: "mount", IsMountSubset: true,
		VanillaMs: 1.4, ReactMs: 2.7, FWMs: 2.4, FWP95Ms: 3.1, SpeedupVsR: 1.167, DomNodes: 901,
	},
	{
		ID: "primitive-append", Label: "Append 50 rows, primitive", Category: "primitive", IsMountSubset: true,
		VanillaMs: 0.8, ReactMs: 2.1, FWMs: 1.7, FWP95Ms: 2.9, SpeedupVsR: 1.235, DomNodes: 751,
	},
	{
		ID: "krause-swap-rows", Label: "Swap 2 rows in 1,000", Category: "krause",
		VanillaMs: 2.6, ReactMs: 41.8, FWMs: 3.1, FWP95Ms: 3.7, SpeedupVsR: 13.194, DomNodes: 8002,
	},
	{
		ID: "krause-clear-1k", Label: "Clear 1,000 rows", Category: "krause",
		VanillaMs: 3.2, ReactMs: 12.8, FWMs: 3.4, FWP95Ms: 6.6, SpeedupVsR: 3.818, DomNodes: 2,
	},
	{
		ID: "krause-remove-row", Label: "Remove 1 row from 1,000", Category: "krause",
		VanillaMs: 2.4, ReactMs: 7.6, FWMs: 3.1, FWP95Ms: 4.2, SpeedupVsR: 2.419, DomNodes: 7994,
	},
	{
		ID: "krause-update-10th", Label: "Update every 10th row in 1,000", Category: "krause",
		VanillaMs: 13.1, ReactMs: 23.2, FWMs: 13.1, FWP95Ms: 14.5, SpeedupVsR: 1.788, DomNodes: 8002,
	},
	{
		ID: "krause-select-row", Label: "Select a row in 1,000", Category: "krause",
		VanillaMs: 13.3, ReactMs: 22.6, FWMs: 13.4, FWP95Ms: 14.3, SpeedupVsR: 1.674, DomNodes: 8002,
	},
	{
		ID: "deep-update", Label: "Update one leaf of a deep tree", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.9, FWMs: 0.1, FWP95Ms: 0.3, SpeedupVsR: 9.000, DomNodes: 511,
	},
	{
		ID: "enterprise-subtree-update", Label: "Update one metric in a subtree", Category: "update",
		VanillaMs: 0.1, ReactMs: 0.7, FWMs: 0.2, FWP95Ms: 0.3, SpeedupVsR: 3.500, DomNodes: 497,
	},
	{
		ID: "deep-refresh", Label: "Refresh a deep tree, no changes", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.6, FWMs: 0.0, FWP95Ms: 0.2, SpeedupVsR: 6.000, DomNodes: 511,
	},
	{
		ID: "core-filter", Label: "Filter 200 rows to 66", Category: "update",
		VanillaMs: 0.2, ReactMs: 2.0, FWMs: 0.5, FWP95Ms: 0.6, SpeedupVsR: 4.000, DomNodes: 199,
	},
	{
		ID: "content-update", Label: "Update 60 card statuses", Category: "update",
		VanillaMs: 1.1, ReactMs: 3.7, FWMs: 1.3, FWP95Ms: 1.9, SpeedupVsR: 2.846, DomNodes: 601,
	},
	{
		ID: "core-update", Label: "Update 50 of 200 rows", Category: "update",
		VanillaMs: 0.6, ReactMs: 2.0, FWMs: 0.8, FWP95Ms: 0.9, SpeedupVsR: 2.500, DomNodes: 601,
	},
	{
		ID: "core-stress-update", Label: "Update 100 of 200 rows", Category: "update",
		VanillaMs: 1.1, ReactMs: 2.7, FWMs: 1.3, FWP95Ms: 1.4, SpeedupVsR: 2.077, DomNodes: 601,
	},
	{
		ID: "core-refresh", Label: "Refresh a list, no changes", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.2, FWMs: 0.1, FWP95Ms: 0.2, SpeedupVsR: 2.000, DomNodes: 601,
	},
	{
		ID: "primitive-remove", Label: "Remove 50 rows, primitive", Category: "primitive",
		VanillaMs: 0.2, ReactMs: 1.1, FWMs: 0.3, FWP95Ms: 0.5, SpeedupVsR: 3.667, DomNodes: 451,
	},
	{
		ID: "primitive-attribute-update", Label: "Update 100 attributes", Category: "primitive",
		VanillaMs: 0.4, ReactMs: 1.9, FWMs: 0.7, FWP95Ms: 1.1, SpeedupVsR: 2.714, DomNodes: 601,
	},
	{
		ID: "primitive-text-update", Label: "Update 200 text nodes", Category: "primitive",
		VanillaMs: 1.4, ReactMs: 3.0, FWMs: 1.4, FWP95Ms: 2.0, SpeedupVsR: 2.143, DomNodes: 601,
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
