//go:build !js || !wasm

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeBenchGateFixture(t *testing.T, ratioOverrides map[string]float64, parityOverrides map[string]bool) []byte {
	t.Helper()
	mountScenarios := []string{
		"krause-create-1k",
		"krause-replace-1k",
		"core-list-render",
		"deep-render",
		"content-render",
		"core-append",
		"primitive-append",
	}
	otherScenarios := []string{
		"primitive-text-update",
		"primitive-attribute-update",
		"primitive-remove",
		"core-update",
		"core-filter",
		"core-refresh",
		"core-stress-update",
		"deep-update",
		"deep-refresh",
		"content-update",
		"enterprise-subtree-update",
		"krause-update-10th",
		"krause-select-row",
		"krause-swap-rows",
		"krause-remove-row",
		"krause-clear-1k",
	}

	comp := make(map[string]benchGateComparison, 23)
	for _, s := range mountScenarios {
		r := 2.0
		if v, ok := ratioOverrides[s]; ok {
			r = v
		}
		parity := true
		if p, ok := parityOverrides[s]; ok {
			parity = p
		}
		rv := r
		comp[s] = benchGateComparison{
			ReactMedianMs:    10.0,
			FWMedianMs:       4.0,
			VanillaMedianMs:  2.0,
			SpeedupRatio:     2.5,
			FwVsVanillaRatio: &rv,
			DOMParity:        parity,
			Passed:           true,
		}
	}
	for _, s := range otherScenarios {
		parity := true
		if p, ok := parityOverrides[s]; ok {
			parity = p
		}
		rv := 1.5
		comp[s] = benchGateComparison{
			ReactMedianMs:    5.0,
			FWMedianMs:       1.5,
			VanillaMedianMs:  1.0,
			SpeedupRatio:     3.3,
			FwVsVanillaRatio: &rv,
			DOMParity:        parity,
			Passed:           true,
		}
	}

	doc := benchGateFile{
		Timestamp:   "2026-12-18T00:00:00Z",
		AllPassed:   true,
		MountSubset: benchGateMountSubset{Scenarios: mountScenarios},
		Comparison:  comp,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("marshal bench fixture: %v", err)
	}
	return raw
}

