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
const benchBuild = "1.24.0"

// benchRun describes the recorded run shown on the benchmarks page.
const benchRun = "GitHub Actions run 51456965459 (workflow Bench vs React, commit 7811e41, started 2026-12-23 22:48 UTC, succeeded) measured build " + benchBuild + " on Linux. Each of five runs used five warm-ups and 15 measured iterations. All 23 DOM checks matched with no sanity warnings. 14 of 23 scenarios reached the 2x-vs-React target and 0 of 7 mount and first-paint scenarios did; overall geometric mean vs React was 2.301x and vs vanilla 1.383x."

// benchResults holds all 23 scenarios from the bench-vs-react-compare artifact of run 51456965459 (multi-run.mjs --runs=5, 2026-12-23T22:54:15.014Z, commit 7811e41, fwWasmSha256 8844dd5129e3, 5,184,685 bytes, 23/23 DOM parity, no sanity warnings). Mount scenarios lead, per AGENTS.md §3.4.
var benchResults = []benchRow{
	{
		ID: "krause-create-1k", Label: "Create 1,000 rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 37.7, ReactMs: 43.1, FWMs: 43.1, FWP95Ms: 79.8, SpeedupVsR: 1.041, DomNodes: 8002,
	},
	{
		ID: "krause-replace-1k", Label: "Replace 1,000 rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 30.3, ReactMs: 43.8, FWMs: 35.0, FWP95Ms: 50.1, SpeedupVsR: 1.251, DomNodes: 8002,
	},
	{
		ID: "core-list-render", Label: "Render a 200-row list", Category: "mount", IsMountSubset: true,
		VanillaMs: 2.6, ReactMs: 3.5, FWMs: 3.8, FWP95Ms: 4.3, SpeedupVsR: 0.921, DomNodes: 601,
	},
	{
		ID: "deep-render", Label: "Render a 255-node deep tree", Category: "mount", IsMountSubset: true,
		VanillaMs: 2.4, ReactMs: 3.3, FWMs: 3.2, FWP95Ms: 3.5, SpeedupVsR: 1.032, DomNodes: 511,
	},
	{
		ID: "content-render", Label: "Render a 60-card grid", Category: "mount", IsMountSubset: true,
		VanillaMs: 3.4, ReactMs: 4.3, FWMs: 4.3, FWP95Ms: 5.9, SpeedupVsR: 0.978, DomNodes: 601,
	},
	{
		ID: "core-append", Label: "Append 100 rows", Category: "mount", IsMountSubset: true,
		VanillaMs: 1.2, ReactMs: 2.3, FWMs: 1.9, FWP95Ms: 2.1, SpeedupVsR: 1.211, DomNodes: 901,
	},
	{
		ID: "primitive-append", Label: "Append 50 rows, primitive", Category: "primitive", IsMountSubset: true,
		VanillaMs: 0.7, ReactMs: 1.7, FWMs: 1.4, FWP95Ms: 2.0, SpeedupVsR: 1.286, DomNodes: 751,
	},
	{
		ID: "krause-swap-rows", Label: "Swap 2 rows in 1,000", Category: "krause",
		VanillaMs: 2.2, ReactMs: 37.1, FWMs: 2.7, FWP95Ms: 3.3, SpeedupVsR: 13.000, DomNodes: 8002,
	},
	{
		ID: "krause-clear-1k", Label: "Clear 1,000 rows", Category: "krause",
		VanillaMs: 2.3, ReactMs: 11.5, FWMs: 3.1, FWP95Ms: 3.8, SpeedupVsR: 3.710, DomNodes: 2,
	},
	{
		ID: "krause-remove-row", Label: "Remove 1 row from 1,000", Category: "krause",
		VanillaMs: 2.0, ReactMs: 6.9, FWMs: 2.9, FWP95Ms: 3.4, SpeedupVsR: 2.379, DomNodes: 7994,
	},
	{
		ID: "krause-update-10th", Label: "Update every 10th row in 1,000", Category: "krause",
		VanillaMs: 11.3, ReactMs: 20.8, FWMs: 11.7, FWP95Ms: 16.5, SpeedupVsR: 1.744, DomNodes: 8002,
	},
	{
		ID: "krause-select-row", Label: "Select a row in 1,000", Category: "krause",
		VanillaMs: 11.3, ReactMs: 20.6, FWMs: 12.5, FWP95Ms: 14.8, SpeedupVsR: 1.696, DomNodes: 8002,
	},
	{
		ID: "deep-update", Label: "Update one leaf of a deep tree", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.8, FWMs: 0.1, FWP95Ms: 0.2, SpeedupVsR: 8.000, DomNodes: 511,
	},
	{
		ID: "enterprise-subtree-update", Label: "Update one metric in a subtree", Category: "update",
		VanillaMs: 0.1, ReactMs: 0.6, FWMs: 0.1, FWP95Ms: 0.2, SpeedupVsR: 5.000, DomNodes: 497,
	},
	{
		ID: "deep-refresh", Label: "Refresh a deep tree, no changes", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.4, FWMs: 0.1, FWP95Ms: 0.2, SpeedupVsR: 4.000, DomNodes: 511,
	},
	{
		ID: "core-filter", Label: "Filter 200 rows to 66", Category: "update",
		VanillaMs: 0.2, ReactMs: 1.7, FWMs: 0.4, FWP95Ms: 0.5, SpeedupVsR: 4.250, DomNodes: 199,
	},
	{
		ID: "content-update", Label: "Update 60 card statuses", Category: "update",
		VanillaMs: 0.9, ReactMs: 3.3, FWMs: 1.1, FWP95Ms: 1.3, SpeedupVsR: 2.750, DomNodes: 601,
	},
	{
		ID: "core-update", Label: "Update 50 of 200 rows", Category: "update",
		VanillaMs: 0.5, ReactMs: 1.6, FWMs: 0.7, FWP95Ms: 0.9, SpeedupVsR: 2.286, DomNodes: 601,
	},
	{
		ID: "core-stress-update", Label: "Update 100 of 200 rows", Category: "update",
		VanillaMs: 0.9, ReactMs: 2.3, FWMs: 1.1, FWP95Ms: 1.3, SpeedupVsR: 2.000, DomNodes: 601,
	},
	{
		ID: "core-refresh", Label: "Refresh a list, no changes", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.2, FWMs: 0.1, FWP95Ms: 0.2, SpeedupVsR: 2.000, DomNodes: 601,
	},
	{
		ID: "primitive-remove", Label: "Remove 50 rows, primitive", Category: "primitive",
		VanillaMs: 0.1, ReactMs: 1.0, FWMs: 0.3, FWP95Ms: 0.4, SpeedupVsR: 3.333, DomNodes: 451,
	},
	{
		ID: "primitive-attribute-update", Label: "Update 100 attributes", Category: "primitive",
		VanillaMs: 0.3, ReactMs: 1.6, FWMs: 0.6, FWP95Ms: 0.7, SpeedupVsR: 2.667, DomNodes: 601,
	},
	{
		ID: "primitive-text-update", Label: "Update 200 text nodes", Category: "primitive",
		VanillaMs: 1.3, ReactMs: 2.6, FWMs: 1.2, FWP95Ms: 1.7, SpeedupVsR: 2.167, DomNodes: 601,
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
