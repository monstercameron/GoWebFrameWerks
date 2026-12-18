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
	benchTimestamp         = "2026-12-18 · Headless Chromium · 3 warmups · 15 iterations · v0.1.0 (0.x)"
	benchMountGeoVsReact   = 0.57
	benchMountGeoVsVanilla = 3.26
	benchParityCount       = 23
	benchTotalScenarios    = 23
	benchReactVersion      = "React 19.2.4 (React.memo)"
	benchFWVersion         = "GoWebFrameWerks 0.1.0"
	benchVanillaVersion    = "Vanilla JS (ES2022)"
)

// benchResults holds all 23 scenarios directly transcribed from
// bench/vs-react/results-compare.json (identical DOM checksums 23/23).
var benchResults = []benchRow{
	// Mount / First-Paint Subset (7 scenarios — led transparently per AGENTS.md §3.4)
	{
		ID: "krause-create-1k", Label: "Create 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 41.7, ReactMs: 54.3, FWMs: 94.6, ReactP95Ms: 66.7, FWP95Ms: 122.8,
		SpeedupVsR: 0.57, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-replace-1k", Label: "Replace 1,000 Rows", Category: "krause", IsMountSubset: true,
		VanillaMs: 36.4, ReactMs: 53.1, FWMs: 95.8, ReactP95Ms: 61.8, FWP95Ms: 103.3,
		SpeedupVsR: 0.55, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "core-list-render", Label: "Core List Render (200 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 5.6, ReactMs: 7.2, FWMs: 15.3, ReactP95Ms: 11.1, FWP95Ms: 22.1,
		SpeedupVsR: 0.47, DomNodes: 601, DomParity: true,
	},
	{
		ID: "deep-render", Label: "Deep Tree Render (255 nodes)", Category: "mount", IsMountSubset: true,
		VanillaMs: 3.3, ReactMs: 7.5, FWMs: 9.3, ReactP95Ms: 9.7, FWP95Ms: 14.4,
		SpeedupVsR: 0.81, DomNodes: 511, DomParity: true,
	},
	{
		ID: "content-render", Label: "Content Grid Render (60 cards)", Category: "mount", IsMountSubset: true,
		VanillaMs: 5.6, ReactMs: 6.5, FWMs: 10.2, ReactP95Ms: 10.9, FWP95Ms: 16.8,
		SpeedupVsR: 0.64, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-append", Label: "Core List Append (+100 rows)", Category: "mount", IsMountSubset: true,
		VanillaMs: 1.9, ReactMs: 5.1, FWMs: 8.5, ReactP95Ms: 6.6, FWP95Ms: 13.4,
		SpeedupVsR: 0.60, DomNodes: 901, DomParity: true,
	},
	{
		ID: "primitive-append", Label: "Primitive Append (+50 rows)", Category: "primitive", IsMountSubset: true,
		VanillaMs: 1.0, ReactMs: 4.2, FWMs: 10.4, ReactP95Ms: 6.6, FWP95Ms: 18.2,
		SpeedupVsR: 0.40, DomNodes: 751, DomParity: true,
	},

	// Krause 1k Interactive Updates & Reconciliations
	{
		ID: "krause-swap-rows", Label: "Swap 2 Rows (in 1,000)", Category: "krause",
		VanillaMs: 3.3, ReactMs: 41.2, FWMs: 4.8, ReactP95Ms: 49.0, FWP95Ms: 11.8,
		SpeedupVsR: 8.58, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-update-10th", Label: "Update Every 10th Row (100/1k)", Category: "krause",
		VanillaMs: 13.0, ReactMs: 21.2, FWMs: 12.3, ReactP95Ms: 24.1, FWP95Ms: 16.1,
		SpeedupVsR: 1.72, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-select-row", Label: "Select Row O(1) (in 1,000)", Category: "krause",
		VanillaMs: 13.6, ReactMs: 19.5, FWMs: 12.7, ReactP95Ms: 23.7, FWP95Ms: 14.8,
		SpeedupVsR: 1.53, DomNodes: 8002, DomParity: true,
	},
	{
		ID: "krause-remove-row", Label: "Remove 1 Row (from 1,000)", Category: "krause",
		VanillaMs: 3.0, ReactMs: 7.1, FWMs: 5.0, ReactP95Ms: 8.2, FWP95Ms: 10.0,
		SpeedupVsR: 1.42, DomNodes: 7994, DomParity: true,
	},
	{
		ID: "krause-clear-1k", Label: "Clear 1,000 Rows", Category: "krause",
		VanillaMs: 3.0, ReactMs: 12.0, FWMs: 11.3, ReactP95Ms: 16.4, FWP95Ms: 14.2,
		SpeedupVsR: 1.06, DomNodes: 2, DomParity: true,
	},

	// Fine-Grained Updates, Deep Trees & Subtrees
	{
		ID: "deep-refresh", Label: "Deep Tree No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 1.2, FWMs: 0.3, ReactP95Ms: 2.6, FWP95Ms: 0.7,
		SpeedupVsR: 4.00, DomNodes: 511, DomParity: true,
	},
	{
		ID: "deep-update", Label: "Deep Tree Leaf Update (255 nodes)", Category: "update",
		VanillaMs: 0.1, ReactMs: 2.8, FWMs: 0.8, ReactP95Ms: 3.7, FWP95Ms: 1.5,
		SpeedupVsR: 3.50, DomNodes: 511, DomParity: true,
	},
	{
		ID: "enterprise-subtree-update", Label: "Enterprise Subtree Metric Tick", Category: "update",
		VanillaMs: 0.4, ReactMs: 3.1, FWMs: 1.2, ReactP95Ms: 5.0, FWP95Ms: 1.8,
		SpeedupVsR: 2.58, DomNodes: 497, DomParity: true,
	},
	{
		ID: "content-update", Label: "Content Grid Status Update (60)", Category: "update",
		VanillaMs: 1.2, ReactMs: 3.9, FWMs: 2.4, ReactP95Ms: 6.1, FWP95Ms: 3.8,
		SpeedupVsR: 1.63, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-stress-update", Label: "Core Stress Update (100/200)", Category: "update",
		VanillaMs: 1.4, ReactMs: 3.8, FWMs: 2.8, ReactP95Ms: 5.4, FWP95Ms: 4.2,
		SpeedupVsR: 1.36, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-update", Label: "Core List Partial Update (50/200)", Category: "update",
		VanillaMs: 1.0, ReactMs: 3.2, FWMs: 2.5, ReactP95Ms: 6.8, FWP95Ms: 3.9,
		SpeedupVsR: 1.28, DomNodes: 601, DomParity: true,
	},
	{
		ID: "core-filter", Label: "Core List Filter (200 -> 66)", Category: "update",
		VanillaMs: 0.3, ReactMs: 3.5, FWMs: 3.2, ReactP95Ms: 5.3, FWP95Ms: 5.1,
		SpeedupVsR: 1.09, DomNodes: 199, DomParity: true,
	},
	{
		ID: "core-refresh", Label: "Core List No-Op Refresh", Category: "update",
		VanillaMs: 0.0, ReactMs: 0.9, FWMs: 1.0, ReactP95Ms: 1.3, FWP95Ms: 1.8,
		SpeedupVsR: 0.90, DomNodes: 601, DomParity: true,
	},

	// Primitive DOM Scenarios
	{
		ID: "primitive-attribute-update", Label: "Primitive Attribute Update (100)", Category: "primitive",
		VanillaMs: 0.5, ReactMs: 3.3, FWMs: 3.3, ReactP95Ms: 5.2, FWP95Ms: 5.5,
		SpeedupVsR: 1.00, DomNodes: 601, DomParity: true,
	},
	{
		ID: "primitive-text-update", Label: "Primitive Text Update (200 rows)", Category: "primitive",
		VanillaMs: 1.3, ReactMs: 4.7, FWMs: 5.8, ReactP95Ms: 6.6, FWP95Ms: 8.9,
		SpeedupVsR: 0.81, DomNodes: 601, DomParity: true,
	},
	{
		ID: "primitive-remove", Label: "Primitive Remove (-50 rows)", Category: "primitive",
		VanillaMs: 0.3, ReactMs: 2.5, FWMs: 3.6, ReactP95Ms: 4.1, FWP95Ms: 5.4,
		SpeedupVsR: 0.69, DomNodes: 451, DomParity: true,
	},
}