func TestRunBenchGate(t *testing.T) {
	t.Run("passes within 10 percent regression budget", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		resPath := filepath.Join(dir, "results.json")

		baseRaw := makeBenchGateFixture(t, map[string]float64{
			"krause-create-1k": 3.000,
			"deep-render":      1.800,
		}, nil)
		// +9.0% on krause-create-1k (3.270 <= 3.300), -5.0% improvement on deep-render
		resRaw := makeBenchGateFixture(t, map[string]float64{
			"krause-create-1k": 3.270,
			"deep-render":      1.710,
		}, nil)

		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, resPath, string(resRaw))

		var out bytes.Buffer
		err := runBenchGateTo([]string{
			"--results=" + resPath,
			"--baseline=" + basePath,
			"--max-regression=0.10",
		}, &out)
		if err != nil {
			t.Fatalf("runBenchGate within budget failed: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "DOM Parity: 23/23") {
			t.Fatalf("expected DOM Parity: 23/23 in output, got:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "bench-gate: PASS") {
			t.Fatalf("expected bench-gate: PASS in output, got:\n%s", out.String())
		}
	})

	t.Run("fails when mount scenario regresses over 10 percent", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		resPath := filepath.Join(dir, "results.json")

		baseRaw := makeBenchGateFixture(t, map[string]float64{
			"krause-create-1k": 3.000,
		}, nil)
		// +15% regression (3.450 > 3.300)
		resRaw := makeBenchGateFixture(t, map[string]float64{
			"krause-create-1k": 3.450,
		}, nil)

		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, resPath, string(resRaw))

		err := runBenchGate([]string{
			"--results=" + resPath,
			"--baseline=" + basePath,
			"--max-regression=0.10",
		})
		if err == nil {
			t.Fatal("runBenchGate >10% regression: got nil error, want error")
		}
		if !strings.Contains(err.Error(), "krause-create-1k") {
			t.Fatalf("error missing regressed scenario name: %v", err)
		}
	})

	t.Run("fails when DOM parity breaks on any scenario", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		resPath := filepath.Join(dir, "results.json")

		baseRaw := makeBenchGateFixture(t, nil, nil)
		resRaw := makeBenchGateFixture(t, nil, map[string]bool{
			"krause-swap-rows": false,
		})

		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, resPath, string(resRaw))

		var out bytes.Buffer
		err := runBenchGateTo([]string{
			"--results=" + resPath,
			"--baseline=" + basePath,
			"--max-regression=0.10",
		}, &out)
		if err == nil {
			t.Fatal("runBenchGate DOM parity break: got nil error, want error")
		}
		if !strings.Contains(err.Error(), "DOM parity failed (22/23 passed)") {
			t.Fatalf("unexpected parity error: %v", err)
		}
		if !strings.Contains(err.Error(), "krause-swap-rows") {
			t.Fatalf("error missing failing parity scenario: %v", err)
		}
	})

	t.Run("fails when non-mount scenario regresses over 15 percent with --current flag", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		currPath := filepath.Join(dir, "results-compare.json")

		var baseDoc, currDoc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &baseDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &currDoc); err != nil {
			t.Fatal(err)
		}
		// Regress non-mount scenario core-update by +20% (1.5 -> 1.8), above 15% default.
		regressed := 1.8
		c := currDoc.Comparison["core-update"]
		c.FwVsVanillaRatio = &regressed
		currDoc.Comparison["core-update"] = c

		baseRaw, _ := json.Marshal(baseDoc)
		currRaw, _ := json.Marshal(currDoc)
		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, currPath, string(currRaw))

		var out bytes.Buffer
		err := runBenchGateTo([]string{
			"--baseline=" + basePath,
			"--current=" + currPath,
		}, &out)
		if err == nil {
			t.Fatalf("expected per-scenario regression failure on core-update, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "core-update") {
			t.Fatalf("expected core-update in error, got: %v", err)
		}
	})

	t.Run("fails when overall geomean regresses over 10 percent even if every scenario is under 15 percent", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		currPath := filepath.Join(dir, "results-compare.json")

		var baseDoc, currDoc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &baseDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &currDoc); err != nil {
			t.Fatal(err)
		}
		// Every scenario regresses by +12% (under 15% per-scenario limit, above 10% geomean limit).
		for name, c := range currDoc.Comparison {
			v := (*c.FwVsVanillaRatio) * 1.12
			c.FwVsVanillaRatio = &v
			currDoc.Comparison[name] = c
		}

		baseRaw, _ := json.Marshal(baseDoc)
		currRaw, _ := json.Marshal(currDoc)
		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, currPath, string(currRaw))

		var out bytes.Buffer
		err := runBenchGateTo([]string{
			"--baseline=" + basePath,
			"--current=" + currPath,
			"--max-regression=0.15",
			"--max-overall-regression=0.10",
		}, &out)
		if err == nil {
			t.Fatalf("expected overall geomean regression failure, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "overall geomean") {
			t.Fatalf("expected overall geomean error, got: %v", err)
		}
	})

	t.Run("handles null fwVsVanillaRatio on zero-vanilla refresh scenarios via speedupRatio fallback", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		currPath := filepath.Join(dir, "results-compare.json")

		var baseDoc, currDoc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &baseDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &currDoc); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"core-refresh", "deep-refresh"} {
			bc := baseDoc.Comparison[name]
			bc.FwVsVanillaRatio = nil
			bc.VanillaMedianMs = 0
			bc.SpeedupRatio = 2.0
			baseDoc.Comparison[name] = bc

			cc := currDoc.Comparison[name]
			cc.FwVsVanillaRatio = nil
			cc.VanillaMedianMs = 0
			cc.SpeedupRatio = 2.5 // faster than baseline
			currDoc.Comparison[name] = cc
		}

		baseRaw, _ := json.Marshal(baseDoc)
		currRaw, _ := json.Marshal(currDoc)
		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, currPath, string(currRaw))

		var out bytes.Buffer
		if err := runBenchGateTo([]string{"--baseline=" + basePath, "--current=" + currPath}, &out); err != nil {
			t.Fatalf("expected PASS with null fwVsVanillaRatio refresh scenarios, got: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "FW/R") {
			t.Fatalf("expected FW/R fallback metric in output, got:\n%s", out.String())
		}
	})

	t.Run("treats 0.0ms FW median with DOM parity as instant PASS", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		currPath := filepath.Join(dir, "results-compare.json")

		var baseDoc, currDoc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &baseDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &currDoc); err != nil {
			t.Fatal(err)
		}

		bc := baseDoc.Comparison["core-refresh"]
		bc.FwVsVanillaRatio = nil
		bc.VanillaMedianMs = 0
		bc.FWMedianMs = 0.1
		bc.SpeedupRatio = 3.0
		baseDoc.Comparison["core-refresh"] = bc

		cc := currDoc.Comparison["core-refresh"]
		cc.FwVsVanillaRatio = nil
		cc.VanillaMedianMs = 0
		cc.FWMedianMs = 0
		cc.SpeedupRatio = 0 // JSON null -> 0 when fwMedianMs == 0
		cc.DOMParity = true
		currDoc.Comparison["core-refresh"] = cc

		baseRaw, _ := json.Marshal(baseDoc)
		currRaw, _ := json.Marshal(currDoc)
		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, currPath, string(currRaw))

		var out bytes.Buffer
		if err := runBenchGateTo([]string{"--baseline=" + basePath, "--current=" + currPath}, &out); err != nil {
			t.Fatalf("expected PASS for 0.0ms FW median with DOMParity=true, got: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "PASS (0.0ms)") {
			t.Fatalf("expected PASS (0.0ms) in output, got:\n%s", out.String())
		}

		// When DOMParity is false, 0.0ms must NOT pass.
		cc.DOMParity = false
		currDoc.Comparison["core-refresh"] = cc
		currRawFail, _ := json.Marshal(currDoc)
		writeTestFile(t, currPath, string(currRawFail))

		out.Reset()
		if err := runBenchGateTo([]string{"--baseline=" + basePath, "--current=" + currPath}, &out); err == nil {
			t.Fatalf("expected failure for 0.0ms FW median with DOMParity=false, got nil\n%s", out.String())
		}
	})

	t.Run("treats 0.0ms baseline to sub-ms current tick (<=0.5ms) as PASS with DOM parity", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		currPath := filepath.Join(dir, "results-compare.json")

		var baseDoc, currDoc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &baseDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &currDoc); err != nil {
			t.Fatal(err)
		}

		// Simulate baseline.json core-refresh / deep-refresh at 0.0ms with null ratios.
		for _, name := range []string{"core-refresh", "deep-refresh"} {
			bc := baseDoc.Comparison[name]
			bc.FwVsVanillaRatio = nil
			bc.VanillaMedianMs = 0
			bc.FWMedianMs = 0
			bc.SpeedupRatio = 0
			bc.DOMParity = true
			baseDoc.Comparison[name] = bc

			cc := currDoc.Comparison[name]
			cc.FwVsVanillaRatio = nil
			cc.VanillaMedianMs = 0
			cc.FWMedianMs = 0.1
			cc.SpeedupRatio = 2.0
			cc.DOMParity = true
			currDoc.Comparison[name] = cc
		}

		baseRaw, _ := json.Marshal(baseDoc)
		currRaw, _ := json.Marshal(currDoc)
		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, currPath, string(currRaw))

		var out bytes.Buffer
		if err := runBenchGateTo([]string{"--baseline=" + basePath, "--current=" + currPath}, &out); err != nil {
			t.Fatalf("expected PASS for 0.0ms baseline -> 0.1ms current tick, got: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "PASS (<=0.5ms noise)") {
			t.Fatalf("expected PASS (<=0.5ms noise) in output, got:\n%s", out.String())
		}

		// Genuine regression (> 0.5ms) from a 0.0ms baseline must FAIL.
		cc := currDoc.Comparison["core-refresh"]
		cc.FWMedianMs = 1.2
		currDoc.Comparison["core-refresh"] = cc
		currRawReg, _ := json.Marshal(currDoc)
		writeTestFile(t, currPath, string(currRawReg))

		out.Reset()
		err := runBenchGateTo([]string{"--baseline=" + basePath, "--current=" + currPath}, &out)
		if err == nil {
			t.Fatalf("expected failure for 0.0ms baseline -> 1.2ms regression, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "core-refresh") {
			t.Fatalf("expected core-refresh in regression error, got: %v", err)
		}

		// Sub-ms tick with broken DOM parity must FAIL.
		cc.FWMedianMs = 0.1
		cc.DOMParity = false
		currDoc.Comparison["core-refresh"] = cc
		currRawParity, _ := json.Marshal(currDoc)
		writeTestFile(t, currPath, string(currRawParity))

		out.Reset()
		if err := runBenchGateTo([]string{"--baseline=" + basePath, "--current=" + currPath}, &out); err == nil {
			t.Fatalf("expected failure for 0.0ms baseline -> 0.1ms tick with DOMParity=false, got nil\n%s", out.String())
		}
	})

	t.Run("absorbs sub-ms quantization jitter (<=0.5ms) and rejects >=0.5ms regressions", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		currPath := filepath.Join(dir, "results-compare.json")

		var baseDoc, currDoc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &baseDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &currDoc); err != nil {
			t.Fatal(err)
		}

		baseRatio := 1.0
		bc := baseDoc.Comparison["krause-swap-rows"]
		bc.FWMedianMs = 0.4
		bc.VanillaMedianMs = 0.4
		bc.FwVsVanillaRatio = &baseRatio
		baseDoc.Comparison["krause-swap-rows"] = bc

		// +50% ratio from 0.4ms -> 0.6ms (+0.2ms jitter <= 0.5ms floor) must PASS as noise.
		jitterRatio := 1.5
		cc := currDoc.Comparison["krause-swap-rows"]
		cc.FWMedianMs = 0.6
		cc.VanillaMedianMs = 0.4
		cc.FwVsVanillaRatio = &jitterRatio
		cc.DOMParity = true
		currDoc.Comparison["krause-swap-rows"] = cc

		baseRaw, _ := json.Marshal(baseDoc)
		currRaw, _ := json.Marshal(currDoc)
		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, currPath, string(currRaw))

		var out bytes.Buffer
		if err := runBenchGateTo([]string{
			"--baseline=" + basePath,
			"--current=" + currPath,
			"--max-regression=0.15",
			"--max-overall-regression=0.10",
		}, &out); err != nil {
			t.Fatalf("expected PASS for 0.4ms -> 0.6ms sub-ms jitter, got: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "<=0.5ms noise") {
			t.Fatalf("expected <=0.5ms noise status in output, got:\n%s", out.String())
		}

		// Real regression: 0.4ms -> 1.0ms (+0.6ms > 0.5ms floor) must FAIL.
		realRatio := 2.5
		cc.FWMedianMs = 1.0
		cc.FwVsVanillaRatio = &realRatio
		currDoc.Comparison["krause-swap-rows"] = cc
		currRawFail, _ := json.Marshal(currDoc)
		writeTestFile(t, currPath, string(currRawFail))

		out.Reset()
		if err := runBenchGateTo([]string{
			"--baseline=" + basePath,
			"--current=" + currPath,
			"--max-regression=0.15",
			"--max-overall-regression=0.10",
		}, &out); err == nil {
			t.Fatalf("expected FAIL for 0.4ms -> 1.0ms (+0.6ms) regression, got nil\n%s", out.String())
		}
	})

	t.Run("enforces strict 10 percent median gate and warns on high spread", func(t *testing.T) {
		dir := t.TempDir()
		basePath := filepath.Join(dir, "baseline.json")
		currPath := filepath.Join(dir, "results-compare.json")

		var baseDoc, currDoc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &baseDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &currDoc); err != nil {
			t.Fatal(err)
		}

		currDoc.Runs = 5
		currDoc.MountSubset.Spread = &benchSpread{
			Runs:         5,
			Min:          1.95,
			Median:       2.00,
			Max:          2.08,
			IQR:          0.065,
			MAD:          0.03,
			MADPct:       1.5,
			RelSpreadPct: 6.5,
		}

		// Within 10% median (+5%: 2.0 -> 2.10) with high 24.0% spread: PASS with SPREAD WARN.
		c := currDoc.Comparison["krause-create-1k"]
		v5 := 2.10
		c.FwVsVanillaRatio = &v5
		c.Spread = &benchSpread{
			Runs:         5,
			Min:          1.85,
			Median:       2.10,
			Max:          2.35,
			IQR:          0.25,
			RelSpreadPct: 24.0,
		}
		currDoc.Comparison["krause-create-1k"] = c

		baseRaw, _ := json.Marshal(baseDoc)
		currRaw, _ := json.Marshal(currDoc)
		writeTestFile(t, basePath, string(baseRaw))
		writeTestFile(t, currPath, string(currRaw))

		var out bytes.Buffer
		if err := runBenchGateTo([]string{
			"--baseline=" + basePath,
			"--current=" + currPath,
			"--max-regression=0.10",
		}, &out); err != nil {
			t.Fatalf("expected PASS for +5%% median with SPREAD WARN, got: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "SPREAD") || !strings.Contains(out.String(), "Mount Subset Spread (5 runs)") {
			t.Fatalf("expected SPREAD column and Mount Subset Spread line in output, got:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "SPREAD WARN 24.0%") {
			t.Fatalf("expected SPREAD WARN 24.0%% status in output, got:\n%s", out.String())
		}

		// A +20% regression (2.0 -> 2.40) larger than the measured spread (2.35..2.45,
		// a 0.10 range around 2.40) must FAIL.
		v20 := 2.40
		c.FwVsVanillaRatio = &v20
		c.Spread = &benchSpread{Runs: 5, Min: 2.35, Median: 2.40, Max: 2.45, RelSpreadPct: 4.2}
		currDoc.Comparison["krause-create-1k"] = c
		currRawFail, _ := json.Marshal(currDoc)
		writeTestFile(t, currPath, string(currRawFail))

		out.Reset()
		err := runBenchGateTo([]string{
			"--baseline=" + basePath,
			"--current=" + currPath,
			"--max-regression=0.10",
		}, &out)
		if err == nil {
			t.Fatalf("expected FAIL for +20%% regression larger than its spread, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "krause-create-1k") {
			t.Fatalf("expected krause-create-1k in error, got: %v", err)
		}

		// The same +20% (2.0 -> 2.40) inside a 50% spread (1.8..3.0 around 2.40, a 1.2
		// range) is noise by the measured spread: FLAG, and the gate passes.
		c.Spread = &benchSpread{Runs: 5, Min: 1.8, Median: 2.40, Max: 3.0, RelSpreadPct: 50.0}
		currDoc.Comparison["krause-create-1k"] = c
		currRawFlag, _ := json.Marshal(currDoc)
		writeTestFile(t, currPath, string(currRawFlag))

		out.Reset()
		if err := runBenchGateTo([]string{
			"--baseline=" + basePath,
			"--current=" + currPath,
			"--max-regression=0.10",
		}, &out); err != nil {
			t.Fatalf("expected PASS (FLAG) for +20%% regression inside a 50%% spread, got: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "FLAG (+20.0%, inside measured spread 50.0%)") {
			t.Fatalf("expected FLAG status for krause-create-1k, got:\n%s", out.String())
		}
	})
}

func TestRunClaimsCheck(t *testing.T) {
	t.Run("passes valid ledger with relative files and Go test symbols", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "rx", "signal_test.go"), `package rx

import "testing"

func TestGlitchFreeDiamond(t *testing.T) {}
func BenchmarkSignalUpdate(b *testing.B) {}
`)
		writeTestFile(t, filepath.Join(dir, "docs", "README.md"), "# Notes\n")
		ledgerPath := filepath.Join(dir, "docs", "CLAIMS_LEDGER.md")
		writeTestFile(t, ledgerPath, `# Claims Ledger

| Claim ID | Surface | Claim | Status | Proof |
|---|---|---|---|---|
| C-001 | rx | Glitch-free diamond reactivity | Verified | `+"`TestGlitchFreeDiamond`"+` in [signal_test.go](../rx/signal_test.go) |
| C-002 | rx | Fast updates | **Verified** | `+"`BenchmarkSignalUpdate`"+` in [rx package](../rx) |
| C-003 | docs | Unverified draft item | Planned | Pending future implementation |
`)

		var out bytes.Buffer
		if err := runClaimsCheckTo([]string{"--ledger=" + ledgerPath}, &out); err != nil {
			t.Fatalf("runClaimsCheck valid ledger failed: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "claims-check: PASS (3 total rows, 2 verified claims checked)") {
			t.Fatalf("unexpected output:\n%s", out.String())
		}
	})

	t.Run("fails when verified claim points to missing file", func(t *testing.T) {
		dir := t.TempDir()
		ledgerPath := filepath.Join(dir, "docs", "CLAIMS_LEDGER.md")
		writeTestFile(t, ledgerPath, `| Claim ID | Surface | Claim | Status | Proof |
|---|---|---|---|---|
| C-010 | router | Safe redirects | Verified | See [missing_test.go](../router/missing_test.go) |
`)

		err := runClaimsCheck([]string{"--ledger=" + ledgerPath})
		if err == nil {
			t.Fatal("runClaimsCheck missing file: got nil, want error")
		}
		if !strings.Contains(err.Error(), "does not exist") {
			t.Fatalf("expected missing file error, got: %v", err)
		}
	})

	t.Run("fails when backticked Test symbol is missing from linked file", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "rx", "signal_test.go"), `package rx

import "testing"

func TestExistingSymbol(t *testing.T) {}
`)
		ledgerPath := filepath.Join(dir, "docs", "CLAIMS_LEDGER.md")
		writeTestFile(t, ledgerPath, `| Claim ID | Surface | Claim | Status | Proof |
|---|---|---|---|---|
| C-011 | rx | Claimed proof | Verified | `+"`TestNonExistentProof`"+` in [signal_test.go](../rx/signal_test.go) |
`)

		var out bytes.Buffer
		err := runClaimsCheckTo([]string{"--ledger=" + ledgerPath}, &out)
		if err == nil {
			t.Fatal("runClaimsCheck missing Test symbol: got nil, want error")
		}
		if !strings.Contains(err.Error(), "func TestNonExistentProof not found") {
			t.Fatalf("expected missing symbol error, got: %v", err)
		}
	})
}

