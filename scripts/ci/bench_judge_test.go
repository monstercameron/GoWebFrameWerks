//go:build !js || !wasm

package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recordedSpread is a scenario's "spread" object as multi-run.mjs writes it,
// from the per-run FW/Vanilla values.
func recordedSpread(values []float64, median, iqr float64) *benchSpread {
	lo, hi := values[0], values[0]
	for _, v := range values {
		lo, hi = min(lo, v), max(hi, v)
	}
	return &benchSpread{Runs: len(values), Values: values, Min: lo, Median: median, Max: hi,
		IQR: iqr, RelSpreadPct: (hi - lo) / median * 100}
}

// recordedScenario is one comparison entry: medians in ms, the FW/Vanilla ratio
// and its spread.
func recordedScenario(fwMs, vanillaMs, ratio float64, sp *benchSpread) benchGateComparison {
	return benchGateComparison{ReactMedianMs: 30, FWMedianMs: fwMs, VanillaMedianMs: vanillaMs,
		SpeedupRatio: 2.5, FwVsVanillaRatio: &ratio, DOMParity: true, Spread: sp}
}

// Baseline entries copied from bench/vs-react/baseline.json.
func recordedBaseline(name string) benchGateComparison {
	switch name {
	case "krause-swap-rows": // IQR 10.3% of the median, range 20.7%
		return recordedScenario(3.5, 3.2, 1.057, recordedSpread([]float64{1.057, 1.031, 1.25}, 1.057, 0.109))
	case "primitive-text-update": // IQR 8.3%, range 16.7%
		return recordedScenario(1.8, 1.5, 1.2, recordedSpread([]float64{1.267, 1.2, 1.067}, 1.2, 0.1))
	case "core-filter": // IQR 28.6%, range 57.1%
		return recordedScenario(0.6, 0.3, 2.333, recordedSpread([]float64{2.333, 3, 1.667}, 2.333, 0.667))
	}
	panic("no recorded baseline for " + name)
}

// runRecordedGate runs the whole gate, with the workflow's limits, on a fixture
// whose named scenarios are replaced.
func runRecordedGate(t *testing.T, base, curr map[string]benchGateComparison) (stdout, summary string, err error) {
	t.Helper()
	build := func(over map[string]benchGateComparison) []byte {
		var doc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &doc); err != nil {
			t.Fatal(err)
		}
		for name, c := range over {
			doc.Comparison[name] = c
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	path := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", path)
	var out bytes.Buffer
	err = evaluateBenchGateWithLimits(build(curr), build(base), 0.15, 0.10, &out)
	md, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return out.String(), string(md), err
}

func TestBenchGateOnRecordedRuns(t *testing.T) {
	const flagged, failed = "FLAG", "FAIL"
	tests := []struct {
		name     string
		scenario string
		curr     benchGateComparison
		want     string
	}{
		{
			// CI run 50683811455, commit e1774f6 (v1.15.0): +15.6% against a
			// limit of +15%.
			name: "v1.15.0 krause-swap-rows is a flag", scenario: "krause-swap-rows",
			curr: recordedScenario(2.2, 1.8, 1.222, recordedSpread([]float64{1.158, 1.389, 1.105, 1.222, 1.222}, 1.222, 0.064)),
			want: flagged,
		},
		{
			// The spread of CI run 50554101077 (68% range) around a synthetic
			// +37%: the old band was the current range, which excused it.
			name: "a noisy current run does not excuse a regression", scenario: "krause-swap-rows",
			curr: recordedScenario(3.2, 2.2, 1.45, recordedSpread([]float64{1, 1.217, 1.429, 1.682, 1.143}, 1.217, 0.286)),
			want: failed,
		},
		{
			name: "a scenario with a current spread over 100% can still fail", scenario: "krause-swap-rows",
			curr: recordedScenario(4.4, 2.2, 2.0, recordedSpread([]float64{1, 2, 3}, 2, 1)),
			want: failed,
		},
		{
			// +24% on an IQR of 8.3% fails; the range, 16.7% and capped to 10%,
			// would have flagged it.
			name: "the range of the baseline does not count, its IQR does", scenario: "primitive-text-update",
			curr: recordedScenario(2.2, 1.5, 1.49, nil),
			want: failed,
		},
		{
			name: "the baseline IQR is capped", scenario: "core-filter",
			// +29% on a baseline IQR of 28.6%: over 15% + 10%.
			curr: recordedScenario(3, 1, 3.0, nil),
			want: failed,
		},
		{
			name: "inside the capped baseline IQR is a flag", scenario: "core-filter",
			curr: recordedScenario(2.8, 1, 2.8, nil),
			want: flagged,
		},
		// Synthetic +71% on core-filter, which the 0.5ms rule passed.
		{
			name: "+71% on a sub-millisecond scenario fails at 1.0ms", scenario: "core-filter",
			curr: recordedScenario(1.0, 0.25, 4.0, nil),
			want: failed,
		},
		{
			name: "+71% on a sub-millisecond scenario fails at 0.8ms", scenario: "core-filter",
			curr: recordedScenario(0.8, 0.2, 4.0, nil),
			want: failed,
		},
		{
			// Two ticks off 0.6ms gives 0.4/0.2 = 2.0, within the limit.
			name: "a sub-millisecond ratio inside two timer ticks is a flag", scenario: "core-filter",
			curr: recordedScenario(0.6, 0.2, 3.0, nil),
			want: flagged,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, summary, err := runRecordedGate(t,
				map[string]benchGateComparison{tc.scenario: recordedBaseline(tc.scenario)},
				map[string]benchGateComparison{tc.scenario: tc.curr})
			if (err != nil) != (tc.want == failed) {
				t.Fatalf("got error %v, want %s\n%s", err, tc.want, out)
			}
			var row string
			for line := range strings.Lines(summary) {
				if strings.HasPrefix(line, "| `"+tc.scenario+"`") {
					row = line
				}
			}
			if !strings.Contains(row, tc.want) {
				t.Fatalf("got summary row %q, want %s", row, tc.want)
			}
			heading := "#### Flagged: over the limit, not failing the gate (1)\n\n- `" + tc.scenario + "`"
			if got := strings.Contains(summary, heading); got != (tc.want == flagged) {
				t.Fatalf("got flag list %v, want %v\n%s", got, tc.want == flagged, summary)
			}
		})
	}
}

