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

const (
	benchTimestamp         = "2026-12-18 · Headless Chromium · 3 warmups · 15 iterations · v0.2.0 (Wasm simd128)"
	benchMountGeoVsReact   = 0.63
	benchMountGeoVsVanilla = 2.95
	benchParityCount       = 23
	benchTotalScenarios    = 23
	benchReactVersion      = "React 19.2.4 (React.memo)"
	benchFWVersion         = "GoWebFrameWerks 0.2.0"
	benchVanillaVersion    = "Vanilla JS (ES2022)"
)

// benchResults holds all 23 scenarios directly transcribed from
// the v0.2.0 headless Chromium benchmark run (identical DOM checksums 23/23, 0 SANITY_WARN).
var benchResults = []benchRow{
	// Mount / First-Paint Subset (7 scenarios — led transparently per AGENTS.md §3.4)
	{
		ID: "krause-create-1k", Label: "Create 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 44.7, ReactMs: 61.0, FWMs: 106.3, ReactP95Ms: 83.3, FWP95Ms: 123.6,
		SpeedupVsR: 0.57, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-replace-1k", Label: "Replace 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 40.6, ReactMs: 56.5, FWMs: 137.8, ReactP95Ms: 69.1, FWP95Ms: 160.8,
		SpeedupVsR: 0.41, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "core-list-render", Label: "Core List Render (200 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 4.0, ReactMs: 6.4, FWMs: 10.5, ReactP95Ms: 8.0, FWP95Ms: 18.0,
		SpeedupVsR: 0.61, DomNodes: 601, DomParity: true,
	},
	{
		ID: "deep-render", Label: "Deep Tree Render (255 nodes)", Category: "mount", IsMountSubset: true,
		VanillaMs: 4.0, ReactMs: 6.1, FWMs: 6.8, ReactP95Ms: 9.3, FWP95Ms: 20.4,
		SpeedupVsR: 0.90, DomNodes: 511, DomParity: true,
	},
	{
		ID: "content-render", Label: "Content Grid Render (60 cards)", Category: "mount", IsMountSubset: true,
		VanillaMs: 5.0, ReactMs: 7.7, FWMs: 9.0, ReactP95Ms: 10.1, FWP95Ms: 28.1,
		SpeedupVsR: 0.86, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-append", Label: "Core List Append (+100 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 1.7, ReactMs: 4.9, FWMs: 5.6, ReactP95Ms: 5.6, FWP95Ms: 25.7,
		SpeedupVsR: 0.88, DomNodes: 901, DomParity: true,
	},
	{
		ID: "primitive-append", Label: "Primitive Append (+50 rows)", Category: "primitive", IsMountSubset: true,
		VanillaMs: 1.1, ReactMs: 4.3, FWMs: 10.1, ReactP95Ms: 5.4, FWP95Ms: 77.5,
		SpeedupVsR: 0.43, DomNodes: 751, DomParity: true,
	},

	// Krause 1k Interactive Updates & Reconciliations
	{
		ID: "krause-swap-rows", Label: "Swap 2 Rows (in 1,000)", Category: "krause",
		VanillaMs: 3.4, ReactMs: 45.1, FWMs: 3.2, ReactP95Ms: 57.3, FWP95Ms: 15.4,
		SpeedupVsR: 14.09, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-clear-1k", Label: "Clear 1,000 Rows", Category: "krause",
		VanillaMs: 3.4, ReactMs: 13.8, FWMs: 4.3, ReactP95Ms: 18.6, FWP95Ms: 6.5,
		SpeedupVsR: 3.21, DomNodes: 2, DomParity: true,
	},
	{
		ID: "krause-remove-row", Label: "Remove 1 Row (from 1,000)", Category: "krause",
		VanillaMs: 3.1, ReactMs: 8.7, FWMs: 3.4, ReactP95Ms: 12.6, FWP95Ms: 18.9,
		SpeedupVsR: 2.56, DomNodes: 7994, DomParity: true,
	},
	{
		ID: "krause-select-row", Label: "Select Row O(1) (in 1,000)", Category: "krause",
		VanillaMs: 13.4, ReactMs: 24.4, FWMs: 13.2, ReactP95Ms: 28.3, FWP95Ms: 22.8,
		SpeedupVsR: 1.85, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-update-10th", Label: "Update Every 10th Row (100/1k)", Category: "krause",
		VanillaMs: 13.2, ReactMs: 25.4, FWMs: 13.8, ReactP95Ms: 30.6, FWP95Ms: 31.0,
		SpeedupVsR: 1.84, DomNodes: 8002, DomParity: true,
	},

	// Fine-Grained Updates, Deep Trees & Subtrees
	{
		ID: "deep-update", Label: "Deep Tree Leaf Update (255 nodes)", Category: "update",
		VanillaMs: 0.1, ReactMs: 2.5, FWMs: 0.6, ReactP95Ms: 3.7, FWP95Ms: 1.8,
		SpeedupVsR: 4.17, DomNodes: 511, DomParity: true,
	},
	{
		ID: "deep-refresh", Label: "Deep Tree No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 1.6, FWMs: 0.4, ReactP95Ms: 3.1, FWP95Ms: 0.6,
		SpeedupVsR: 4.00, DomNodes: 511, DomParity: true,
	},
	{
		ID: "enterprise-subtree-update", Label: "Enterprise Subtree Metric Tick", Category: "update",
		VanillaMs: 0.4, ReactMs: 3.1, FWMs: 1.1, ReactP95Ms: 3.9, FWP95Ms: 1.9,
		SpeedupVsR: 2.82, DomNodes: 497, DomParity: true,
	},
	{
		ID: "content-update", Label: "Content Grid Status Update (60)", Category: "update",
		VanillaMs: 1.2, ReactMs: 5.4, FWMs: 2.3, ReactP95Ms: 8.1, FWP95Ms: 5.7,
		SpeedupVsR: 2.35, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-stress-update", Label: "Core Stress Update (100/200)", Category: "update",
		VanillaMs: 1.6, ReactMs: 4.5, FWMs: 2.6, ReactP95Ms: 7.0, FWP95Ms: 4.7,
		SpeedupVsR: 1.73, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-filter", Label: "Core List Filter (200 -> 66)", Category: "update",
		VanillaMs: 0.4, ReactMs: 3.8, FWMs: 2.5, ReactP95Ms: 5.2, FWP95Ms: 4.4,
		SpeedupVsR: 1.52, DomNodes: 199, DomParity: true,
	},
	{
		ID: "core-refresh", Label: "Core List No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.6, FWMs: 0.4, ReactP95Ms: 1.0, FWP95Ms: 0.6,
		SpeedupVsR: 1.50, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-update", Label: "Core List Partial Update (50/200)", Category: "update",
		VanillaMs: 0.9, ReactMs: 3.4, FWMs: 2.5, ReactP95Ms: 4.1, FWP95Ms: 4.0,
		SpeedupVsR: 1.36, DomNodes: 601, DomParity: true,
	},

	// Primitive DOM Scenarios
	{
		ID: "primitive-attribute-update", Label: "Primitive Attribute Update (100)", Category: "primitive",
		VanillaMs: 0.6, ReactMs: 3.3, FWMs: 3.3, ReactP95Ms: 4.7, FWP95Ms: 10.8,
		SpeedupVsR: 1.00, DomNodes: 601, DomParity: true,
	},
	{
		ID: "primitive-remove", Label: "Primitive Remove (-50 rows)", Category: "primitive",
		VanillaMs: 0.3, ReactMs: 2.5, FWMs: 2.6, ReactP95Ms: 3.9, FWP95Ms: 3.2,
		SpeedupVsR: 0.96, DomNodes: 451, DomParity: true,
	},
	{
		ID: "primitive-text-update", Label: "Primitive Text Update (200 rows)", Category: "primitive",
		VanillaMs: 1.3, ReactMs: 5.6, FWMs: 6.2, ReactP95Ms: 7.8, FWP95Ms: 10.0,
		SpeedupVsR: 0.90, DomNodes: 601, DomParity: true,
	},
}