func TestRunAPIDiff(t *testing.T) {
	setupRepo := func(t *testing.T, pkgSrc string) (string, string) {
		t.Helper()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), pkgSrc)
		snapPath := filepath.Join(dir, "docs", "api-v1-snapshot.json")
		var out bytes.Buffer
		if err := runAPIDiffTo([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
			"--write",
		}, &out); err != nil {
			t.Fatalf("write snapshot failed: %v", err)
		}
		return dir, snapPath
	}

	baseSrc := `package pkg

const (
	ModeFast Mode = iota
	ModeSafe
)

type Mode uint8

type Box[T comparable] struct {
	Value  T
	hidden int
}

func NewBox[T comparable](v T) *Box[T] {
	return &Box[T]{Value: v}
}

func (b *Box[T]) Get() T {
	return b.Value
}
`

	t.Run("passes on additive change and unexported edits", func(t *testing.T) {
		dir, snapPath := setupRepo(t, baseSrc)

		// Additive exported func, additive exported method, renamed parameter name,
		// and added unexported struct field are all non-breaking.
		additiveSrc := `package pkg

const (
	ModeFast Mode = iota
	ModeSafe
	ModeUltra
)

type Mode uint8

type Box[T comparable] struct {
	Value   T
	hidden  int
	hidden2 string
}

func NewBox[T comparable](initialVal T) *Box[T] {
	return &Box[T]{Value: initialVal}
}

func (box *Box[T]) Get() T {
	return box.Value
}

func (b *Box[T]) Set(v T) {
	b.Value = v
}

func ExtraHelper() string { return "ok" }
`
		writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), additiveSrc)

		var out bytes.Buffer
		if err := runAPIDiffTo([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
		}, &out); err != nil {
			t.Fatalf("runAPIDiff additive change failed: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "api-diff: PASS") {
			t.Fatalf("expected api-diff: PASS, got:\n%s", out.String())
		}
	})

	t.Run("fails on removed exported symbol", func(t *testing.T) {
		dir, snapPath := setupRepo(t, baseSrc)

		removedSrc := `package pkg

const (
	ModeFast Mode = iota
)

type Mode uint8

type Box[T comparable] struct {
	Value T
}

func NewBox[T comparable](v T) *Box[T] {
	return &Box[T]{Value: v}
}
`
		writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), removedSrc)

		err := runAPIDiff([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
		})
		if err == nil {
			t.Fatal("runAPIDiff removed symbol: got nil, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "REMOVED const ModeSafe") {
			t.Fatalf("expected REMOVED const ModeSafe in error, got: %s", msg)
		}
		if !strings.Contains(msg, "REMOVED method (*Box[T]).Get") {
			t.Fatalf("expected REMOVED method (*Box[T]).Get in error, got: %s", msg)
		}
	})

	t.Run("fails on breaking signature change", func(t *testing.T) {
		dir, snapPath := setupRepo(t, baseSrc)

		brokenSigSrc := `package pkg

const (
	ModeFast Mode = iota
	ModeSafe
)

type Mode uint8

type Box[T comparable] struct {
	Value T
}

func NewBox[T comparable](v T, extra bool) *Box[T] {
	return &Box[T]{Value: v}
}

func (b *Box[T]) Get() (T, bool) {
	return b.Value, true
}
`
		writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), brokenSigSrc)

		var out bytes.Buffer
		err := runAPIDiffTo([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
		}, &out)
		if err == nil {
			t.Fatal("runAPIDiff breaking signature change: got nil, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "CHANGED func NewBox") {
			t.Fatalf("expected CHANGED func NewBox in error, got: %s", msg)
		}
		if !strings.Contains(msg, "CHANGED method (*Box[T]).Get") {
			t.Fatalf("expected CHANGED method (*Box[T]).Get in error, got: %s", msg)
		}
	})

	t.Run("fails on additive symbols under --forbid-additive and --strict-patch", func(t *testing.T) {
		dir, snapPath := setupRepo(t, baseSrc)

		additiveSrc := baseSrc + "\nfunc ExtraPatchAPI() string { return \"no\" }\n"
		writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), additiveSrc)

		for _, flagArg := range []string{"--forbid-additive", "--strict-patch"} {
			var out bytes.Buffer
			err := runAPIDiffTo([]string{
				"--root=" + dir,
				"--packages=./pkg",
				"--snapshot=" + snapPath,
				flagArg,
			}, &out)
			if err == nil {
				t.Fatalf("runAPIDiff %s with additive symbol: got nil, want error", flagArg)
			}
			msg := err.Error()
			if !strings.Contains(msg, "COMPATIBILITY.md") || !strings.Contains(msg, "ADDED func ExtraPatchAPI") {
				t.Fatalf("unexpected %s error: %s", flagArg, msg)
			}
			if !strings.Contains(out.String(), "ADDITIVE (FORBIDDEN): ./pkg: ADDED func ExtraPatchAPI") {
				t.Fatalf("expected ADDITIVE (FORBIDDEN) line in stdout for %s, got:\n%s", flagArg, out.String())
			}
		}

		// Identical exported surface (only unexported helper added) must still PASS under --forbid-additive.
		unexportedOnlySrc := baseSrc + "\nfunc internalPatchHelper() int { return 42 }\n"
		writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), unexportedOnlySrc)
		var out bytes.Buffer
		if err := runAPIDiffTo([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
			"--forbid-additive",
		}, &out); err != nil {
			t.Fatalf("runAPIDiff --forbid-additive with unexported-only change failed: %v\n%s", err, out.String())
		}
	})

	t.Run("enforces semver patch rule automatically when VERSION has patch > 0", func(t *testing.T) {
		dir, snapPath := setupRepo(t, baseSrc)

		additiveSrc := baseSrc + "\nfunc AddedInPatch() {}\n"
		writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), additiveSrc)

		// Patch release VERSION=1.1.1 MUST reject additive Tier-1 symbols under --enforce-semver-patch.
		verPath := filepath.Join(dir, "VERSION")
		writeTestFile(t, verPath, "1.1.1\n")

		var out bytes.Buffer
		err := runAPIDiffTo([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
			"--enforce-semver-patch",
		}, &out)
		if err == nil {
			t.Fatalf("expected error for additive symbol with VERSION=1.1.1 and --enforce-semver-patch, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "patch version 1.1.1") || !strings.Contains(err.Error(), "ADDED func AddedInPatch") {
			t.Fatalf("unexpected patch-version error: %v", err)
		}

		// Explicit --version-file with VERSION=1.1.1 also enforces patch strictness.
		out.Reset()
		err = runAPIDiffTo([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
			"--version-file=" + verPath,
		}, &out)
		if err == nil {
			t.Fatalf("expected error for additive symbol with --version-file=1.1.1, got nil\n%s", out.String())
		}

		// Minor release VERSION=1.1.0 MUST allow additive Tier-1 symbols under --enforce-semver-patch.
		writeTestFile(t, verPath, "1.1.0\n")
		out.Reset()
		if err := runAPIDiffTo([]string{
			"--root=" + dir,
			"--packages=./pkg",
			"--snapshot=" + snapPath,
			"--enforce-semver-patch",
		}, &out); err != nil {
			t.Fatalf("expected PASS for additive symbol with VERSION=1.1.0 and --enforce-semver-patch, got: %v\n%s", err, out.String())
		}
	})
}

