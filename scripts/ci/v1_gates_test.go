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
