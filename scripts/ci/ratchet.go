//go:build !js || !wasm

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// coverageModulePrefix is stripped from profile package paths so the baseline
// stays readable and does not depend on the module path.
const coverageModulePrefix = "github.com/monstercameron/GoWebFrameWerks/"

// coverageBaseline maps a module-relative package path to the statement
// coverage percentage recorded when the baseline was last written.
type coverageBaseline map[string]float64

// coverageRatchetResult is the outcome of comparing a profile with a baseline.
type coverageRatchetResult struct {
	// Failures are regressions and floor breaches; any entry fails CI.
	Failures []string
	// Raisable lists packages that now exceed their baseline by more than the
	// tolerance, so the baseline can be tightened.
	Raisable []string
	// New lists packages the baseline does not know yet.
	New []string
	// Missing lists baseline packages absent from the profile.
	Missing []string
}

// relCoveragePkg returns pkg relative to the module root.
func relCoveragePkg(pkg string) string {
	return strings.TrimPrefix(pkg, coverageModulePrefix)
}

// creditCoverage appends to profile the lines of extra whose statement blocks
// profile already has, so a block that either build ran counts as covered
// (parseCoverProfile keeps the highest hit count of a block). Code behind a
// constant such as devhook.Enabled is compiled into the default build but can
// only run under its build tag. Blocks that only extra has are dropped: adding
// them would change what the percentages and their baseline measure.
func creditCoverage(profile, extra string) (string, error) {
	if _, _, err := parseCoverProfile(extra); err != nil {
		return "", err
	}
	known := make(map[string]bool)
	for line := range strings.Lines(profile) {
		if f := strings.Fields(line); len(f) == 3 {
			known[f[0]] = true
		}
	}
	var b strings.Builder
	b.WriteString(profile)
	if !strings.HasSuffix(profile, "\n") {
		b.WriteByte('\n')
	}
	for line := range strings.Lines(extra) {
		if f := strings.Fields(line); len(f) == 3 && known[f[0]] {
			b.WriteString(strings.TrimRight(line, "\r\n"))
			b.WriteByte('\n')
		}
	}
	return b.String(), nil
}

// newCoverageBaseline records rows in the baseline. Percentages are rounded
// down to two decimals so the recorded figure never exceeds the measured one.
func newCoverageBaseline(rows []pkgCoverage) coverageBaseline {
	b := make(coverageBaseline, len(rows))
	for _, r := range rows {
		b[relCoveragePkg(r.Pkg)] = math.Floor(r.Pct()*100) / 100
	}
	return b
}

// loadCoverageBaseline reads a baseline file.
func loadCoverageBaseline(path string) (coverageBaseline, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read coverage baseline: %w", err)
	}
	var b coverageBaseline
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, fmt.Errorf("parse coverage baseline %s: %w", path, err)
	}
	for pkg, pct := range b {
		if pct < 0 || pct > 100 || math.IsNaN(pct) {
			return nil, fmt.Errorf("coverage baseline %s: package %q has invalid percentage %v", path, pkg, pct)
		}
	}
	return b, nil
}

// writeCoverageBaseline writes b as indented JSON with sorted keys.
func writeCoverageBaseline(path string, b coverageBaseline) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]float64(b)); err != nil {
		return fmt.Errorf("encode coverage baseline: %w", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write coverage baseline: %w", err)
	}
	return nil
}

// checkCoverageRatchet compares rows with the baseline. A package fails when it
// drops more than tolerance points below its baseline, or when it drops below
// its floor after its baseline had reached that floor. A package whose
// baseline is under its floor is only held to its baseline.
func checkCoverageRatchet(rows []pkgCoverage, baseline coverageBaseline, tolerance, coreMin, securityMin float64) coverageRatchetResult {
	var res coverageRatchetResult
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		pkg := relCoveragePkg(r.Pkg)
		seen[pkg] = true
		base, ok := baseline[pkg]
		if !ok {
			res.New = append(res.New, pkg)
			continue
		}
		pct := r.Pct()
		if pct < base-tolerance {
			res.Failures = append(res.Failures, fmt.Sprintf("%s dropped to %.2f%% from a baseline of %.2f%% (tolerance %.2f points)", pkg, pct, base, tolerance))
			continue
		}
		if floor := packageCoverageFloor(pkg, coreMin, securityMin); floor > 0 && base >= floor && pct < floor {
			res.Failures = append(res.Failures, fmt.Sprintf("%s is %.2f%%, under its %.1f%% floor that the baseline of %.2f%% had reached", pkg, pct, floor, base))
			continue
		}
		if pct > base+tolerance {
			res.Raisable = append(res.Raisable, pkg)
		}
	}
	for pkg := range baseline {
		if !seen[pkg] {
			res.Missing = append(res.Missing, pkg)
		}
	}
	sort.Strings(res.Failures)
	sort.Strings(res.Raisable)
	sort.Strings(res.New)
	sort.Strings(res.Missing)
	return res
}

// reportCoverageRatchet prints res and returns the error that fails CI, or nil.
func reportCoverageRatchet(stdout io.Writer, res coverageRatchetResult, baselinePath string) error {
	if len(res.New) > 0 {
		fmt.Fprintf(stdout, "coverage ratchet: %d package(s) not in %s yet (run --update-baseline): %s\n", len(res.New), baselinePath, strings.Join(res.New, ", "))
	}
	if len(res.Missing) > 0 {
		fmt.Fprintf(stdout, "coverage ratchet: %d baseline package(s) absent from the profile: %s\n", len(res.Missing), strings.Join(res.Missing, ", "))
	}
	if len(res.Raisable) > 0 {
		fmt.Fprintf(stdout, "coverage ratchet: %d package(s) improved past their baseline (run --update-baseline to lock it in): %s\n", len(res.Raisable), strings.Join(res.Raisable, ", "))
	}
	if len(res.Failures) > 0 {
		for _, f := range res.Failures {
			fmt.Fprintf(stdout, "coverage ratchet: FAIL %s\n", f)
		}
		return fmt.Errorf("coverage ratchet: %d package(s) regressed against %s: %s", len(res.Failures), baselinePath, strings.Join(res.Failures, "; "))
	}
	fmt.Fprintf(stdout, "coverage ratchet: PASS (no package fell below %s)\n", baselinePath)
	return nil
}
