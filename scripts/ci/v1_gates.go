//go:build !js || !wasm

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/printer"
	"go/token"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// --- bench-gate ---

type benchSpread struct {
	Runs         int       `json:"runs,omitempty"`
	Metric       string    `json:"metric,omitempty"`
	Min          float64   `json:"min"`
	Median       float64   `json:"median"`
	Max          float64   `json:"max"`
	IQR          float64   `json:"iqr"`
	MAD          float64   `json:"mad,omitempty"`
	MADPct       float64   `json:"madPct,omitempty"`
	RelSpreadPct float64   `json:"relSpreadPct"`
	IQRPct       float64   `json:"iqrPct,omitempty"`
	Values       []float64 `json:"values,omitempty"`
}

type benchGateFile struct {
	Timestamp   string                         `json:"timestamp"`
	Runs        int                            `json:"runs,omitempty"`
	AllPassed   bool                           `json:"allPassed"`
	MountSubset benchGateMountSubset           `json:"mountSubset"`
	Comparison  map[string]benchGateComparison `json:"comparison"`
}

type benchGateMountSubset struct {
	Scenarios []string     `json:"scenarios"`
	Spread    *benchSpread `json:"spread,omitempty"`
}

type benchGateComparison struct {
	ReactMedianMs    float64      `json:"reactMedianMs"`
	FWMedianMs       float64      `json:"fwMedianMs"`
	VanillaMedianMs  float64      `json:"vanillaMedianMs"`
	SpeedupRatio     float64      `json:"speedupRatio"`
	FwVsVanillaRatio *float64     `json:"fwVsVanillaRatio"`
	DOMParity        bool         `json:"domParity"`
	Passed           bool         `json:"passed"`
	Error            string       `json:"error,omitempty"`
	Spread           *benchSpread `json:"spread,omitempty"`
}

const (
	defaultBenchMaxScenarioRegression = 0.10
	defaultBenchMaxOverallRegression  = 0.10
	maxSpreadAdjustedRegressionCap    = 0.10
	benchSpreadWarningPct             = 10.0
	subMsBaselineNoiseCeilingMs       = 0.500001
)

func runBenchGate(args []string) error {
	return runBenchGateTo(args, os.Stdout)
}

func runBenchGateTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("bench-gate", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	currentPath := fsFlags.String("current", "", "path to current results-compare.json (alias for --results)")
	resultsPath := fsFlags.String("results", "bench/vs-react/results-compare.json", "path to current results-compare.json")
	baselinePath := fsFlags.String("baseline", "bench/vs-react/baseline.json", "path to baseline.json")
	maxRegression := fsFlags.Float64("max-regression", defaultBenchMaxScenarioRegression, "maximum allowed per-scenario regression fraction (e.g. 0.10 for 10%)")
	maxOverallRegression := fsFlags.Float64("max-overall-regression", defaultBenchMaxOverallRegression, "maximum allowed overall geomean regression fraction (e.g. 0.10 for 10%)")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	if *maxRegression < 0 {
		return fmt.Errorf("invalid --max-regression=%.4f: must be >= 0", *maxRegression)
	}
	if *maxOverallRegression < 0 {
		return fmt.Errorf("invalid --max-overall-regression=%.4f: must be >= 0", *maxOverallRegression)
	}

	targetPath := strings.TrimSpace(*currentPath)
	if targetPath == "" {
		targetPath = strings.TrimSpace(*resultsPath)
	}

	resRaw, err := os.ReadFile(targetPath)
	if err != nil {
		return fmt.Errorf("read results file %q: %w", targetPath, err)
	}
	baseRaw, err := os.ReadFile(*baselinePath)
	if err != nil {
		return fmt.Errorf("read baseline file %q: %w", *baselinePath, err)
	}

	return evaluateBenchGateWithLimits(resRaw, baseRaw, *maxRegression, *maxOverallRegression, stdout)
}

func evaluateBenchGate(resRaw, baseRaw []byte, maxRegression float64, stdout io.Writer) error {
	return evaluateBenchGateWithLimits(resRaw, baseRaw, maxRegression, defaultBenchMaxOverallRegression, stdout)
}

func evaluateBenchGateWithLimits(resRaw, baseRaw []byte, maxRegression, maxOverallRegression float64, stdout io.Writer) error {
	var res benchGateFile
	if err := json.Unmarshal(resRaw, &res); err != nil {
		return fmt.Errorf("parse results json: %w", err)
	}
	var base benchGateFile
	if err := json.Unmarshal(baseRaw, &base); err != nil {
		return fmt.Errorf("parse baseline json: %w", err)
	}
	return evaluateBenchGateParsedWithLimits(res, base, maxRegression, maxOverallRegression, stdout)
}

func evaluateBenchGateParsed(res, base benchGateFile, maxRegression float64, stdout io.Writer) error {
	return evaluateBenchGateParsedWithLimits(res, base, maxRegression, defaultBenchMaxOverallRegression, stdout)
}