func TestIsPatchVersion(t *testing.T) {
	cases := []struct {
		ver  string
		want bool
	}{
		{"1.1.0", false},
		{"v1.1.0", false},
		{"1.1.1", true},
		{"v1.1.1", true},
		{"V1.2.3", true},
		{"1.1.2-rc.1", true},
		{"1.1.0-rc.1", false},
		{"1.0.10+build.42", true},
		{"0.1.2", true},
		{"0.1.0", false},
		{"", false},
		{"1.1", false},
		{"1.1.x", false},
		{"1.1.-1", false},
		{"invalid", false},
	}
	for _, tc := range cases {
		if got := isPatchVersion(tc.ver); got != tc.want {
			t.Errorf("isPatchVersion(%q) = %v, want %v", tc.ver, got, tc.want)
		}
	}
}

func TestCollectAndApplyMutants(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "sample.go")
	origSrc := `//go:build !js || !wasm

package sample

const ImmutableFlag = true
const ImmutableSum = 1 + 2

func Eval(a, b int, enabled bool) (int, bool) {
	const localConst = false
	_ = localConst
	msg := "hello" + "world"
	_ = msg
	if a < b && enabled == true {
		return a + b, false
	}
	if a >= b || !enabled {
		return a - b, true
	}
	return 0, false
}
`
	writeTestFile(t, srcPath, origSrc)

	mutants, err := collectMutants(srcPath, "sample/sample.go", "./sample")
	if err != nil {
		t.Fatalf("collectMutants: %v", err)
	}
	if len(mutants) == 0 {
		t.Fatal("collectMutants returned 0 mutants")
	}

	// Verify const declarations and string concatenation were NOT mutated,
	// while binary operators and boolean literals inside Eval WERE collected.
	foundKinds := make(map[string]int)
	foundFlips := make(map[string]bool)
	for _, m := range mutants {
		if m.Line <= 6 || m.Line == 9 || m.Line == 11 {
			t.Fatalf("unexpected mutant on const/string-concat line %d: %+v", m.Line, m)
		}
		foundKinds[m.Kind]++
		foundFlips[fmt.Sprintf("%s->%s", m.OldOp, m.NewOp)] = true

		// Every mutant must produce valid parseable Go source and leave original untouched.
		mutBytes, err := applyMutant(srcPath, m)
		if err != nil {
			t.Fatalf("applyMutant(%+v): %v", m, err)
		}
		if string(mutBytes) == origSrc {
			t.Fatalf("applyMutant(%+v) produced identical source", m)
		}
		fset := token.NewFileSet()
		if _, err := parser.ParseFile(fset, "mut.go", mutBytes, 0); err != nil {
			t.Fatalf("mutated source failed to parse for %+v: %v\n%s", m, err, string(mutBytes))
		}
	}

	for _, wantFlip := range []string{"<-> <=", "&&->||", "==->!=", "+->-", ">=->>", "||->&&", "-->+", "true->false", "false->true"} {
		// Normalize spacing for "<-> <=" -> "< -> <="
		norm := strings.ReplaceAll(wantFlip, " ", "")
		if !foundFlips[norm] {
			// Also check raw map keys for clarity.
			t.Errorf("expected mutant flip %q not found; got %v", norm, foundFlips)
		}
	}
	if foundKinds["binary"] < 6 || foundKinds["bool"] < 3 {
		t.Fatalf("unexpected mutant counts: %+v", foundKinds)
	}

	// Verify original working-tree file was never modified.
	afterBytes, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatalf("read original file: %v", err)
	}
	if string(afterBytes) != origSrc {
		t.Fatal("original file was modified during mutant generation")
	}

	// Verify deterministic round-robin selection across multiple files.
	multi := []astMutant{
		{RelFile: "a.go", Line: 1},
		{RelFile: "a.go", Line: 2},
		{RelFile: "a.go", Line: 3},
		{RelFile: "b.go", Line: 1},
		{RelFile: "b.go", Line: 2},
		{RelFile: "c.go", Line: 1},
	}
	picked := selectMutantsDeterministically(multi, 4)
	if len(picked) != 4 {
		t.Fatalf("picked len got %d, want 4", len(picked))
	}
	if picked[0].RelFile != "a.go" || picked[1].RelFile != "b.go" || picked[2].RelFile != "c.go" || picked[3].RelFile != "a.go" {
		t.Fatalf("expected round-robin [a,b,c,a], got %+v", picked)
	}
}

