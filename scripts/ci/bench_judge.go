//go:build !js || !wasm

package main

// How bench-gate judges a median that is over its regression limit.
//
// The noise it forgives comes from the baseline's runs alone, so a current run
// cannot widen its own threshold by being noisy. It is the interquartile range,
// which one outlier run does not move, and it is capped, so that every
// scenario can fail: the threshold is at most limit + cap over the baseline.

import (
	"math"
	"slices"
)

const (
	// maxBenchScenarioNoise caps what baseline noise adds to a scenario's limit.
	maxBenchScenarioNoise = 0.10
	// maxBenchOverallNoise caps the same for the geomean, which averages out.
	maxBenchOverallNoise = 0.05
	// benchTimerTickMs is the resolution of performance.now() in the harness.
	benchTimerTickMs = 0.1
	// benchTimerTicks is how many ticks a sub-millisecond median may move and
	// still be quantization; multi-run.mjs rates that spread HIGH confidence.
	benchTimerTicks = 2
)

// benchVerdict is the outcome of judging one median against its limit.
type benchVerdict int

const (
	// benchPass: the median is within the regression limit.
	benchPass benchVerdict = iota
	// benchFlag: over the limit, but inside the baseline's noise. It is reported
	// and does not fail the gate.
	benchFlag
	// benchFail: over the limit by more than the noise.
	benchFail
)

// judgeBenchMedian decides one median-of-runs comparison. base is the baseline
// median, curr the current one, maxRegression the allowed fraction (0.10 for
// 10%) and noise the further fraction of base that is flagged and not failed.
func judgeBenchMedian(base, curr, maxRegression, noise float64) benchVerdict {
	if !isValidPositiveFloat(base) || !isValidPositiveFloat(curr) {
		return benchFail
	}
	if curr <= base*(1+maxRegression)+1e-9 {
		return benchPass
	}
	if curr <= base*(1+maxRegression+noise)+1e-9 {
		return benchFlag
	}
	return benchFail
}

// benchNoise returns the relative interquartile range of sp, at most ceiling,
// or 0 when none was recorded.
func benchNoise(sp *benchSpread, ceiling float64) float64 {
	if sp == nil || !isValidPositiveFloat(sp.Median) {
		return 0
	}
	return benchNoiseCapped(sp.IQR/sp.Median, ceiling)
}

func benchNoiseCapped(rel, ceiling float64) float64 {
	if !isValidPositiveFloat(rel) {
		return 0
	}
	return min(rel, ceiling)
}

// benchOverallIQR is the relative interquartile range of the geomean across the
// baseline's runs: each run's geomean over every scenario of value/median.
// Scenarios that did not record every run are left out.
func benchOverallIQR(base benchGateFile) float64 {
	runs := 0
	for _, c := range base.Comparison {
		if c.Spread != nil {
			runs = max(runs, len(c.Spread.Values))
		}
	}
	if runs < 2 {
		return 0
	}
	logSums := make([]float64, runs)
	used := 0
	for _, c := range base.Comparison {
		sp := c.Spread
		if sp == nil || len(sp.Values) != runs || !isValidPositiveFloat(sp.Median) ||
			slices.ContainsFunc(sp.Values, func(v float64) bool { return !isValidPositiveFloat(v) }) {
			continue
		}
		for i, v := range sp.Values {
			logSums[i] += math.Log(v / sp.Median)
		}
		used++
	}
	if used == 0 {
		return 0
	}
	for i := range logSums {
		logSums[i] = math.Exp(logSums[i] / float64(used))
	}
	slices.Sort(logSums)
	return (benchQuantile(logSums, 0.75) - benchQuantile(logSums, 0.25)) / benchQuantile(logSums, 0.5)
}

// benchQuantile interpolates linearly, as multi-run.mjs does. s is sorted and
// not empty.
func benchQuantile(s []float64, q float64) float64 {
	pos := float64(len(s)-1) * q
	lo, hi := int(math.Floor(pos)), int(math.Ceil(pos))
	return s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
}

// benchTimerJitter reports whether a sub-millisecond scenario (FW or Vanilla
// under 1ms) is over limit only by timer quantization: with benchTimerTicks
// taken off FW's median the ratio would be within it. curr is that ratio.
func benchTimerJitter(curr, limit float64, rc, bc benchGateComparison) bool {
	subMs := func(a, b float64) bool { return a > 0 && b > 0 && a <= 1 && b <= 1 }
	if rc.FWMedianMs <= 0 || bc.FWMedianMs <= 0 {
		return false
	}
	if !subMs(rc.FWMedianMs, bc.FWMedianMs) && !(subMs(rc.VanillaMedianMs, bc.VanillaMedianMs) && rc.VanillaMedianMs < 1 && bc.VanillaMedianMs < 1) {
		return false
	}
	lowered := math.Max(rc.FWMedianMs-benchTimerTicks*benchTimerTickMs, 0)
	return curr*lowered/rc.FWMedianMs <= limit+1e-9
}

// benchSpreadWarn reports whether the current runs of a scenario spread widely
// enough to say so beside its result. It changes no verdict.
func benchSpreadWarn(sp *benchSpread) bool {
	if sp == nil {
		return false
	}
	return isValidPositiveFloat(sp.RelSpreadPct) && sp.RelSpreadPct > benchSpreadWarningPct
}