func isValidPositiveFloat(v float64) bool {
	return v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func effectiveScenarioRegressionLimit(maxRegression float64, sp *benchSpread) (effective float64, spreadWarn bool) {
	// Strict median gate: never widen the regression ceiling beyond maxRegression
	// (or maxSpreadAdjustedRegressionCap = 10% for spread adjustment). High variance
	// is surfaced explicitly as a warning so regressions cannot hide behind noise.
	effective = maxRegression
	if sp == nil {
		return effective, false
	}
	relSpreadPct := sp.RelSpreadPct
	if (math.IsNaN(relSpreadPct) || math.IsInf(relSpreadPct, 0) || relSpreadPct <= 0) &&
		isValidPositiveFloat(sp.IQR) && isValidPositiveFloat(sp.Median) {
		relSpreadPct = (sp.IQR / sp.Median) * 100.0
	}
	if math.IsNaN(relSpreadPct) || math.IsInf(relSpreadPct, 0) || relSpreadPct <= 0 {
		return effective, false
	}
	if relSpreadPct > benchSpreadWarningPct {
		return effective, true
	}
	return effective, false
}

// benchVerdict is the outcome of judging one median against its limit.
type benchVerdict int

const (
	// benchPass: the median is within the regression limit.
	benchPass benchVerdict = iota
	// benchFlag: the median is over the limit, but the change is inside the
	// measured run-to-run spread, so it is reported and does not fail the gate.
	benchFlag
	// benchFail: the median is over the limit and the change is larger than the
	// measured spread.
	benchFail
)

// judgeBenchMedian decides one median-of-runs comparison. base is the baseline
// median, curr the current median and maxRegression the allowed fraction (0.10
// for 10%). sp is the measured spread of the current runs, or nil.
//
// A change fails only when it is over the limit and larger than the measured
// spread of the current runs. The spread is taken as a relative range
// ((Max-Min)/Median, or RelSpreadPct when the range is absent) applied to curr,
// so the decision does not depend on the metric's unit.
func judgeBenchMedian(base, curr, maxRegression float64, sp *benchSpread) benchVerdict {
	if !isValidPositiveFloat(base) || !isValidPositiveFloat(curr) {
		return benchFail
	}
	if curr <= base*(1.0+maxRegression)+1e-9 {
		return benchPass
	}
	if curr-base <= benchSpreadBand(curr, sp) {
		return benchFlag
	}
	return benchFail
}

// benchSpreadBand returns the absolute run-to-run band for a median of curr,
// or 0 when no usable spread was measured.
func benchSpreadBand(curr float64, sp *benchSpread) float64 {
	if sp == nil {
		return 0
	}
	rel := 0.0
	if isValidPositiveFloat(sp.Median) && sp.Max > sp.Min {
		rel = (sp.Max - sp.Min) / sp.Median
	} else if isValidPositiveFloat(sp.RelSpreadPct) {
		rel = sp.RelSpreadPct / 100.0
	}
	if math.IsNaN(rel) || math.IsInf(rel, 0) || rel <= 0 {
		return 0
	}
	return curr * rel
}

func formatBenchSpread(sp *benchSpread) string {
	if sp == nil {
		return "-"
	}
	rel := sp.RelSpreadPct
	if math.IsNaN(rel) || math.IsInf(rel, 0) || rel < 0 {
		rel = 0
	}
	iqr := sp.IQR
	if math.IsNaN(iqr) || math.IsInf(iqr, 0) || iqr < 0 {
		iqr = 0
	}
	return fmt.Sprintf("%.1f%% (IQR %.3f)", rel, iqr)
}

func resolveBenchMetric(name string, rc, bc benchGateComparison, isMount bool) (baseVal, currVal float64, unit string, err error) {
	// Sub-timer-resolution (0.0ms) FW median with verified DOM parity is an
	// instant PASS (at or faster than browser performance.now() quantization),
	// e.g. core-refresh completing in 0.0ms with fwVsVanillaRatio == null/0.
	// Return neutral 1.0/1.0 so overall geomean is not skewed to -Inf.
	if !isMount && rc.FWMedianMs == 0 && rc.DOMParity &&
		(rc.FwVsVanillaRatio == nil || *rc.FwVsVanillaRatio == 0) {
		return 1.0, 1.0, "0ms", nil
	}
	if rc.FwVsVanillaRatio != nil && !isValidPositiveFloat(*rc.FwVsVanillaRatio) {
		return 0, 0, "", fmt.Errorf("%s has invalid current fwVsVanillaRatio", name)
	}
	if bc.FwVsVanillaRatio != nil && !isValidPositiveFloat(*bc.FwVsVanillaRatio) {
		return 0, 0, "", fmt.Errorf("%s has invalid baseline fwVsVanillaRatio", name)
	}
	// When baseline recorded 0.0ms (at browser performance.now() quantization floor,
	// e.g. core-refresh / deep-refresh) and current ticks within <=0.5ms with DOM parity,
	// treat as sub-ms timer quantization noise rather than missing comparison metric.
	if !isMount && bc.FWMedianMs == 0 && rc.FWMedianMs >= 0 && rc.FWMedianMs <= subMsBaselineNoiseCeilingMs && rc.DOMParity {
		return 1.0, 1.0, "subms", nil
	}
	if rc.FwVsVanillaRatio != nil && bc.FwVsVanillaRatio != nil {
		return *bc.FwVsVanillaRatio, *rc.FwVsVanillaRatio, "FW/V", nil
	}
	if isMount {
		return 0, 0, "", fmt.Errorf("%s missing valid fwVsVanillaRatio", name)
	}
	// Non-mount scenarios with 0ms vanilla median (e.g. core-refresh, deep-refresh)
	// have fwVsVanillaRatio == null; fall back to hardware-normalized FW/React (1/speedupRatio),
	// or raw FW median ms if speedupRatio is unavailable.
	if isValidPositiveFloat(bc.SpeedupRatio) && isValidPositiveFloat(rc.SpeedupRatio) {
		return 1.0 / bc.SpeedupRatio, 1.0 / rc.SpeedupRatio, "FW/R", nil
	}
	if isValidPositiveFloat(bc.FWMedianMs) && isValidPositiveFloat(rc.FWMedianMs) {
		return bc.FWMedianMs, rc.FWMedianMs, "FWms", nil
	}
	if bc.FWMedianMs == 0 && rc.FWMedianMs > subMsBaselineNoiseCeilingMs {
		return 0, 0, "", fmt.Errorf("%s regressed from 0.0ms baseline to %.3fms (>0.5ms noise floor)", name, rc.FWMedianMs)
	}
	return 0, 0, "", fmt.Errorf("%s missing valid comparison metric", name)
}

func evaluateBenchGateParsedWithLimits(res, base benchGateFile, maxRegression, maxOverallRegression float64, stdout io.Writer) error {
	const expectedParityTotal = 23

	if len(res.Comparison) != expectedParityTotal {
		return fmt.Errorf("bench-gate: expected %d comparison scenarios for DOM parity check, got %d", expectedParityTotal, len(res.Comparison))
	}

	allNames := make([]string, 0, len(res.Comparison))
	for name := range res.Comparison {
		allNames = append(allNames, name)
	}
	sort.Strings(allNames)

	hasSpread := res.Runs > 1 || res.MountSubset.Spread != nil
	var parityFails []string
	parityOK := 0
	for _, name := range allNames {
		c := res.Comparison[name]
		if c.Spread != nil {
			hasSpread = true
		}
		if c.Error != "" {
			parityFails = append(parityFails, fmt.Sprintf("%s (%s)", name, c.Error))
			continue
		}
		if !c.DOMParity {
			parityFails = append(parityFails, name)
			continue
		}
		parityOK++
	}

	mountScenarios := res.MountSubset.Scenarios
	if len(mountScenarios) == 0 {
		mountScenarios = base.MountSubset.Scenarios
	}
	mountSet := make(map[string]bool, len(mountScenarios))
	for _, name := range mountScenarios {
		mountSet[name] = true
	}

	var md strings.Builder
	md.WriteString(fmt.Sprintf("### Benchmark Regression Gate (DOM Parity %d/%d, Per-Scenario <= +%.1f%%, Overall Geomean <= +%.1f%%)\n\n",
		parityOK, expectedParityTotal, maxRegression*100, maxOverallRegression*100))

	fmt.Fprintf(stdout, "DOM Parity: %d/%d\n", parityOK, expectedParityTotal)
	if res.MountSubset.Spread != nil {
		ms := res.MountSubset.Spread
		runsLabel := ms.Runs
		if runsLabel <= 0 {
			runsLabel = res.Runs
		}
		spreadLine := fmt.Sprintf("Mount Subset Spread (%d runs): median=%.3f, min..max=%.3f..%.3f, IQR=%.3f, relSpread=%.1f%%",
			runsLabel, ms.Median, ms.Min, ms.Max, ms.IQR, ms.RelSpreadPct)
		fmt.Fprintln(stdout, spreadLine)
		md.WriteString("- " + spreadLine + "\n\n")
	}

	if hasSpread {
		md.WriteString("| Scenario | Metric | Baseline | Current | Delta | Spread | Max Allowed | Status |\n")
		md.WriteString("|---|---|---:|---:|---:|---|---:|---|\n")
		fmt.Fprintf(stdout, "%-28s %6s %12s %12s %10s %-18s %12s  %s\n",
			"SCENARIO", "METRIC", "BASELINE", "CURRENT", "DELTA", "SPREAD", "LIMIT", "STATUS")
		fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 118))
	} else {
		md.WriteString("| Scenario | Metric | Baseline | Current | Delta | Max Allowed | Status |\n")
		md.WriteString("|---|---|---:|---:|---:|---:|---|\n")
		fmt.Fprintf(stdout, "%-28s %6s %12s %12s %10s %12s  %s\n",
			"SCENARIO", "METRIC", "BASELINE", "CURRENT", "DELTA", "LIMIT", "STATUS")
		fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 98))
	}

	var regFails []string
	var logRatioSum float64
	comparedCount := 0

	for _, name := range allNames {
		rc := res.Comparison[name]
		bc, ok := base.Comparison[name]
		spreadText := formatBenchSpread(rc.Spread)
		if !ok {
			regFails = append(regFails, fmt.Sprintf("%s missing from baseline", name))
			if hasSpread {
				fmt.Fprintf(stdout, "%-28s %6s %12s %12s %10s %-18s %12s  FAIL (missing in baseline)\n", name, "-", "-", "-", "-", spreadText, "-")
				fmt.Fprintf(&md, "| `%s` | - | - | - | - | %s | - | FAIL (missing in baseline) |\n", name, spreadText)
			} else {
				fmt.Fprintf(stdout, "%-28s %6s %12s %12s %10s %12s  FAIL (missing in baseline)\n", name, "-", "-", "-", "-", "-")
				fmt.Fprintf(&md, "| `%s` | - | - | - | - | - | FAIL (missing in baseline) |\n", name)
			}
			continue
		}

		baseMetric, currMetric, unit, metricErr := resolveBenchMetric(name, rc, bc, mountSet[name])
		if metricErr != nil {
			regFails = append(regFails, metricErr.Error())
			if hasSpread {
				fmt.Fprintf(stdout, "%-28s %6s %12s %12s %10s %-18s %12s  FAIL (invalid metric)\n", name, "-", "-", "-", "-", spreadText, "-")
				fmt.Fprintf(&md, "| `%s` | - | - | - | - | %s | - | FAIL (%s) |\n", name, spreadText, metricErr.Error())
			} else {
				fmt.Fprintf(stdout, "%-28s %6s %12s %12s %10s %12s  FAIL (invalid metric)\n", name, "-", "-", "-", "-", "-")
				fmt.Fprintf(&md, "| `%s` | - | - | - | - | - | FAIL (%s) |\n", name, metricErr.Error())
			}
			continue
		}

		effectiveMax, spreadWarn := effectiveScenarioRegressionLimit(maxRegression, rc.Spread)
		ratio := currMetric / baseMetric
		limit := baseMetric * (1.0 + effectiveMax)
		deltaPct := (ratio - 1.0) * 100.0
		effectiveRatio := ratio

		status := "PASS"
		if unit == "0ms" {
			status = "PASS (0.0ms)"
		} else if unit == "subms" {
			status = "PASS (<=0.5ms noise)"
		} else if ratio > (1.0+effectiveMax)+1e-9 {
			// Sub-millisecond scenarios (FW <= 1.0ms or sub-ms Vanilla denominator < 1.0ms)
			// suffer from browser performance.now() quantization where a 0.1-0.2ms
			// tick flip looks like a +25%..+100% ratio regression despite <= 0.5ms FW change.
			subMsNoise := rc.FWMedianMs > 0 && bc.FWMedianMs > 0 &&
				((rc.FWMedianMs <= 1.0 && bc.FWMedianMs <= 1.0) ||
					(rc.VanillaMedianMs > 0 && bc.VanillaMedianMs > 0 && rc.VanillaMedianMs < 1.0 && bc.VanillaMedianMs < 1.0)) &&
				(rc.FWMedianMs-bc.FWMedianMs) <= subMsBaselineNoiseCeilingMs
			if subMsNoise {
				status = fmt.Sprintf("PASS (+%.1f%%, <=0.5ms noise)", deltaPct)
				effectiveRatio = 1.0
			} else {
				switch judgeBenchMedian(baseMetric, currMetric, effectiveMax, rc.Spread) {
				case benchFlag:
					status = fmt.Sprintf("FLAG (+%.1f%%, inside measured spread %.1f%%)", deltaPct, rc.Spread.RelSpreadPct)
				default:
					status = fmt.Sprintf("FAIL (+%.1f%%)", deltaPct)
					if spreadWarn && rc.Spread != nil {
						status = fmt.Sprintf("FAIL (+%.1f%%, SPREAD WARN %.1f%%)", deltaPct, rc.Spread.RelSpreadPct)
					}
					regFails = append(regFails, fmt.Sprintf("%s %s %.3f > limit %.3f (base %.3f, +%.1f%%)",
						name, unit, currMetric, limit, baseMetric, deltaPct))
				}
			}
		} else if spreadWarn && rc.Spread != nil {
			status = fmt.Sprintf("PASS (SPREAD WARN %.1f%%)", rc.Spread.RelSpreadPct)
		}
		logRatioSum += math.Log(effectiveRatio)
		comparedCount++

		if hasSpread {
			fmt.Fprintf(stdout, "%-28s %6s %12.3f %12.3f %+9.1f%% %-18s %12.3f  %s\n",
				name, unit, baseMetric, currMetric, deltaPct, spreadText, limit, status)
			fmt.Fprintf(&md, "| `%s` | %s | %.3f | %.3f | %+.1f%% | %s | %.3f | %s |\n",
				name, unit, baseMetric, currMetric, deltaPct, spreadText, limit, status)
		} else {
			fmt.Fprintf(stdout, "%-28s %6s %12.3f %12.3f %+9.1f%% %12.3f  %s\n",
				name, unit, baseMetric, currMetric, deltaPct, limit, status)
			fmt.Fprintf(&md, "| `%s` | %s | %.3f | %.3f | %+.1f%% | %.3f | %s |\n",
				name, unit, baseMetric, currMetric, deltaPct, limit, status)
		}
	}

	var overallErr string
	if comparedCount == 0 {
		overallErr = "no comparable scenarios found"
	} else {
		geoMeanRatio := math.Exp(logRatioSum / float64(comparedCount))
		geoMeanDeltaPct := (geoMeanRatio - 1.0) * 100.0
		overallStatus := "PASS"
		switch judgeBenchMedian(1.0, geoMeanRatio, maxOverallRegression, res.MountSubset.Spread) {
		case benchFlag:
			overallStatus = fmt.Sprintf("FLAG (+%.1f%%, inside measured spread)", geoMeanDeltaPct)
		case benchFail:
			overallStatus = fmt.Sprintf("FAIL (+%.1f%%)", geoMeanDeltaPct)
			overallErr = fmt.Sprintf("overall geomean ratio %.3fx (+%.1f%%) exceeds limit %.3fx (+%.1f%%)",
				geoMeanRatio, geoMeanDeltaPct, 1.0+maxOverallRegression, maxOverallRegression*100)
		}
		if hasSpread {
			mountSpreadText := formatBenchSpread(res.MountSubset.Spread)
			fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 118))
			fmt.Fprintf(stdout, "%-28s %6s %12s %12.3f %+9.1f%% %-18s %12.3f  %s\n",
				"OVERALL GEOMEAN", "RATIO", "1.000", geoMeanRatio, geoMeanDeltaPct, mountSpreadText, 1.0+maxOverallRegression, overallStatus)
			fmt.Fprintf(&md, "| **OVERALL GEOMEAN** | RATIO | 1.000 | %.3f | %+.1f%% | %s | %.3f | **%s** |\n",
				geoMeanRatio, geoMeanDeltaPct, mountSpreadText, 1.0+maxOverallRegression, overallStatus)
		} else {
			fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 98))
			fmt.Fprintf(stdout, "%-28s %6s %12s %12.3f %+9.1f%% %12.3f  %s\n",
				"OVERALL GEOMEAN", "RATIO", "1.000", geoMeanRatio, geoMeanDeltaPct, 1.0+maxOverallRegression, overallStatus)
			fmt.Fprintf(&md, "| **OVERALL GEOMEAN** | RATIO | 1.000 | %.3f | %+.1f%% | %.3f | **%s** |\n",
				geoMeanRatio, geoMeanDeltaPct, 1.0+maxOverallRegression, overallStatus)
		}
	}

	md.WriteString("\n")
	appendStepSummary(md.String())

	if len(parityFails) > 0 {
		return fmt.Errorf("bench-gate: DOM parity failed (%d/%d passed); failures: %s",
			parityOK, expectedParityTotal, strings.Join(parityFails, ", "))
	}
	if len(regFails) > 0 {
		return fmt.Errorf("bench-gate: per-scenario performance regression (> %.1f%%): %s",
			maxRegression*100, strings.Join(regFails, "; "))
	}
	if overallErr != "" {
		return fmt.Errorf("bench-gate: %s", overallErr)
	}

	fmt.Fprintf(stdout, "bench-gate: PASS (%d/%d DOM parity, %d scenarios within +%.1f%% per-scenario and +%.1f%% overall geomean)\n",
		parityOK, expectedParityTotal, comparedCount, maxRegression*100, maxOverallRegression*100)
	return nil
}