func TestWasmParserOverflowSafety(t *testing.T) {
	// ULEB128 for 0xFFFFFFFFFFFFFFFF (max uint64 -> casts to -1 as int!)
	maxU64 := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}
	// ULEB128 for 0x8000000000000000 (min int64 when cast!)
	signBitU64 := []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x01}

	t.Run("parseWasmSymbolSizes rejects overflowed section length", func(t *testing.T) {
		for _, badLen := range [][]byte{maxU64, signBitU64} {
			var wasm []byte
			wasm = append(wasm, 0x00, 'a', 's', 'm', 1, 0, 0, 0)
			wasm = append(wasm, 10) // code section ID
			wasm = append(wasm, badLen...)
			if _, _, err := parseWasmSymbolSizes(wasm, nil); err == nil || !strings.Contains(err.Error(), "truncated") {
				t.Fatalf("expected truncated error for overflowed section length, got %v", err)
			}
		}
	})

	t.Run("countWasmImportedFuncs handles overflowed module and field lengths", func(t *testing.T) {
		var p1 []byte
		p1 = append(p1, 1) // 1 import
		p1 = append(p1, maxU64...)
		if got := countWasmImportedFuncs(p1); got != 0 {
			t.Fatalf("overflowed module len got %d, want 0", got)
		}

		var p2 []byte
		p2 = append(p2, 1, 1, 'm') // 1 import, module "m"
		p2 = append(p2, signBitU64...)
		if got := countWasmImportedFuncs(p2); got != 0 {
			t.Fatalf("overflowed field len got %d, want 0", got)
		}
	})

	t.Run("parseWasmCodeBodySizes caps huge count and rejects overflowed bodyLen", func(t *testing.T) {
		var p1 []byte
		p1 = append(p1, maxU64...) // huge count
		p1 = append(p1, 1, 0x0b)   // one valid 1-byte body
		got := parseWasmCodeBodySizes(p1)
		if len(got) != 1 || got[0] != 1 {
			t.Fatalf("capped count got %v, want [1]", got)
		}

		var p2 []byte
		p2 = append(p2, 1)
		p2 = append(p2, maxU64...)
		if got := parseWasmCodeBodySizes(p2); len(got) != 0 {
			t.Fatalf("overflowed bodyLen got %v, want empty", got)
		}
	})

	t.Run("parseWasmNameSection handles overflowed lengths without panic", func(t *testing.T) {
		out := make(map[uint32]string)
		// Overflowed section name length
		parseWasmNameSection(maxU64, out)
		// Valid "name" + subsection 1 with overflowed subLen
		p2 := append([]byte{4, 'n', 'a', 'm', 'e', 1}, signBitU64...)
		parseWasmNameSection(p2, out)
		// Valid "name" + subsection 1 + 1 func with overflowed strLen
		sub := append([]byte{1, 0}, maxU64...)
		p3 := append([]byte{4, 'n', 'a', 'm', 'e', 1, byte(len(sub))}, sub...)
		parseWasmNameSection(p3, out)
		if len(out) != 0 {
			t.Fatalf("expected 0 parsed names from malformed payloads, got %v", out)
		}
	})
}