// Every scenario of the fixture moves by the same factor, under the 15%
// per-scenario limit, so that only the geomean is judged.
func TestBenchGateOverallUsesBaselineRuns(t *testing.T) {
	// Three runs whose geomean moved by 0%, -3% and +3%: IQR 3%.
	noisyRuns := []float64{1, 0.97, 1.03}
	quietRuns := []float64{1, 1, 1}
	tests := []struct {
		name   string
		runs   []float64
		factor float64
		want   string
	}{
		{"over 10% on quiet baseline runs fails", quietRuns, 1.12, "FAIL"},
		{"inside the baseline runs' IQR is a flag", noisyRuns, 1.12, "FLAG"},
		{"beyond the baseline runs' IQR fails", noisyRuns, 1.14, "FAIL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var fixture benchGateFile
			if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &fixture); err != nil {
				t.Fatal(err)
			}
			base := map[string]benchGateComparison{}
			curr := map[string]benchGateComparison{}
			for name, c := range fixture.Comparison {
				median := *c.FwVsVanillaRatio
				values := []float64{median * tc.runs[0], median * tc.runs[1], median * tc.runs[2]}
				c.Spread = recordedSpread(values, median, 0)
				base[name] = c
				moved := median * tc.factor
				c.FwVsVanillaRatio, c.Spread = &moved, nil
				curr[name] = c
			}
			out, summary, err := runRecordedGate(t, base, curr)
			if (err != nil) != (tc.want == "FAIL") {
				t.Fatalf("got error %v, want %s\n%s", err, tc.want, out)
			}
			if err != nil && !strings.Contains(err.Error(), "overall geomean") {
				t.Fatalf("got error %v, want only the overall geomean", err)
			}
			if !strings.Contains(summary, "| **"+tc.want) {
				t.Fatalf("got summary %s, want overall %s", summary, tc.want)
			}
		})
	}
}

// The mount subset's spread says nothing about the other 16 scenarios.
func TestBenchGateOverallIgnoresMountSpread(t *testing.T) {
	var base, curr benchGateFile
	for _, doc := range []*benchGateFile{&base, &curr} {
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), doc); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range curr.Comparison {
		moved := *c.FwVsVanillaRatio * 1.12
		c.FwVsVanillaRatio = &moved
		curr.Comparison[name] = c
	}
	curr.MountSubset.Spread = recordedSpread([]float64{1, 2, 3}, 2, 1)
	var out bytes.Buffer
	err := evaluateBenchGateParsedWithLimits(curr, base, 0.15, 0.10, &out)
	if err == nil || !strings.Contains(err.Error(), "overall geomean") {
		t.Fatalf("got %v, want an overall geomean failure\n%s", err, out.String())
	}
}

func TestJudgeBenchMedian(t *testing.T) {
	tests := []struct {
		name                      string
		base, curr, maxReg, noise float64
		want                      benchVerdict
	}{
		{"within the limit", 1.2, 1.25, 0.10, 0, benchPass},
		{"exactly at the limit", 2.0, 2.2, 0.10, 0, benchPass},
		{"over the limit with no noise", 1.0, 1.2, 0.10, 0, benchFail},
		{"inside limit plus noise", 1.0, 1.2, 0.10, 0.1, benchFlag},
		{"beyond limit plus noise", 1.0, 1.21, 0.10, 0.1, benchFail},
		{"invalid baseline", 0, 1.0, 0.10, 0.1, benchFail},
		{"NaN current", 1.0, math.NaN(), 0.10, 0.1, benchFail},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := judgeBenchMedian(tc.base, tc.curr, tc.maxReg, tc.noise); got != tc.want {
				t.Fatalf("judgeBenchMedian(%v, %v, %v, %v) = %v, want %v", tc.base, tc.curr, tc.maxReg, tc.noise, got, tc.want)
			}
		})
	}
}