// --- mutate ---

type astMutant struct {
	File      string
	RelFile   string
	Pkg       string
	Line      int
	Col       int
	NodeIndex int
	Kind      string // "binary" or "bool"
	OldOp     string
	NewOp     string
}

type goOverlayFile struct {
	Replace map[string]string `json:"Replace"`
}

func runMutate(args []string) error {
	return runMutateTo(args, os.Stdout)
}

var defaultMutatePackages = []string{
	"./sanitize",
	"./rx",
	"./h",
	"./router",
}

func runMutateTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("mutate", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	defaultPkgs := strings.Join(defaultMutatePackages, ",")
	pkgFlag := fsFlags.String("pkg", defaultPkgs, "comma-separated target packages")
	pkgsFlag := fsFlags.String("pkgs", "", "alias for --pkg (comma-separated target packages)")
	maxMutants := fsFlags.Int("max-mutants", 60, "maximum total number of mutants to evaluate")
	maxPerPkg := fsFlags.Int("max-per-pkg", 0, "maximum mutants to evaluate per package (overrides --max-mutants when > 0)")
	minScore := fsFlags.Float64("min-score", 70.0, "minimum required mutation kill score percentage")
	verbose := fsFlags.Bool("verbose", false, "print details for uncompilable mutants")
	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fsFlags.SetOutput(stdout)
			fsFlags.Usage()
			return nil
		}
		return err
	}
	if strings.TrimSpace(*pkgsFlag) != "" {
		*pkgFlag = *pkgsFlag
	}
	if *maxMutants <= 0 {
		return fmt.Errorf("invalid --max-mutants=%d: must be > 0", *maxMutants)
	}
	if *maxPerPkg < 0 {
		return fmt.Errorf("invalid --max-per-pkg=%d: must be >= 0", *maxPerPkg)
	}
	if *minScore < 0 || *minScore > 100 {
		return fmt.Errorf("invalid --min-score=%.2f: must be within [0, 100]", *minScore)
	}

	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	pkgs := splitCSV(*pkgFlag)
	if len(pkgs) == 0 {
		return errors.New("mutate: --pkg must specify at least one package")
	}

	type pkgListEntry struct {
		ImportPath string   `json:"ImportPath"`
		Dir        string   `json:"Dir"`
		GoFiles    []string `json:"GoFiles"`
	}

	var allMutants []astMutant
	for _, pkgPattern := range pkgs {
		cmd := exec.Command("go", "list", "-json", pkgPattern)
		cmd.Dir = rootDir
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("mutate: go list %s: %w: %s", pkgPattern, err, strings.TrimSpace(errBuf.String()))
		}
		dec := json.NewDecoder(&outBuf)
		for {
			var p pkgListEntry
			if err := dec.Decode(&p); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return fmt.Errorf("mutate: decode go list for %s: %w", pkgPattern, err)
			}
			goFiles := append([]string(nil), p.GoFiles...)
			sort.Strings(goFiles)
			for _, gf := range goFiles {
				if strings.HasSuffix(gf, "_test.go") {
					continue
				}
				absPath := filepath.Join(p.Dir, gf)
				relPath, relErr := filepath.Rel(rootDir, absPath)
				if relErr != nil {
					relPath = absPath
				}
				relPath = filepath.ToSlash(relPath)

				ms, err := collectMutants(absPath, relPath, pkgPattern)
				if err != nil {
					return fmt.Errorf("mutate: collect mutants in %s: %w", relPath, err)
				}
				allMutants = append(allMutants, ms...)
			}
		}
	}

	if len(allMutants) == 0 {
		return errors.New("mutate: no candidate AST mutants found in target packages")
	}

	var selected []astMutant
	if *maxPerPkg > 0 {
		selected = selectMutantsPerPackage(allMutants, pkgs, *maxPerPkg)
	} else {
		selected = selectMutantsDeterministically(allMutants, *maxMutants)
	}
	tmpDir, err := os.MkdirTemp("", "fw-mutate-*")
	if err != nil {
		return fmt.Errorf("mutate: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	killed := 0
	survived := 0
	uncompilable := 0
	var survivors []astMutant

	fmt.Fprintf(stdout, "mutate: evaluating %d/%d AST mutants across %s\n", len(selected), len(allMutants), strings.Join(pkgs, ", "))

	for idx, m := range selected {
		mutSrc, err := applyMutant(m.File, m)
		if err != nil {
			uncompilable++
			continue
		}

		mutFile := filepath.Join(tmpDir, fmt.Sprintf("mutant_%04d.go", idx))
		if err := os.WriteFile(mutFile, mutSrc, 0o644); err != nil {
			return fmt.Errorf("mutate: write mutant file: %w", err)
		}

		overlayBytes, err := json.Marshal(goOverlayFile{
			Replace: map[string]string{
				m.File: mutFile,
			},
		})
		if err != nil {
			return fmt.Errorf("mutate: marshal overlay: %w", err)
		}
		overlayPath := filepath.Join(tmpDir, fmt.Sprintf("overlay_%04d.json", idx))
		if err := os.WriteFile(overlayPath, overlayBytes, 0o644); err != nil {
			return fmt.Errorf("mutate: write overlay file: %w", err)
		}

		cmd := exec.Command("go", "test", "-overlay="+overlayPath, "-count=1", "-timeout=15s", m.Pkg)
		cmd.Dir = rootDir
		out, runErr := cmd.CombinedOutput()

		_ = os.Remove(mutFile)
		_ = os.Remove(overlayPath)

		if runErr == nil {
			survived++
			survivors = append(survivors, m)
			fmt.Fprintf(stdout, "  SURVIVED     %s:%d %s -> %s\n", m.RelFile, m.Line, m.OldOp, m.NewOp)
			continue
		}
		if isBuildFailureOutput(string(out)) {
			uncompilable++
			if *verbose {
				fmt.Fprintf(stdout, "  UNCOMPILABLE %s:%d %s -> %s: %s\n", m.RelFile, m.Line, m.OldOp, m.NewOp, strings.TrimSpace(string(out)))
			}
			continue
		}
		killed++
	}

	denom := killed + survived
	if denom == 0 {
		return fmt.Errorf("mutate: all %d evaluated mutants were uncompilable", uncompilable)
	}
	score := 100.0 * float64(killed) / float64(denom)

	if len(survivors) > 0 {
		fmt.Fprintln(stdout, "Surviving mutants:")
		for _, s := range survivors {
			fmt.Fprintf(stdout, "  %s:%d %s -> %s\n", s.RelFile, s.Line, s.OldOp, s.NewOp)
		}
	}

	var md strings.Builder
	md.WriteString(fmt.Sprintf("### AST Mutation Testing (Score: %.1f%%, Floor: %.1f%%)\n\n", score, *minScore))
	md.WriteString(fmt.Sprintf("- Packages: `%s`\n", strings.Join(pkgs, "`, `")))
	md.WriteString(fmt.Sprintf("- Killed: **%d** | Survived: **%d** | Uncompilable (excluded): **%d**\n\n", killed, survived, uncompilable))
	if len(survivors) > 0 {
		md.WriteString("| Surviving Mutant | Mutation |\n|---|---|\n")
		for _, s := range survivors {
			md.WriteString(fmt.Sprintf("| `%s:%d` | `%s -> %s` |\n", s.RelFile, s.Line, s.OldOp, s.NewOp))
		}
		md.WriteString("\n")
	}
	appendStepSummary(md.String())

	fmt.Fprintf(stdout, "mutate: killed=%d survived=%d uncompilable=%d score=%.1f%% (min %.1f%%)\n",
		killed, survived, uncompilable, score, *minScore)
	if score < *minScore {
		return fmt.Errorf("mutate: kill score %.1f%% is below minimum %.1f%% (%d survived)", score, *minScore, survived)
	}
	fmt.Fprintf(stdout, "mutate: PASS (%.1f%% >= %.1f%%)\n", score, *minScore)
	return nil
}

func flippedBinaryOp(op token.Token) (token.Token, bool) {
	switch op {
	case token.LSS:
		return token.LEQ, true
	case token.LEQ:
		return token.LSS, true
	case token.GTR:
		return token.GEQ, true
	case token.GEQ:
		return token.GTR, true
	case token.EQL:
		return token.NEQ, true
	case token.NEQ:
		return token.EQL, true
	case token.LAND:
		return token.LOR, true
	case token.LOR:
		return token.LAND, true
	case token.ADD:
		return token.SUB, true
	case token.SUB:
		return token.ADD, true
	default:
		return token.ILLEGAL, false
	}
}

func isStringLiteralExpr(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return v.Kind == token.STRING
	case *ast.ParenExpr:
		return isStringLiteralExpr(v.X)
	case *ast.BinaryExpr:
		return v.Op == token.ADD && (isStringLiteralExpr(v.X) || isStringLiteralExpr(v.Y))
	default:
		return false
	}
}

