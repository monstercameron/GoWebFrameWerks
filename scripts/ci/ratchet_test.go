//go:build !js || !wasm

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// ratchetRow builds a package row with the given coverage out of 1000 statements.
func ratchetRow(pkg string, covered int64) pkgCoverage {
	return pkgCoverage{Pkg: coverageModulePrefix + pkg, Stmts: 1000, Covered: covered}
}

func TestCheckCoverageRatchet(t *testing.T) {
	tests := []struct {
		name         string
		rows         []pkgCoverage
		baseline     coverageBaseline
		wantFailures []string
		wantRaisable []string
		wantNew      []string
		wantMissing  []string
	}{
		{
			name:     "unchanged coverage passes",
			rows:     []pkgCoverage{ratchetRow("rx", 900)},
			baseline: coverageBaseline{"rx": 90},
		},
		{
			name:     "a drop inside the tolerance passes",
			rows:     []pkgCoverage{ratchetRow("rx", 896)},
			baseline: coverageBaseline{"rx": 90},
		},
		{
			name:     "a drop of exactly the tolerance passes",
			rows:     []pkgCoverage{ratchetRow("rx", 895)},
			baseline: coverageBaseline{"rx": 90},
		},
		{
			name:         "a drop past the tolerance fails",
			rows:         []pkgCoverage{ratchetRow("rx", 894)},
			baseline:     coverageBaseline{"rx": 90},
			wantFailures: []string{"rx dropped to 89.40% from a baseline of 90.00% (tolerance 0.50 points)"},
		},
		{
			name:         "a package under its floor is only held to its baseline",
			rows:         []pkgCoverage{ratchetRow("h", 800)},
			baseline:     coverageBaseline{"h": 80},
			wantFailures: nil,
		},
		{
			name:         "a core package that reached 85 must stay at 85",
			rows:         []pkgCoverage{ratchetRow("h", 849)},
			baseline:     coverageBaseline{"h": 85.2},
			wantFailures: []string{"h is 84.90%, under its 85.0% floor that the baseline of 85.20% had reached"},
		},
		{
			name:         "a security package that reached 95 must stay at 95",
			rows:         []pkgCoverage{ratchetRow("validate", 947)},
			baseline:     coverageBaseline{"validate": 95.1},
			wantFailures: []string{"validate is 94.70%, under its 95.0% floor that the baseline of 95.10% had reached"},
		},
		{
			name:     "a security package at its floor passes",
			rows:     []pkgCoverage{ratchetRow("validate", 950)},
			baseline: coverageBaseline{"validate": 95},
		},
		{
			name:         "a core package under 85 with a baseline at 85 fails",
			rows:         []pkgCoverage{ratchetRow("rx", 849)},
			baseline:     coverageBaseline{"rx": 85},
			wantFailures: []string{"rx is 84.90%, under its 85.0% floor that the baseline of 85.00% had reached"},
		},
		{
			name:         "a package that is not on a floor list has no floor",
			rows:         []pkgCoverage{ratchetRow("web/media", 700)},
			baseline:     coverageBaseline{"web/media": 70},
			wantFailures: nil,
		},
		{
			name:         "improvement is reported as raisable",
			rows:         []pkgCoverage{ratchetRow("rx", 931)},
			baseline:     coverageBaseline{"rx": 90},
			wantRaisable: []string{"rx"},
		},
		{
			name:     "a package missing from the baseline is new, not a failure",
			rows:     []pkgCoverage{ratchetRow("fresh", 10)},
			baseline: coverageBaseline{},
			wantNew:  []string{"fresh"},
		},
		{
			name:        "a baseline package missing from the profile is reported",
			rows:        nil,
			baseline:    coverageBaseline{"gone": 50},
			wantMissing: []string{"gone"},
		},
		{
			name: "failures are sorted by package",
			rows: []pkgCoverage{ratchetRow("rx", 500), ratchetRow("css", 500)},
			baseline: coverageBaseline{
				"rx":  90,
				"css": 90,
			},
			wantFailures: []string{
				"css dropped to 50.00% from a baseline of 90.00% (tolerance 0.50 points)",
				"rx dropped to 50.00% from a baseline of 90.00% (tolerance 0.50 points)",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := checkCoverageRatchet(tc.rows, tc.baseline, 0.5, 85, 95)
			want := coverageRatchetResult{
				Failures: tc.wantFailures,
				Raisable: tc.wantRaisable,
				New:      tc.wantNew,
				Missing:  tc.wantMissing,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestNewCoverageBaselineRoundsDown(t *testing.T) {
	rows := []pkgCoverage{
		{Pkg: coverageModulePrefix + "rx", Stmts: 3, Covered: 2},
		{Pkg: coverageModulePrefix + "css/tw", Stmts: 8, Covered: 8},
	}
	got := newCoverageBaseline(rows)
	want := coverageBaseline{"rx": 66.66, "css/tw": 100}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// A package measured at its own baseline must never fail the ratchet.
	if res := checkCoverageRatchet(rows, got, 0, 85, 95); len(res.Failures) != 0 {
		t.Fatalf("got failures %v, want none for a fresh baseline", res.Failures)
	}
}

func TestCoverageBaselineRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "baseline.json")
	want := coverageBaseline{"rx": 93.25, "a11y": 88, "css/tw": 97.5}
	if err := writeCoverageBaseline(path, want); err != nil {
		t.Fatalf("writeCoverageBaseline: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	if !strings.HasPrefix(string(raw), "{\n  \"a11y\": 88,\n  \"css/tw\": 97.5,\n  \"rx\": 93.25\n}") {
		t.Fatalf("baseline is not sorted, indented JSON:\n%s", raw)
	}
	got, err := loadCoverageBaseline(path)
	if err != nil {
		t.Fatalf("loadCoverageBaseline: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestLoadCoverageBaselineRejectsBadFiles(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		body string
	}{
		{name: "not json", body: "rx: 90"},
		{name: "wrong shape", body: `{"rx": "ninety"}`},
		{name: "over 100", body: `{"rx": 100.5}`},
		{name: "negative", body: `{"rx": -1}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
			writeTestFile(t, path, tc.body)
			if _, err := loadCoverageBaseline(path); err == nil {
				t.Fatal("got nil error, want one")
			}
		})
	}
	if _, err := loadCoverageBaseline(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("got nil error for a missing file, want one")
	}
}

func TestCmdCoverageRatchet(t *testing.T) {
	const mod = coverageModulePrefix
	profile := func(rxCovered, validateCovered int) string {
		var b strings.Builder
		b.WriteString("mode: atomic\n")
		// Each block is 100 statements; the *Covered arguments say how many are hit.
		for i := 0; i < 10; i++ {
			hit := 0
			if i < rxCovered {
				hit = 1
			}
			b.WriteString(mod + "rx/s.go:" + strconv.Itoa(i*2+1) + ".1," + strconv.Itoa(i*2+2) + ".2 100 " + strconv.Itoa(hit) + "\n")
		}
		for i := 0; i < 20; i++ {
			hit := 0
			if i < validateCovered {
				hit = 1
			}
			b.WriteString(mod + "validate/v.go:" + strconv.Itoa(i*2+1) + ".1," + strconv.Itoa(i*2+2) + ".2 50 " + strconv.Itoa(hit) + "\n")
		}
		b.WriteString(mod + "site/s.go:1.1,2.2 100 0\n")
		return b.String()
	}

	dir := t.TempDir()
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(dir, "summary.md"))
	baselinePath := filepath.Join(dir, "baseline.json")
	flags := func(prof string, extra ...string) []string {
		return append([]string{"--profile=" + prof, "--min=0", "--core-min=85", "--security-min=95", "--exclude=site", "--ratchet=" + baselinePath}, extra...)
	}

	good := filepath.Join(dir, "good.out")
	writeTestFile(t, good, profile(9, 19)) // rx 90%, validate 95%

	var out bytes.Buffer
	if err := cmdCoverage(flags(good, "--update-baseline"), &out); err != nil {
		t.Fatalf("--update-baseline: got err %v, want nil\n%s", err, out.String())
	}
	b, err := loadCoverageBaseline(baselinePath)
	if err != nil {
		t.Fatalf("load written baseline: %v", err)
	}
	if want := (coverageBaseline{"rx": 90, "validate": 95}); !reflect.DeepEqual(b, want) {
		t.Fatalf("written baseline got %v, want %v (site is excluded)", b, want)
	}

	out.Reset()
	if err := cmdCoverage(flags(good), &out); err != nil {
		t.Fatalf("ratchet on the profile it was built from: got err %v, want nil\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "coverage ratchet: PASS") {
		t.Fatalf("got output %q, want a ratchet PASS line", out.String())
	}

	// validate falls to 90%: under its 95% floor, which its baseline had reached.
	worse := filepath.Join(dir, "worse.out")
	writeTestFile(t, worse, profile(9, 18))
	out.Reset()
	err = cmdCoverage(flags(worse), &out)
	if err == nil || !strings.Contains(err.Error(), "validate") {
		t.Fatalf("ratchet after a drop: got err %v, want one naming validate\n%s", err, out.String())
	}

	// The old absolute floors are not applied in ratchet mode: a package that was
	// below its floor at baseline time only has to hold its baseline.
	low := filepath.Join(dir, "low.out")
	writeTestFile(t, low, profile(5, 19))
	writeTestFile(t, baselinePath, `{"rx": 50, "validate": 95}`)
	out.Reset()
	if err := cmdCoverage(flags(low), &out); err != nil {
		t.Fatalf("rx at its low baseline: got err %v, want nil\n%s", err, out.String())
	}

	out.Reset()
	if err := cmdCoverage([]string{"--profile=" + good, "--update-baseline"}, &out); err == nil {
		t.Fatal("--update-baseline without --ratchet: got nil, want error")
	}
}

func TestCmdCoverageAlsoCovered(t *testing.T) {
	const mod = coverageModulePrefix
	dir := t.TempDir()
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(dir, "summary.md"))
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		writeTestFile(t, p, body)
		return p
	}
	// h has two blocks of one statement each; the default build runs one.
	primary := write("default.out", "mode: atomic\n"+mod+"h/a.go:1.1,2.2 1 1\n"+mod+"h/a.go:3.1,4.2 1 0\n")
	// The tagged build runs the other, and has a block the default build lacks.
	tagged := write("tagged.out", "mode: set\n"+mod+"h/a.go:3.1,4.2 1 1\n"+mod+"h/a_fwdev.go:1.1,2.2 8 0\n")
	idle := write("idle.out", "mode: set\n"+mod+"h/a.go:3.1,4.2 1 0\n")
	broken := write("broken.out", "mode: set\nnot a profile line\n")

	for _, tc := range []struct {
		name    string
		also    string
		want    string
		wantErr string
	}{
		{name: "default build alone", also: "", want: "50.0%"},
		{name: "a block either build ran is covered", also: tagged, want: "100.0%"},
		{name: "several profiles", also: idle + "," + tagged, want: "100.0%"},
		{name: "a profile that ran nothing more", also: idle, want: "50.0%"},
		{name: "missing file", also: filepath.Join(dir, "none.out"), wantErr: "read --also-covered profile"},
		{name: "malformed file", also: broken, wantErr: "malformed coverage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := cmdCoverage([]string{"--profile=" + primary, "--min=0", "--also-covered=" + tc.also}, &out)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got err %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("got err %v, want nil\n%s", err, out.String())
			}
			// Always two statements: the block only the tagged build has is not counted.
			total := regexp.MustCompile(`TOTAL\s+2\s+\d\s+` + regexp.QuoteMeta(tc.want))
			if !total.MatchString(out.String()) {
				t.Fatalf("got output\n%s\nwant %s of 2 statements", out.String(), tc.want)
			}
		})
	}
}