func TestEvaluateBenchGateRejectsInvalidRatios(t *testing.T) {
	makeDoc := func() benchGateFile {
		var doc benchGateFile
		if err := json.Unmarshal(makeBenchGateFixture(t, nil, nil), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}

	invalidVals := []struct {
		name string
		val  float64
	}{
		{"zero", 0},
		{"negative", -1.5},
		{"nan", math.NaN()},
		{"pos_inf", math.Inf(1)},
		{"neg_inf", math.Inf(-1)},
	}

	for _, tc := range invalidVals {
		t.Run("curr_"+tc.name, func(t *testing.T) {
			base := makeDoc()
			res := makeDoc()
			v := tc.val
			c := res.Comparison["krause-create-1k"]
			c.FwVsVanillaRatio = &v
			res.Comparison["krause-create-1k"] = c

			var out bytes.Buffer
			if err := evaluateBenchGateParsed(res, base, 0.10, &out); err == nil {
				t.Fatalf("expected error for invalid curr ratio %v, got nil", tc.val)
			}
		})
		t.Run("base_"+tc.name, func(t *testing.T) {
			base := makeDoc()
			res := makeDoc()
			v := tc.val
			c := base.Comparison["krause-create-1k"]
			c.FwVsVanillaRatio = &v
			base.Comparison["krause-create-1k"] = c

			var out bytes.Buffer
			if err := evaluateBenchGateParsed(res, base, 0.10, &out); err == nil {
				t.Fatalf("expected error for invalid base ratio %v, got nil", tc.val)
			}
		})
	}
}

func TestDefaultTier1APIPackagesAndHelp(t *testing.T) {
	want := []string{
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
	if len(defaultTier1APIPackages) != len(want) {
		t.Fatalf("defaultTier1APIPackages len = %d, want %d: %v", len(defaultTier1APIPackages), len(want), defaultTier1APIPackages)
	}
	gotSet := make(map[string]bool, len(defaultTier1APIPackages))
	for _, p := range defaultTier1APIPackages {
		gotSet[p] = true
	}
	for _, p := range want {
		if !gotSet[p] {
			t.Errorf("defaultTier1APIPackages missing Tier-1 package %q", p)
		}
	}

	var out bytes.Buffer
	if err := runAPIDiffTo([]string{"--help"}, &out); err != nil {
		t.Fatalf("runAPIDiffTo --help: %v", err)
	}
	helpText := out.String()
	for _, p := range want {
		if !strings.Contains(helpText, p) {
			t.Errorf("apidiff --help missing default Tier-1 package %q:\n%s", p, helpText)
		}
	}

	// Verify extractPackageAPI works cleanly on all 11 Tier-1 packages in the repo.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	for _, pkg := range defaultTier1APIPackages {
		pkgDir := filepath.Join(repoRoot, filepath.FromSlash(strings.TrimPrefix(pkg, "./")))
		syms, err := extractPackageAPI(pkgDir)
		if err != nil {
			t.Fatalf("extractPackageAPI(%s): %v", pkg, err)
		}
		if len(syms) == 0 {
			t.Errorf("extractPackageAPI(%s) returned 0 exported symbols", pkg)
		}
	}
}

func TestDefaultMutatePackagesAndPerPackageSelection(t *testing.T) {
	want := []string{"./sanitize", "./rx", "./h", "./router"}
	if len(defaultMutatePackages) != len(want) {
		t.Fatalf("defaultMutatePackages len = %d, want %d: %v", len(defaultMutatePackages), len(want), defaultMutatePackages)
	}
	for i, w := range want {
		if defaultMutatePackages[i] != w {
			t.Fatalf("defaultMutatePackages[%d] = %q, want %q", i, defaultMutatePackages[i], w)
		}
	}

	var out bytes.Buffer
	if err := runMutateTo([]string{"--help"}, &out); err != nil {
		t.Fatalf("runMutateTo --help: %v", err)
	}
	helpText := out.String()
	for _, needle := range []string{"-pkgs", "-max-per-pkg", "./sanitize,./rx,./h,./router"} {
		if !strings.Contains(helpText, needle) {
			t.Errorf("mutate --help missing %q:\n%s", needle, helpText)
		}
	}

	// Verify per-package selection prevents multi-file packages from starving single-file packages.
	var all []astMutant
	for i := 1; i <= 10; i++ {
		all = append(all, astMutant{Pkg: "./sanitize", RelFile: "sanitize/sanitize.go", Line: i})
	}
	for _, f := range []string{"rx/a.go", "rx/b.go", "rx/c.go", "rx/d.go"} {
		for i := 1; i <= 5; i++ {
			all = append(all, astMutant{Pkg: "./rx", RelFile: f, Line: i})
		}
	}
	for _, f := range []string{"h/a.go", "h/b.go"} {
		for i := 1; i <= 5; i++ {
			all = append(all, astMutant{Pkg: "./h", RelFile: f, Line: i})
		}
	}
	for i := 1; i <= 5; i++ {
		all = append(all, astMutant{Pkg: "./router", RelFile: "router/r.go", Line: i})
	}

	picked := selectMutantsPerPackage(all, want, 3)
	if len(picked) != 12 {
		t.Fatalf("selectMutantsPerPackage len = %d, want 12", len(picked))
	}
	counts := make(map[string]int)
	for _, m := range picked {
		counts[m.Pkg]++
	}
	for _, pkg := range want {
		if counts[pkg] != 3 {
			t.Errorf("package %s mutant count = %d, want 3", pkg, counts[pkg])
		}
	}
}

func TestRequiresNewerGoVersion(t *testing.T) {
	if got := parseGoMinorFromRuntime("go1.25.0"); got != 25 {
		t.Fatalf("parseGoMinorFromRuntime(go1.25.0) = %d, want 25", got)
	}
	if got := parseGoMinorFromRuntime("go1.27.3"); got != 27 {
		t.Fatalf("parseGoMinorFromRuntime(go1.27.3) = %d, want 27", got)
	}
	if got := parseGoMinorFromRuntime("devel go1.28-abc123"); got != 28 {
		t.Fatalf("parseGoMinorFromRuntime(devel go1.28-abc123) = %d, want 28", got)
	}

	fwexp127 := "//go:build fwexp && go1.27\n\npackage rx\nfunc (s *Signal[T]) Map[U any]() {}\n"
	if !requiresNewerGoVersion(fwexp127, 25) {
		t.Fatal("expected //go:build fwexp && go1.27 to be skipped on Go 1.25")
	}
	if !requiresNewerGoVersion(fwexp127, 26) {
		t.Fatal("expected //go:build fwexp && go1.27 to be skipped on Go 1.26")
	}
	if requiresNewerGoVersion(fwexp127, 27) {
		t.Fatal("expected //go:build fwexp && go1.27 to be parsed on Go 1.27")
	}
	if requiresNewerGoVersion(fwexp127, 28) {
		t.Fatal("expected //go:build fwexp && go1.27 to be parsed on Go 1.28")
	}

	cases := []struct {
		name    string
		src     string
		goMinor int
		want    bool
	}{
		{"negated go1.27 on 1.25", "//go:build !go1.27\n\npackage rx\n", 25, false},
		{"negated go1.27 on 1.27", "//go:build !go1.27\n\npackage rx\n", 27, false},
		{"fwexp only on 1.25", "//go:build fwexp\n\npackage rx\n", 25, false},
		{"or go1.27 go1.28 on 1.25", "//go:build go1.27 || go1.28\n\npackage rx\n", 25, true},
		{"or go1.27 go1.28 on 1.27", "//go:build go1.27 || go1.28\n\npackage rx\n", 27, false},
		{"negated fwexp and go1.25 on 1.25", "//go:build !fwexp && go1.25\n\npackage rx\n", 25, false},
		{"comment after package ignored", "package rx\n//go:build go1.27\n", 25, false},
		{"no build tag", "package rx\n", 25, false},
	}
	for _, tc := range cases {
		if got := requiresNewerGoVersion(tc.src, tc.goMinor); got != tc.want {
			t.Errorf("%s: requiresNewerGoVersion(..., %d) = %v, want %v", tc.name, tc.goMinor, got, tc.want)
		}
	}
}