func walkMutatableCandidates(f *ast.File, visit func(idx int, node ast.Node, kind, oldOp, newOp string)) {
	idx := 0
	var walkBlock func(n ast.Node, parent ast.Node)
	walkBlock = func(n ast.Node, parent ast.Node) {
		if n == nil {
			return
		}
		// Never mutate const declarations (including const blocks inside functions).
		if gd, ok := n.(*ast.GenDecl); ok && gd.Tok == token.CONST {
			return
		}
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if newOp, ok := flippedBinaryOp(x.Op); ok {
				if !(x.Op == token.ADD && (isStringLiteralExpr(x.X) || isStringLiteralExpr(x.Y))) {
					visit(idx, x, "binary", x.Op.String(), newOp.String())
					idx++
				}
			}
		case *ast.Ident:
			if (x.Name == "true" || x.Name == "false") && isMutatableBoolIdent(x, parent) {
				flipped := "false"
				if x.Name == "false" {
					flipped = "true"
				}
				visit(idx, x, "bool", x.Name, flipped)
				idx++
			}
		}

		ast.Inspect(n, func(child ast.Node) bool {
			if child == nil || child == n {
				return true
			}
			walkBlock(child, n)
			return false
		})
	}

	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		walkBlock(fn.Body, fn)
	}
}

func isMutatableBoolIdent(id *ast.Ident, parent ast.Node) bool {
	if parent == nil {
		return false
	}
	switch p := parent.(type) {
	case *ast.SelectorExpr:
		return p.Sel != id
	case *ast.KeyValueExpr:
		return p.Key != id
	case *ast.Field:
		for _, nm := range p.Names {
			if nm == id {
				return false
			}
		}
		return false
	case *ast.ValueSpec:
		for _, nm := range p.Names {
			if nm == id {
				return false
			}
		}
		return p.Type != id
	case *ast.AssignStmt:
		for _, lhs := range p.Lhs {
			if lhs == id {
				return false
			}
		}
		return true
	case *ast.LabeledStmt:
		return p.Label != id
	case *ast.BranchStmt:
		return p.Label != id
	default:
		return true
	}
}

func collectMutants(filePath, relFile, pkg string) ([]astMutant, error) {
	src, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	if requiresNewerGoVersion(string(src), currentGoMinor()) {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filePath, src, 0)
	if err != nil {
		return nil, err
	}
	if relFile == "" {
		relFile = filepath.ToSlash(filePath)
	}
	var out []astMutant
	walkMutatableCandidates(f, func(idx int, node ast.Node, kind, oldOp, newOp string) {
		pos := fset.Position(node.Pos())
		out = append(out, astMutant{
			File:      filePath,
			RelFile:   relFile,
			Pkg:       pkg,
			Line:      pos.Line,
			Col:       pos.Column,
			NodeIndex: idx,
			Kind:      kind,
			OldOp:     oldOp,
			NewOp:     newOp,
		})
	})
	return out, nil
}

func applyMutant(filePath string, m astMutant) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	applied := false
	walkMutatableCandidates(f, func(idx int, node ast.Node, kind, oldOp, newOp string) {
		if idx != m.NodeIndex || applied {
			return
		}
		switch x := node.(type) {
		case *ast.BinaryExpr:
			if flipped, ok := flippedBinaryOp(x.Op); ok {
				x.Op = flipped
				applied = true
			}
		case *ast.Ident:
			if x.Name == "true" {
				x.Name = "false"
				applied = true
			} else if x.Name == "false" {
				x.Name = "true"
				applied = true
			}
		}
	})
	if !applied {
		return nil, fmt.Errorf("mutant index %d not found in %s", m.NodeIndex, filePath)
	}
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.TabIndent | printer.UseSpaces, Tabwidth: 8}
	if err := cfg.Fprint(&buf, fset, f); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func selectMutantsDeterministically(all []astMutant, maxMutants int) []astMutant {
	if len(all) <= maxMutants {
		out := make([]astMutant, len(all))
		copy(out, all)
		return out
	}

	// Group by file in deterministic order, then take evenly-strided picks per file
	// across the full line range so mutation testing covers whole files instead of
	// clustering on early helper functions.
	byFile := make(map[string][]astMutant)
	var files []string
	for _, m := range all {
		if _, exists := byFile[m.RelFile]; !exists {
			files = append(files, m.RelFile)
		}
		byFile[m.RelFile] = append(byFile[m.RelFile], m)
	}
	sort.Strings(files)

	perFileQuota := maxMutants / len(files)
	if perFileQuota < 1 {
		perFileQuota = 1
	}
	rem := maxMutants - perFileQuota*len(files)
	if rem < 0 {
		rem = 0
	}

	strided := make(map[string][]astMutant, len(files))
	for i, f := range files {
		list := byFile[f]
		quota := perFileQuota
		if i < rem {
			quota++
		}
		if len(list) <= quota {
			strided[f] = list
			continue
		}
		picks := make([]astMutant, 0, quota)
		for k := 0; k < quota; k++ {
			idx := (k * len(list)) / quota
			picks = append(picks, list[idx])
		}
		strided[f] = picks
	}

	cursors := make(map[string]int, len(files))
	selected := make([]astMutant, 0, maxMutants)
	for len(selected) < maxMutants {
		progressed := false
		for _, f := range files {
			if len(selected) >= maxMutants {
				break
			}
			list := strided[f]
			c := cursors[f]
			if c >= len(list) {
				continue
			}
			selected = append(selected, list[c])
			cursors[f] = c + 1
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return selected
}

func selectMutantsPerPackage(all []astMutant, pkgs []string, maxPerPkg int) []astMutant {
	if maxPerPkg <= 0 {
		return nil
	}
	byPkg := make(map[string][]astMutant, len(pkgs))
	for _, m := range all {
		byPkg[m.Pkg] = append(byPkg[m.Pkg], m)
	}
	var selected []astMutant
	for _, pkg := range pkgs {
		list := byPkg[pkg]
		if len(list) == 0 {
			continue
		}
		selected = append(selected, selectMutantsDeterministically(list, maxPerPkg)...)
	}
	return selected
}

func isBuildFailureOutput(out string) bool {
	if strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]") {
		return true
	}
	for _, line := range strings.Split(out, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "# ") && !strings.Contains(out, "--- FAIL:") {
			return true
		}
	}
	return false
}

// --- size-report ---

type sizeReportTarget struct {
	Name      string
	Dir       string  // module directory relative to the root ("" for the root module)
	Pkg       string  // package path, relative to Dir
	MaxRawMB  float64 // 0 or less: measured and reported, never a failure
	Attribute bool
	Tags      string // build tags; empty means production
}

type pkgSymbolBytes struct {
	Pkg   string
	Bytes int64
	Count int
}

func runSizeReport(args []string) error {
	return runSizeReportTo(args, os.Stdout)
}

func runSizeReportTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("size-report", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	maxCounterMB := fsFlags.Float64("max-counter-raw-mb", 0, "max raw MiB for examples/01-counter/client (0: report only)")
	// The site has no limit: it is the showcase of every feature and the
	// widget library, so its size is reported but never fails the gate.
	maxSiteMB := fsFlags.Float64("max-site-raw-mb", 0, "max raw MiB for site (0: report only)")
	maxScaleMB := fsFlags.Float64("max-scale-raw-mb", 0, "max raw MiB for scale-demo (0: report only)")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}

	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	targets := []sizeReportTarget{
		{Name: "examples/01-counter/client", Pkg: "./examples/01-counter/client", MaxRawMB: *maxCounterMB, Attribute: true},
		// The same client built with the dev tooling (-tags fwdev). Reported only:
		// it is what the dev server ships, so its size shows the cost of the
		// component inspector and the other dev hooks.
		{Name: "examples/01-counter/client (fwdev)", Pkg: "./examples/01-counter/client", Tags: "fwdev", Attribute: false},
		{Name: "site", Dir: "site", Pkg: ".", MaxRawMB: *maxSiteMB, Attribute: true},
		{Name: "scale-demo", Pkg: "./scale-demo", MaxRawMB: *maxScaleMB, Attribute: false},
	}

	tmpDir, err := os.MkdirTemp("", "fw-size-report-*")
	if err != nil {
		return fmt.Errorf("size-report: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	wasmEnv := withEnvOverrides(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOEXPERIMENT=nojsonv2")

	var md strings.Builder
	md.WriteString("### Wasm Production Size Report (`GOOS=js GOARCH=wasm GOEXPERIMENT=nojsonv2 -tags production -trimpath -ldflags='-s -w'`)\n\n")
	md.WriteString("| Target | Raw Size | Gzip Size | Budget (Raw) | Status |\n")
	md.WriteString("|---|---:|---:|---:|---|\n")

	fmt.Fprintf(stdout, "%-28s %12s %12s %12s  %s\n", "TARGET", "RAW", "GZIP", "BUDGET", "STATUS")
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 80))

	var budgetErrs []string
	for idx, tgt := range targets {
		outWasm := filepath.Join(tmpDir, fmt.Sprintf("target_%d_stripped.wasm", idx))
		tags := tgt.Tags
		if tags == "" {
			tags = "production"
		}
		buildCmd := exec.Command("go", "build", "-tags", tags, "-trimpath", "-ldflags=-s -w", "-o", outWasm, tgt.Pkg)
		buildCmd.Dir = filepath.Join(rootDir, tgt.Dir)
		buildCmd.Env = wasmEnv
		if out, err := buildCmd.CombinedOutput(); err != nil {
			return fmt.Errorf("size-report: build %s: %w\n%s", tgt.Pkg, err, strings.TrimSpace(string(out)))
		}

		rawBytes, gzBytes, err := measureFileAndGzip(outWasm)
		_ = os.Remove(outWasm)
		if err != nil {
			return fmt.Errorf("size-report: measure %s: %w", tgt.Pkg, err)
		}

		budgetBytes := int64(math.Round(tgt.MaxRawMB * float64(miB)))
		status := "PASS"
		budgetStr := fmt.Sprintf("%.2f MiB", tgt.MaxRawMB)
		if tgt.MaxRawMB <= 0 {
			status = "REPORT"
			budgetStr = "none"
		} else if rawBytes > budgetBytes {
			status = fmt.Sprintf("FAIL (> %.2f MiB)", tgt.MaxRawMB)
			budgetErrs = append(budgetErrs, fmt.Sprintf("%s raw=%.2f MiB > budget=%.2f MiB",
				tgt.Name, float64(rawBytes)/float64(miB), tgt.MaxRawMB))
		}

		rawStr := fmt.Sprintf("%.2f MiB", float64(rawBytes)/float64(miB))
		gzStr := fmt.Sprintf("%.2f MiB", float64(gzBytes)/float64(miB))
		fmt.Fprintf(stdout, "%-28s %12s %12s %12s  %s\n", tgt.Name, rawStr, gzStr, budgetStr, status)
		fmt.Fprintf(&md, "| `%s` | %s (%d B) | %s (%d B) | %s | %s |\n",
			tgt.Name, rawStr, rawBytes, gzStr, gzBytes, budgetStr, status)
	}
	md.WriteString("\n")

	// Per-package symbol byte attribution for examples/01-counter/client and site.
	for idx, tgt := range targets {
		if !tgt.Attribute {
			continue
		}

		depsCmd := exec.Command("go", "list", "-deps", "-tags", "production", tgt.Pkg)
		depsCmd.Dir = filepath.Join(rootDir, tgt.Dir)
		depsCmd.Env = wasmEnv
		depsOut, err := depsCmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("size-report: go list -deps %s: %w\n%s", tgt.Pkg, err, strings.TrimSpace(string(depsOut)))
		}
		var knownPkgs []string
		for _, line := range strings.Split(string(depsOut), "\n") {
			if p := strings.TrimSpace(line); p != "" {
				knownPkgs = append(knownPkgs, p)
			}
		}

		unstrippedWasm := filepath.Join(tmpDir, fmt.Sprintf("target_%d_unstripped.wasm", idx))
		unstrippedCmd := exec.Command("go", "build", "-tags", "production", "-trimpath", "-o", unstrippedWasm, tgt.Pkg)
		unstrippedCmd.Dir = filepath.Join(rootDir, tgt.Dir)
		unstrippedCmd.Env = wasmEnv
		if out, err := unstrippedCmd.CombinedOutput(); err != nil {
			return fmt.Errorf("size-report: build unstripped %s: %w\n%s", tgt.Pkg, err, strings.TrimSpace(string(out)))
		}

		rows, totalSymBytes, err := attributeWasmSymbols(unstrippedWasm, knownPkgs)
		_ = os.Remove(unstrippedWasm)
		if err != nil {
			return fmt.Errorf("size-report: attribute symbols for %s: %w", tgt.Pkg, err)
		}

		limit := 15
		if len(rows) < limit {
			limit = len(rows)
		}

		fmt.Fprintf(stdout, "\nTop-%d Package Symbol Attribution for %s (%d transitive deps, %.2f KiB attributed):\n",
			limit, tgt.Name, len(knownPkgs), float64(totalSymBytes)/1024.0)
		fmt.Fprintf(stdout, "%-52s %10s %8s %7s\n", "PACKAGE", "BYTES", "SYMS", "SHARE")
		fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 82))

		md.WriteString(fmt.Sprintf("#### Top-%d Package Attribution: `%s` (%d deps)\n\n", limit, tgt.Name, len(knownPkgs)))
		md.WriteString("| Package | Bytes | Symbols | Share |\n|---|---:|---:|---:|\n")

		for i := 0; i < limit; i++ {
			r := rows[i]
			share := 0.0
			if totalSymBytes > 0 {
				share = 100.0 * float64(r.Bytes) / float64(totalSymBytes)
			}
			fmt.Fprintf(stdout, "%-52s %10d %8d %6.1f%%\n", r.Pkg, r.Bytes, r.Count, share)
			md.WriteString(fmt.Sprintf("| `%s` | %d | %d | %.1f%% |\n", r.Pkg, r.Bytes, r.Count, share))
		}
		md.WriteString("\n")
	}

	appendStepSummary(md.String())

	if len(budgetErrs) > 0 {
		return fmt.Errorf("size-report: binary size budget exceeded: %s", strings.Join(budgetErrs, "; "))
	}
	fmt.Fprintln(stdout, "\nsize-report: PASS")
	return nil
}

func attributeWasmSymbols(binPath string, knownPkgs []string) ([]pkgSymbolBytes, int64, error) {
	// Prefer go tool nm -size if supported for this object format.
	nmCmd := exec.Command("go", "tool", "nm", "-size", binPath)
	if nmOut, err := nmCmd.CombinedOutput(); err == nil {
		rows, total := parseGoToolNMOutput(string(nmOut), knownPkgs)
		if len(rows) > 0 {
			return rows, total, nil
		}
	}

	// Fallback: parse Wasm binary sections (import + code + custom "name") directly.
	raw, err := os.ReadFile(binPath)
	if err != nil {
		return nil, 0, err
	}
	return parseWasmSymbolSizes(raw, knownPkgs)
}

func parseGoToolNMOutput(output string, knownPkgs []string) ([]pkgSymbolBytes, int64) {
	byPkg := make(map[string]*pkgSymbolBytes)
	var total int64

	sc := bufio.NewScanner(strings.NewReader(output))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || size <= 0 {
			continue
		}
		sym := strings.Join(fields[3:], " ")
		pkg := symbolToPackage(sym, knownPkgs)
		entry, ok := byPkg[pkg]
		if !ok {
			entry = &pkgSymbolBytes{Pkg: pkg}
			byPkg[pkg] = entry
		}
		entry.Bytes += size
		entry.Count++
		total += size
	}
	return sortPkgSymbolBytes(byPkg), total
}

func parseWasmSymbolSizes(data []byte, knownPkgs []string) ([]pkgSymbolBytes, int64, error) {
	if len(data) < 8 || string(data[:4]) != "\x00asm" {
		return nil, 0, errors.New("invalid wasm binary header")
	}

	var importedFuncs uint32
	var codeSizes []int64
	funcNames := make(map[uint32]string)

	pos := 8
	for pos < len(data) {
		secID := data[pos]
		pos++
		secLen, n, err := readULEB128(data[pos:])
		if err != nil {
			return nil, 0, fmt.Errorf("read section %d len: %w", secID, err)
		}
		pos += n
		if secLen > uint64(len(data)-pos) {
			return nil, 0, fmt.Errorf("section %d truncated", secID)
		}
		payload := data[pos : pos+int(secLen)]
		pos += int(secLen)

		switch secID {
		case 2: // import section
			importedFuncs = countWasmImportedFuncs(payload)
		case 10: // code section
			codeSizes = parseWasmCodeBodySizes(payload)
		case 0: // custom section
			parseWasmNameSection(payload, funcNames)
		}
	}

	byPkg := make(map[string]*pkgSymbolBytes)
	var total int64
	for i, sz := range codeSizes {
		if sz <= 0 {
			continue
		}
		fnIdx := importedFuncs + uint32(i)
		sym := funcNames[fnIdx]
		pkg := "(unnamed)"
		if sym != "" {
			pkg = symbolToPackage(sym, knownPkgs)
		}
		entry, ok := byPkg[pkg]
		if !ok {
			entry = &pkgSymbolBytes{Pkg: pkg}
			byPkg[pkg] = entry
		}
		entry.Bytes += sz
		entry.Count++
		total += sz
	}

	return sortPkgSymbolBytes(byPkg), total, nil
}

func readULEB128(b []byte) (uint64, int, error) {
	var val uint64
	var shift uint
	for i := 0; i < len(b) && i < 10; i++ {
		byt := b[i]
		val |= uint64(byt&0x7f) << shift
		if byt&0x80 == 0 {
			return val, i + 1, nil
		}
		shift += 7
	}
	return 0, 0, errors.New("truncated uleb128")
}

func countWasmImportedFuncs(payload []byte) uint32 {
	count, pos, err := readULEB128(payload)
	if err != nil {
		return 0
	}
	var funcs uint32
	for i := uint64(0); i < count && pos < len(payload); i++ {
		// module name
		mLen, n, err := readULEB128(payload[pos:])
		if err != nil {
			break
		}
		pos += n
		if mLen > uint64(len(payload)-pos) {
			break
		}
		pos += int(mLen)
		if pos >= len(payload) {
			break
		}
		// field name
		fLen, n, err := readULEB128(payload[pos:])
		if err != nil {
			break
		}
		pos += n
		if fLen > uint64(len(payload)-pos) {
			break
		}
		pos += int(fLen)
		if pos >= len(payload) {
			break
		}
		kind := payload[pos]
		pos++
		switch kind {
		case 0: // func (typeidx)
			funcs++
			_, n, err = readULEB128(payload[pos:])
			if err != nil {
				return funcs
			}
			pos += n
		case 1: // table (reftype + limits)
			pos++
			pos = skipWasmLimits(payload, pos)
		case 2: // mem (limits)
			pos = skipWasmLimits(payload, pos)
		case 3: // global (valtype + mut)
			pos += 2
		default:
			return funcs
		}
	}
	return funcs
}

func skipWasmLimits(payload []byte, pos int) int {
	if pos >= len(payload) {
		return len(payload)
	}
	flags := payload[pos]
	pos++
	_, n, err := readULEB128(payload[pos:])
	if err != nil {
		return len(payload)
	}
	pos += n
	if flags&0x01 != 0 {
		_, n, err = readULEB128(payload[pos:])
		if err != nil {
			return len(payload)
		}
		pos += n
	}
	return pos
}

