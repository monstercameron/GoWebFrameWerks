//go:build !js || !wasm

package main

import "testing"

// The spread values below are copied from the recorded bench/vs-react/baseline.json
// (3 runs). primitive-text-update: fwVsVanillaRatio min 1.067, median 1.2, max 1.267.
// primitive-attribute-update: min 2.25, median 2.25, max 2.5.
func TestJudgeBenchMedian(t *testing.T) {
	recordedTextSpread := &benchSpread{Runs: 3, Min: 1.067, Median: 1.2, Max: 1.267, RelSpreadPct: 16.67}
	recordedAttrSpread := &benchSpread{Runs: 3, Min: 2.25, Median: 2.25, Max: 2.5, RelSpreadPct: 11.11}

	tests := []struct {
		name       string
		base, curr float64
		maxReg     float64
		sp         *benchSpread
		want       benchVerdict
	}{
		{
			name: "within the limit passes without a spread",
			base: 1.2, curr: 1.25, maxReg: 0.10, sp: nil,
			want: benchPass,
		},
		{
			name: "exactly at the limit passes",
			base: 2.0, curr: 2.2, maxReg: 0.10, sp: nil,
			want: benchPass,
		},
		{
			name: "over the limit with no spread fails",
			base: 1.0, curr: 1.2, maxReg: 0.10, sp: nil,
			want: benchFail,
		},
		{
			// Recorded attribute spread: band is 2.9 * (2.5-2.25)/2.25 = 0.32, delta 0.65.
			name: "regression larger than the recorded spread fails",
			base: 2.25, curr: 2.9, maxReg: 0.10, sp: recordedAttrSpread,
			want: benchFail,
		},
		{
			// Recorded attribute spread: band is 2.5 * 0.111 = 0.278, delta 0.25.
			name: "over the limit but inside the recorded spread is a flag",
			base: 2.25, curr: 2.5, maxReg: 0.10, sp: recordedAttrSpread,
			want: benchFlag,
		},
		{
			// Shape of the v1.15.0 failure (krause-swap-rows FW/V 1.222 against a limit of
			// 1.216 on a baseline of 1.216/1.15). The v1.15.0 runs were not recorded, so the
			// recorded text spread stands in for them. The delta of 0.165 is inside the
			// band of 0.204, so this run is a flag and does not fail the gate.
			name: "v1.15.0 krause-swap-rows shape is a flag with a recorded spread",
			base: 1.216 / 1.15, curr: 1.222, maxReg: 0.15, sp: recordedTextSpread,
			want: benchFlag,
		},
		{
			name: "RelSpreadPct alone is used when the range is absent",
			base: 1.0, curr: 1.2, maxReg: 0.10, sp: &benchSpread{RelSpreadPct: 30},
			want: benchFlag,
		},
		{
			name: "zero measured range gives no band",
			base: 1.0, curr: 1.2, maxReg: 0.10, sp: &benchSpread{Median: 1.2, Min: 1.2, Max: 1.2},
			want: benchFail,
		},
		{
			name: "invalid baseline never passes",
			base: 0, curr: 1.0, maxReg: 0.10, sp: recordedTextSpread,
			want: benchFail,
		},
		{
			name: "NaN current never passes",
			base: 1.0, curr: nan(), maxReg: 0.10, sp: recordedTextSpread,
			want: benchFail,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := judgeBenchMedian(tc.base, tc.curr, tc.maxReg, tc.sp); got != tc.want {
				t.Fatalf("judgeBenchMedian(%v, %v, %v) = %v, want %v", tc.base, tc.curr, tc.maxReg, got, tc.want)
			}
		})
	}
}

func nan() float64 {
	zero := 0.0
	return zero / zero
}