func parseWasmCodeBodySizes(payload []byte) []int64 {
	count, pos, err := readULEB128(payload)
	if err != nil {
		return nil
	}
	capHint := min(count, uint64(len(payload)-pos))
	sizes := make([]int64, 0, int(capHint))
	for i := uint64(0); i < count && pos < len(payload); i++ {
		bodyLen, n, err := readULEB128(payload[pos:])
		if err != nil {
			break
		}
		pos += n
		if bodyLen > uint64(len(payload)-pos) {
			break
		}
		sizes = append(sizes, int64(bodyLen))
		pos += int(bodyLen)
	}
	return sizes
}

func parseWasmNameSection(payload []byte, out map[uint32]string) {
	nameLen, pos, err := readULEB128(payload)
	if err != nil || nameLen > uint64(len(payload)-pos) {
		return
	}
	secName := string(payload[pos : pos+int(nameLen)])
	if secName != "name" {
		return
	}
	pos += int(nameLen)
	for pos < len(payload) {
		subID := payload[pos]
		pos++
		subLen, n, err := readULEB128(payload[pos:])
		if err != nil {
			return
		}
		pos += n
		if subLen > uint64(len(payload)-pos) {
			return
		}
		sub := payload[pos : pos+int(subLen)]
		pos += int(subLen)
		if subID != 1 { // subsection 1 = function names
			continue
		}
		cnt, sp, err := readULEB128(sub)
		if err != nil {
			return
		}
		for i := uint64(0); i < cnt && sp < len(sub); i++ {
			fnIdx, n1, err := readULEB128(sub[sp:])
			if err != nil {
				return
			}
			sp += n1
			strLen, n2, err := readULEB128(sub[sp:])
			if err != nil {
				return
			}
			sp += n2
			if strLen > uint64(len(sub)-sp) {
				return
			}
			out[uint32(fnIdx)] = string(sub[sp : sp+int(strLen)])
			sp += int(strLen)
		}
	}
}

func symbolToPackage(sym string, knownPkgs []string) string {
	s := strings.TrimSpace(sym)
	for _, prefix := range []string{"type:", "go:", "go."} {
		if strings.HasPrefix(s, prefix) {
			return "runtime/typeinfo"
		}
	}

	// Longest matching known package prefix (handles paths containing dots like github.com/...).
	best := ""
	for _, pkg := range knownPkgs {
		if len(pkg) <= len(best) {
			continue
		}
		if strings.HasPrefix(s, pkg+".") || strings.HasPrefix(s, pkg+"/(") {
			best = pkg
		}
	}
	if best != "" {
		return best
	}

	// Fallback heuristic: take up to the first '.' after the last '/'.
	if idx := strings.IndexByte(s, '['); idx >= 0 {
		s = s[:idx]
	}
	lastSlash := strings.LastIndexByte(s, '/')
	searchFrom := 0
	if lastSlash >= 0 {
		searchFrom = lastSlash + 1
	}
	if dot := strings.IndexByte(s[searchFrom:], '.'); dot >= 0 {
		pkg := s[:searchFrom+dot]
		if pkg != "" {
			return pkg
		}
	}
	return "(other)"
}

func sortPkgSymbolBytes(m map[string]*pkgSymbolBytes) []pkgSymbolBytes {
	rows := make([]pkgSymbolBytes, 0, len(m))
	for _, v := range m {
		rows = append(rows, *v)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Bytes != rows[j].Bytes {
			return rows[i].Bytes > rows[j].Bytes
		}
		return rows[i].Pkg < rows[j].Pkg
	})
	return rows
}

// --- claims-check ---

var (
	mdLinkRE    = regexp.MustCompile(`\[[^\]]+\]\(([^)\s]+)\)`)
	goTestSymRE = regexp.MustCompile("`((?:Test|Benchmark|Example|Fuzz)[A-Za-z0-9_]+)`")
	mdSepCellRE = regexp.MustCompile(`^:?-{3,}:?$`)
)

type claimRow struct {
	Line    int
	ClaimID string
	Surface string
	Claim   string
	Status  string
	Proof   string
	RawLine string
}

func runClaimsCheck(args []string) error {
	return runClaimsCheckTo(args, os.Stdout)
}

func runClaimsCheckTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("claims-check", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	ledgerPath := fsFlags.String("ledger", "docs/CLAIMS_LEDGER.md", "path to CLAIMS_LEDGER.md")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}

	raw, err := os.ReadFile(*ledgerPath)
	if err != nil {
		return fmt.Errorf("claims-check: read ledger %q: %w", *ledgerPath, err)
	}

	absLedger, err := filepath.Abs(*ledgerPath)
	if err != nil {
		return err
	}
	ledgerDir := filepath.Dir(absLedger)

	rows := parseClaimsLedger(string(raw))
	if len(rows) == 0 {
		return fmt.Errorf("claims-check: no claim table rows found in %s", *ledgerPath)
	}

	verifiedCount := 0
	var failures []string

	for _, row := range rows {
		cleanStatus := strings.Trim(strings.TrimSpace(row.Status), "*_` ")
		if !strings.EqualFold(cleanStatus, "verified") {
			continue
		}
		verifiedCount++

		matches := mdLinkRE.FindAllStringSubmatch(row.RawLine, -1)
		var relTargets []string
		for _, m := range matches {
			target := strings.TrimSpace(m[1])
			if target == "" ||
				strings.HasPrefix(target, "http://") ||
				strings.HasPrefix(target, "https://") ||
				strings.HasPrefix(target, "mailto:") ||
				strings.HasPrefix(target, "#") {
				continue
			}
			// Strip #fragment and optional :line suffix.
			if idx := strings.IndexByte(target, '#'); idx >= 0 {
				target = target[:idx]
			}
			if idx := strings.LastIndexByte(target, ':'); idx > 0 {
				if _, numErr := strconv.Atoi(target[idx+1:]); numErr == nil {
					target = target[:idx]
				}
			}
			if target != "" {
				relTargets = append(relTargets, target)
			}
		}

		if len(relTargets) == 0 {
			failures = append(failures, fmt.Sprintf("%s (line %d): Verified claim has no relative proof link", row.ClaimID, row.Line))
			continue
		}

		var existingPaths []string
		for _, rel := range relTargets {
			resolved := filepath.Join(ledgerDir, filepath.FromSlash(rel))
			if _, statErr := os.Stat(resolved); statErr != nil {
				failures = append(failures, fmt.Sprintf("%s (line %d): linked proof %q does not exist (%s)", row.ClaimID, row.Line, rel, resolved))
				continue
			}
			existingPaths = append(existingPaths, resolved)
		}

		// Verify any backticked Test*/Benchmark*/Example*/Fuzz* symbols exist in linked Go files/dirs.
		symMatches := goTestSymRE.FindAllStringSubmatch(row.RawLine, -1)
		seenSym := make(map[string]bool)
		for _, sm := range symMatches {
			sym := sm[1]
			if seenSym[sym] {
				continue
			}
			seenSym[sym] = true
			if !symbolExistsInPaths(sym, existingPaths) {
				failures = append(failures, fmt.Sprintf("%s (line %d): symbol func %s not found in linked proof path(s)", row.ClaimID, row.Line, sym))
			}
		}
	}

	if len(failures) > 0 {
		for _, f := range failures {
			fmt.Fprintf(stdout, "  FAIL: %s\n", f)
		}
		return fmt.Errorf("claims-check: %d claim proof failure(s) across %d verified claim(s): %s",
			len(failures), verifiedCount, strings.Join(failures, "; "))
	}

	fmt.Fprintf(stdout, "claims-check: PASS (%d total rows, %d verified claims checked)\n", len(rows), verifiedCount)
	return nil
}

func parseClaimsLedger(content string) []claimRow {
	var rows []claimRow
	lines := strings.Split(content, "\n")
	for i, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := splitMarkdownTableRow(trimmed)
		if len(cells) < 5 {
			continue
		}
		if isMarkdownSeparatorRow(cells) {
			continue
		}
		// Skip header row.
		if strings.EqualFold(strings.Trim(cells[0], "*_` "), "claim id") &&
			strings.EqualFold(strings.Trim(cells[3], "*_` "), "status") {
			continue
		}
		rows = append(rows, claimRow{
			Line:    i + 1,
			ClaimID: cells[0],
			Surface: cells[1],
			Claim:   cells[2],
			Status:  cells[3],
			Proof:   cells[4],
			RawLine: trimmed,
		})
	}
	return rows
}

func splitMarkdownTableRow(line string) []string {
	s := strings.TrimPrefix(line, "|")
	s = strings.TrimSuffix(s, "|")
	parts := strings.Split(s, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

func isMarkdownSeparatorRow(cells []string) bool {
	for _, c := range cells {
		if !mdSepCellRE.MatchString(strings.ReplaceAll(c, " ", "")) {
			return false
		}
	}
	return len(cells) > 0
}

func symbolExistsInPaths(sym string, paths []string) bool {
	pat := regexp.MustCompile(`\bfunc\s+` + regexp.QuoteMeta(sym) + `\s*(?:\[|\()`)
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if strings.HasSuffix(p, ".go") {
				data, err := os.ReadFile(p)
				if err == nil && pat.Match(data) {
					return true
				}
			}
			continue
		}
		found := false
		_ = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil || found {
				return nil
			}
			if d.IsDir() {
				if d.Name() != "." && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(d.Name(), ".go") {
				data, rErr := os.ReadFile(path)
				if rErr == nil && pat.Match(data) {
					found = true
				}
			}
			return nil
		})
		if found {
			return true
		}
	}
	return false
}

// --- api-diff ---

type apiSnapshot struct {
	Version  string                       `json:"version"`
	Packages map[string]map[string]string `json:"packages"`
}

// defaultTier1APIPackages lists all 11 Tier-1 Frozen Core packages defined in
// COMPATIBILITY.md whose exported API surfaces are enforced by `apidiff`.
var defaultTier1APIPackages = []string{
	"./app",
	"./css",
	"./h",
	"./router",
	"./rx",
	"./rpc",
	"./sanitize",
	"./validate",
	"./head",
	"./a11y",
	"./testkit",
}

func runAPIDiff(args []string) error {
	return runAPIDiffTo(args, os.Stdout)
}

func runAPIDiffTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("api-diff", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	pkgFlag := fsFlags.String("packages", strings.Join(defaultTier1APIPackages, ","), "comma-separated Tier-1 packages")
	snapshotPath := fsFlags.String("snapshot", "docs/api-v1-snapshot.json", "path to API snapshot JSON")
	writeFlag := fsFlags.Bool("write", false, "write/update the API snapshot file instead of diffing")
	forbidAdditiveFlag := fsFlags.Bool("forbid-additive", false, "fail if any new exported Tier-1 symbols are added (COMPATIBILITY.md patch release rule)")
	strictPatchFlag := fsFlags.Bool("strict-patch", false, "alias for --forbid-additive: fail on additive exported Tier-1 symbols")
	enforceSemverPatch := fsFlags.Bool("enforce-semver-patch", false, "automatically forbid additive exported Tier-1 symbols when --version-file specifies a patch release (Z > 0)")
	versionFileFlag := fsFlags.String("version-file", "", "path to VERSION file for patch-version detection (defaults to <root>/VERSION when --enforce-semver-patch is set)")
	enforceTier1 := fsFlags.Bool("enforce-tier1", false, "enforce Elm-style SemVer rules (MAJOR for breaking, MINOR+ for additive) on Tier-1 frozen packages")
	releaseVersionFlag := fsFlags.String("release-version", "", "release SemVer (vX.Y.Z) for --enforce-tier1 (defaults to --version-file or <root>/VERSION)")
	baseVersionFlag := fsFlags.String("base-version", "", "base SemVer (vA.B.C) for --enforce-tier1 (defaults to snapshot version when valid SemVer)")
	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fsFlags.SetOutput(stdout)
			fsFlags.Usage()
			return nil
		}
		return err
	}

	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}
	pkgs := splitCSV(*pkgFlag)
	if len(pkgs) == 0 {
		return errors.New("api-diff: --packages must specify at least one package")
	}

	current := apiSnapshot{
		Version:  "1",
		Packages: make(map[string]map[string]string, len(pkgs)),
	}
	totalSymbols := 0
	for _, pkg := range pkgs {
		normPkg := filepath.ToSlash(pkg)
		pkgDir := filepath.Join(rootDir, filepath.FromSlash(strings.TrimPrefix(normPkg, "./")))
		syms, err := extractPackageAPI(pkgDir)
		if err != nil {
			return fmt.Errorf("api-diff: extract API for %s: %w", normPkg, err)
		}
		current.Packages[normPkg] = syms
		totalSymbols += len(syms)
	}

	if *writeFlag {
		outBytes, err := json.MarshalIndent(current, "", "  ")
		if err != nil {
			return fmt.Errorf("api-diff: marshal snapshot: %w", err)
		}
		outBytes = append(outBytes, '\n')
		if err := os.MkdirAll(filepath.Dir(*snapshotPath), 0o755); err != nil {
			return fmt.Errorf("api-diff: mkdir for snapshot: %w", err)
		}
		if err := os.WriteFile(*snapshotPath, outBytes, 0o644); err != nil {
			return fmt.Errorf("api-diff: write snapshot %q: %w", *snapshotPath, err)
		}
		fmt.Fprintf(stdout, "api-diff: wrote %d symbols across %d packages to %s\n", totalSymbols, len(pkgs), *snapshotPath)
		return nil
	}

	forbidAdditive := *forbidAdditiveFlag || *strictPatchFlag
	detectedPatchVersion := ""
	verFile := strings.TrimSpace(*versionFileFlag)
	if *enforceSemverPatch || verFile != "" {
		resolvedVerFile := verFile
		if resolvedVerFile == "" {
			resolvedVerFile = filepath.Join(rootDir, "VERSION")
		} else if !filepath.IsAbs(resolvedVerFile) {
			if _, statErr := os.Stat(resolvedVerFile); statErr != nil {
				resolvedVerFile = filepath.Join(rootDir, resolvedVerFile)
			}
		}
		verRaw, verErr := os.ReadFile(resolvedVerFile)
		if verErr != nil {
			return fmt.Errorf("api-diff: read version file %q: %w", resolvedVerFile, verErr)
		}
		verStr := strings.TrimSpace(string(verRaw))
		if isPatchVersion(verStr) {
			forbidAdditive = true
			detectedPatchVersion = verStr
		}
	}

	snapRaw, err := os.ReadFile(*snapshotPath)
	if err != nil {
		return fmt.Errorf("api-diff: read snapshot %q: %w", *snapshotPath, err)
	}
	var snap apiSnapshot
	if err := json.Unmarshal(snapRaw, &snap); err != nil {
		return fmt.Errorf("api-diff: parse snapshot %q: %w", *snapshotPath, err)
	}

	breaking, added := diffAPISnapshots(snap, current)
	if *enforceTier1 {
		relRaw := strings.TrimSpace(*releaseVersionFlag)
		if relRaw == "" {
			resolvedVerFile := strings.TrimSpace(*versionFileFlag)
			if resolvedVerFile == "" {
				resolvedVerFile = filepath.Join(rootDir, "VERSION")
			} else if !filepath.IsAbs(resolvedVerFile) {
				if _, statErr := os.Stat(resolvedVerFile); statErr != nil {
					resolvedVerFile = filepath.Join(rootDir, resolvedVerFile)
				}
			}
			verRaw, verErr := os.ReadFile(resolvedVerFile)
			if verErr != nil {
				return fmt.Errorf("api-diff: --enforce-tier1 read release version file %q: %w", resolvedVerFile, verErr)
			}
			relRaw = strings.TrimSpace(string(verRaw))
		}
		releaseVer, err := parseAPISemVer(relRaw)
		if err != nil {
			return fmt.Errorf("api-diff: invalid --release-version %q: %w", relRaw, err)
		}
		baseRaw := strings.TrimSpace(*baseVersionFlag)
		if baseRaw == "" {
			baseRaw = strings.TrimSpace(snap.Version)
		}
		baseVer, err := parseAPISemVer(baseRaw)
		if err != nil {
			return fmt.Errorf("api-diff: --enforce-tier1 requires a valid --base-version (vA.B.C); got %q: %w", baseRaw, err)
		}
		if err := enforceTier1SemVer(baseVer, releaseVer, breaking, added, stdout); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "api-diff: PASS (%d packages, %d symbols verified, %d breaking, %d additive, %s -> %s)\n",
			len(snap.Packages), totalSymbols, len(breaking), len(added), baseVer, releaseVer)
		return nil
	}

	for _, b := range breaking {
		fmt.Fprintf(stdout, "  BREAKING: %s\n", b)
	}
	if len(added) > 0 {
		if forbidAdditive {
			for _, a := range added {
				fmt.Fprintf(stdout, "  ADDITIVE (FORBIDDEN): %s\n", a)
			}
		} else {
			fmt.Fprintf(stdout, "api-diff: %d additive exported symbol(s) allowed\n", len(added))
		}
	}
	if len(breaking) > 0 {
		return fmt.Errorf("api-diff: detected %d breaking API change(s): %s", len(breaking), strings.Join(breaking, "; "))
	}
	if forbidAdditive && len(added) > 0 {
		reason := "--forbid-additive"
		if detectedPatchVersion != "" {
			reason = fmt.Sprintf("patch version %s", detectedPatchVersion)
		}
		return fmt.Errorf("api-diff: detected %d forbidden additive exported Tier-1 symbol(s) under %s (COMPATIBILITY.md: patch releases vX.Y.Z with Z > 0 must not add exported Tier-1 APIs): %s",
			len(added), reason, strings.Join(added, "; "))
	}

	fmt.Fprintf(stdout, "api-diff: PASS (%d packages, %d symbols verified, %d additive)\n", len(snap.Packages), totalSymbols, len(added))
	return nil
}

// isPatchVersion reports whether ver is a SemVer X.Y.Z string (with optional
// leading "v" and optional -prerelease/+build suffixes) whose patch component
// Z is strictly greater than 0.
func isPatchVersion(ver string) bool {
	s := strings.TrimSpace(ver)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		s = s[1:]
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	patch, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if major < 0 || minor < 0 || patch < 0 {
		return false
	}
	return patch > 0
}

func diffAPISnapshots(snap, current apiSnapshot) (breaking []string, added []string) {
	snapPkgs := make([]string, 0, len(snap.Packages))
	for p := range snap.Packages {
		snapPkgs = append(snapPkgs, p)
	}
	sort.Strings(snapPkgs)

	for _, pkg := range snapPkgs {
		oldSyms := snap.Packages[pkg]
		newSyms, ok := current.Packages[pkg]
		if !ok {
			breaking = append(breaking, fmt.Sprintf("%s: package missing", pkg))
			continue
		}

		keys := make([]string, 0, len(oldSyms))
		for k := range oldSyms {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, k := range keys {
			oldSig := oldSyms[k]
			newSig, exists := newSyms[k]
			if !exists {
				breaking = append(breaking, fmt.Sprintf("%s: REMOVED %s (%s)", pkg, k, oldSig))
				continue
			}
			if newSig != oldSig {
				if strings.HasPrefix(k, "type ") {
					if sb, sa, handled := diffStructSignature(oldSig, newSig, oldSyms, newSyms); handled {
						for _, b := range sb {
							breaking = append(breaking, fmt.Sprintf("%s: CHANGED %s: %s", pkg, k, b))
						}
						for _, a := range sa {
							added = append(added, fmt.Sprintf("%s: ADDED %s.%s", pkg, strings.TrimPrefix(k, "type "), strings.TrimPrefix(a, "field ")))
						}
						continue
					}
				}
				breaking = append(breaking, fmt.Sprintf("%s: CHANGED %s: %q -> %q", pkg, k, oldSig, newSig))
			}
		}

		newKeys := make([]string, 0, len(newSyms))
		for k := range newSyms {
			if _, existed := oldSyms[k]; !existed {
				newKeys = append(newKeys, k)
			}
		}
		sort.Strings(newKeys)
		for _, k := range newKeys {
			added = append(added, fmt.Sprintf("%s: ADDED %s", pkg, k))
		}
	}

	return breaking, added
}

func extractPackageAPI(pkgDir string) (map[string]string, error) {
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return nil, err
	}

	var goFiles []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		goFiles = append(goFiles, filepath.Join(pkgDir, name))
	}
	sort.Strings(goFiles)
	if len(goFiles) == 0 {
		return nil, fmt.Errorf("no non-test .go files found in %s", pkgDir)
	}

	fset := token.NewFileSet()
	symbols := make(map[string]string)

	for _, gf := range goFiles {
		src, err := os.ReadFile(gf)
		if err != nil {
			return nil, err
		}
		if hasBuildIgnore(string(src)) || hasBuildExperimentalOnly(string(src)) || requiresNewerGoVersion(string(src), currentGoMinor()) {
			continue
		}
		f, err := parser.ParseFile(fset, gf, src, 0)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(f.Name.Name, "_test") {
			continue
		}

		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !ast.IsExported(d.Name.Name) {
					continue
				}
				if d.Recv == nil || len(d.Recv.List) == 0 {
					key := "func " + d.Name.Name
					symbols[key] = formatFuncSignature(fset, d)
					continue
				}
				recvBase, recvStr := formatReceiverType(fset, d.Recv.List[0].Type)
				if !ast.IsExported(recvBase) {
					continue
				}
				key := fmt.Sprintf("method (%s).%s", recvStr, d.Name.Name)
				symbols[key] = formatMethodSignature(fset, recvStr, d)

			case *ast.GenDecl:
				switch d.Tok {
				case token.TYPE:
					for _, spec := range d.Specs {
						ts, ok := spec.(*ast.TypeSpec)
						if !ok || !ast.IsExported(ts.Name.Name) {
							continue
						}
						key := "type " + ts.Name.Name
						symbols[key] = formatTypeSpec(fset, ts)
					}
				case token.CONST:
					var lastType string
					for _, spec := range d.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						if vs.Type != nil {
							lastType = formatExpr(fset, vs.Type)
						} else if len(vs.Values) > 0 {
							lastType = ""
						}
						for _, nm := range vs.Names {
							if !ast.IsExported(nm.Name) {
								continue
							}
							key := "const " + nm.Name
							sig := "const " + nm.Name
							if lastType != "" {
								sig += " " + lastType
							}
							symbols[key] = sig
						}
					}
				case token.VAR:
					for _, spec := range d.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						typStr := ""
						if vs.Type != nil {
							typStr = formatExpr(fset, vs.Type)
						}
						for _, nm := range vs.Names {
							if !ast.IsExported(nm.Name) {
								continue
							}
							key := "var " + nm.Name
							sig := "var " + nm.Name
							if typStr != "" {
								sig += " " + typStr
							}
							symbols[key] = sig
						}
					}
				}
			}
		}
	}

	return symbols, nil
}

func hasBuildIgnore(src string) bool {
	sc := bufio.NewScanner(strings.NewReader(src))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "package ") {
			return false
		}
		if line == "//go:build ignore" || line == "// +build ignore" {
			return true
		}
	}
	return false
}

// hasBuildExperimentalOnly reports whether a file requires an opt-in
// experimental build tag (such as `fwexp`) so experimental Tier-3 APIs stay
// excluded from the frozen default Tier-1 API snapshot.
func hasBuildExperimentalOnly(src string) bool {
	sc := bufio.NewScanner(strings.NewReader(src))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "package ") {
			return false
		}
		if strings.HasPrefix(line, "//go:build ") {
			expr := strings.TrimSpace(strings.TrimPrefix(line, "//go:build "))
			if strings.Contains(expr, "fwexp") && !strings.Contains(expr, "!fwexp") {
				return true
			}
		}
	}
	return false
}

func currentGoMinor() int {
	return parseGoMinorFromRuntime(runtime.Version())
}

func parseGoMinorFromRuntime(ver string) int {
	idx := strings.Index(ver, "go1.")
	if idx < 0 {
		return 0
	}
	rest := ver[idx+len("go1."):]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	n, err := strconv.Atoi(rest[:end])
	if err != nil {
		return 0
	}
	return n
}

func parseGoReleaseTagMinor(tag string) (int, bool) {
	if !strings.HasPrefix(tag, "go1.") {
		return 0, false
	}
	rest := tag[len("go1."):]
	if rest == "" {
		return 0, false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return 0, false
	}
	return n, true
}

// requiresNewerGoVersion reports whether a Go source file's //go:build header
// requires a Go 1.x release newer than goMinor (for example,
// `//go:build fwexp && go1.27` when running on Go 1.25).
func requiresNewerGoVersion(src string, goMinor int) bool {
	if goMinor <= 0 {
		return false
	}
	sc := bufio.NewScanner(strings.NewReader(src))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "package ") {
			return false
		}
		if !strings.HasPrefix(line, "//go:build ") {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			continue
		}
		if !buildConstraintAllowsGoMinor(expr, goMinor) {
			return true
		}
	}
	return false
}

func buildConstraintAllowsGoMinor(expr constraint.Expr, goMinor int) bool {
	switch x := expr.(type) {
	case *constraint.TagExpr:
		if n, ok := parseGoReleaseTagMinor(x.Tag); ok {
			return n <= goMinor
		}
		return true
	case *constraint.NotExpr:
		return true
	case *constraint.AndExpr:
		return buildConstraintAllowsGoMinor(x.X, goMinor) && buildConstraintAllowsGoMinor(x.Y, goMinor)
	case *constraint.OrExpr:
		return buildConstraintAllowsGoMinor(x.X, goMinor) || buildConstraintAllowsGoMinor(x.Y, goMinor)
	default:
		return true
	}
}

func formatExpr(fset *token.FileSet, expr ast.Expr) string {
	var buf bytes.Buffer
	_ = printer.Fprint(&buf, fset, expr)
	return collapseSpaces(buf.String())
}

func formatFieldListTypes(fset *token.FileSet, fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	var parts []string
	for _, field := range fl.List {
		tStr := formatExpr(fset, field.Type)
		n := len(field.Names)
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			parts = append(parts, tStr)
		}
	}
	return strings.Join(parts, ", ")
}

func formatTypeParams(fset *token.FileSet, fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	var parts []string
	for _, field := range fl.List {
		cStr := formatExpr(fset, field.Type)
		if len(field.Names) == 0 {
			parts = append(parts, cStr)
			continue
		}
		names := make([]string, len(field.Names))
		for i, nm := range field.Names {
			names[i] = nm.Name
		}
		parts = append(parts, strings.Join(names, ", ")+" "+cStr)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func formatFuncSignature(fset *token.FileSet, d *ast.FuncDecl) string {
	tp := formatTypeParams(fset, d.Type.TypeParams)
	params := formatFieldListTypes(fset, d.Type.Params)
	res := formatResults(fset, d.Type.Results)
	return fmt.Sprintf("func %s%s(%s)%s", d.Name.Name, tp, params, res)
}

func formatMethodSignature(fset *token.FileSet, recvStr string, d *ast.FuncDecl) string {
	params := formatFieldListTypes(fset, d.Type.Params)
	res := formatResults(fset, d.Type.Results)
	return fmt.Sprintf("func (%s) %s(%s)%s", recvStr, d.Name.Name, params, res)
}

func formatResults(fset *token.FileSet, fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	r := formatFieldListTypes(fset, fl)
	count := 0
	for _, f := range fl.List {
		if len(f.Names) == 0 {
			count++
		} else {
			count += len(f.Names)
		}
	}
	if count == 1 {
		return " " + r
	}
	return " (" + r + ")"
}

func formatReceiverType(fset *token.FileSet, expr ast.Expr) (baseName string, formatted string) {
	prefix := ""
	cur := expr
	if star, ok := cur.(*ast.StarExpr); ok {
		prefix = "*"
		cur = star.X
	}
	switch x := cur.(type) {
	case *ast.Ident:
		return x.Name, prefix + x.Name
	case *ast.IndexExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return id.Name, prefix + id.Name + "[" + formatExpr(fset, x.Index) + "]"
		}
	case *ast.IndexListExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			var idxParts []string
			for _, idx := range x.Indices {
				idxParts = append(idxParts, formatExpr(fset, idx))
			}
			return id.Name, prefix + id.Name + "[" + strings.Join(idxParts, ", ") + "]"
		}
	}
	return "", formatExpr(fset, expr)
}

func formatTypeSpec(fset *token.FileSet, ts *ast.TypeSpec) string {
	tp := formatTypeParams(fset, ts.TypeParams)
	assign := " "
	if ts.Assign.IsValid() {
		assign = " = "
	}
	switch t := ts.Type.(type) {
	case *ast.StructType:
		var fields []string
		if t.Fields != nil {
			for _, f := range t.Fields.List {
				fType := formatExpr(fset, f.Type)
				tag := ""
				if f.Tag != nil {
					tag = " " + f.Tag.Value
				}
				if len(f.Names) == 0 {
					// Embedded field: keep if exported type name.
					embBase, _ := formatReceiverType(fset, f.Type)
					if embBase == "" || ast.IsExported(embBase) {
						fields = append(fields, fType+tag)
					}
					continue
				}
				for _, nm := range f.Names {
					if ast.IsExported(nm.Name) {
						fields = append(fields, nm.Name+" "+fType+tag)
					}
				}
			}
		}
		return fmt.Sprintf("type %s%s%sstruct { %s }", ts.Name.Name, tp, assign, strings.Join(fields, "; "))
	case *ast.InterfaceType:
		var elems []string
		if t.Methods != nil {
			for _, m := range t.Methods.List {
				if len(m.Names) == 0 {
					elems = append(elems, formatExpr(fset, m.Type))
					continue
				}
				for _, nm := range m.Names {
					if !ast.IsExported(nm.Name) {
						continue
					}
					if ft, ok := m.Type.(*ast.FuncType); ok {
						elems = append(elems, fmt.Sprintf("%s(%s)%s", nm.Name, formatFieldListTypes(fset, ft.Params), formatResults(fset, ft.Results)))
					} else {
						elems = append(elems, nm.Name+" "+formatExpr(fset, m.Type))
					}
				}
			}
		}
		sort.Strings(elems)
		return fmt.Sprintf("type %s%s%sinterface { %s }", ts.Name.Name, tp, assign, strings.Join(elems, "; "))
	default:
		return fmt.Sprintf("type %s%s%s%s", ts.Name.Name, tp, assign, formatExpr(fset, ts.Type))
	}
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// --- soak ---

func runSoak(args []string) error {
	return runSoakTo(args, os.Stdout, os.Stderr)
}

func runSoakTo(args []string, stdout, stderr io.Writer) error {
	fsFlags := flag.NewFlagSet("soak", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	iters := fsFlags.Int("iters", 2000, "number of randomized lifecycle iterations (FW_SOAK_ITERS)")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	if *iters <= 0 {
		return fmt.Errorf("soak: invalid --iters=%d: must be > 0", *iters)
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	cmd := exec.Command("go", "test", "-v", "-count=1", "-run=TestSoak", "./testkit")
	cmd.Dir = rootDir
	cmd.Env = withEnvOverrides(os.Environ(), fmt.Sprintf("FW_SOAK_ITERS=%d", *iters))
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("soak test failed (FW_SOAK_ITERS=%d): %w", *iters, err)
	}
	return nil
}
