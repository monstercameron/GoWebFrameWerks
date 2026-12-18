//go:build !js || !wasm

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAPISemVer(t *testing.T) {
	valid := []struct {
		raw  string
		want apiSemVer
	}{
		{"1.2.3", apiSemVer{1, 2, 3}},
		{"v1.2.3", apiSemVer{1, 2, 3}},
		{"V2.0.0", apiSemVer{2, 0, 0}},
		{"v1.4.0-rc.1", apiSemVer{1, 4, 0}},
		{"1.0.1+build.7", apiSemVer{1, 0, 1}},
		{"0.0.0", apiSemVer{0, 0, 0}},
	}
	for _, tc := range valid {
		got, err := parseAPISemVer(tc.raw)
		if err != nil {
			t.Errorf("parseAPISemVer(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseAPISemVer(%q) = %+v, want %+v", tc.raw, got, tc.want)
		}
	}

	invalid := []string{"", "1.2", "v1.2.3.4", "v01.2.3", "v1.02.3", "v1.2.03", "vx.y.z", "1.-2.3"}
	for _, raw := range invalid {
		if got, err := parseAPISemVer(raw); err == nil {
			t.Errorf("parseAPISemVer(%q) = %+v, want error", raw, got)
		}
	}
}

func TestEnforceTier1SemVer(t *testing.T) {
	base := apiSemVer{1, 2, 0}

	t.Run("patch allows identical API only", func(t *testing.T) {
		var out bytes.Buffer
		if err := enforceTier1SemVer(base, apiSemVer{1, 2, 1}, nil, nil, &out); err != nil {
			t.Fatalf("patch with no changes failed: %v\n%s", err, out.String())
		}
		for _, want := range []string{"bump: PATCH", "Breaking", "Additive", "no (requires MAJOR)", "no (requires MINOR+)"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("summary table missing %q:\n%s", want, out.String())
			}
		}
	})

	t.Run("patch blocks additive Tier-1 symbols with Elm-style message", func(t *testing.T) {
		var out bytes.Buffer
		err := enforceTier1SemVer(base, apiSemVer{1, 2, 1}, nil, []string{"./h: ADDED func NewWidget"}, &out)
		if err == nil {
			t.Fatalf("expected error for additive symbol on patch bump")
		}
		msg := err.Error()
		for _, want := range []string{
			"-- API ADDITIVE CHANGE (MINOR bump required)",
			"./h: ADDED func NewWidget",
			"v1.3.0 (MINOR)",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("error missing %q:\n%s", want, msg)
			}
		}
	})

	t.Run("patch blocks breaking Tier-1 symbols with Elm-style message", func(t *testing.T) {
		var out bytes.Buffer
		err := enforceTier1SemVer(base, apiSemVer{1, 2, 1}, []string{"./rx: REMOVED func OldHook"}, nil, &out)
		if err == nil {
			t.Fatalf("expected error for breaking symbol on patch bump")
		}
		msg := err.Error()
		for _, want := range []string{
			"-- API BREAKING CHANGE (MAJOR bump required)",
			"./rx: REMOVED func OldHook",
			"v2.0.0 (MAJOR)",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("error missing %q:\n%s", want, msg)
			}
		}
	})

	t.Run("minor allows additive but blocks breaking", func(t *testing.T) {
		var out bytes.Buffer
		if err := enforceTier1SemVer(base, apiSemVer{1, 3, 0}, nil, []string{"./h: ADDED func NewWidget"}, &out); err != nil {
			t.Fatalf("minor should allow additive change, got: %v", err)
		}
		if !strings.Contains(out.String(), "yes (MINOR)") {
			t.Errorf("summary table missing yes (MINOR):\n%s", out.String())
		}

		out.Reset()
		err := enforceTier1SemVer(base, apiSemVer{1, 3, 0}, []string{"./h: CHANGED func Div"}, []string{"./h: ADDED func NewWidget"}, &out)
		if err == nil {
			t.Fatalf("minor must reject breaking change")
		}
		if !strings.Contains(err.Error(), "BREAKING CHANGE") || !strings.Contains(err.Error(), "./h: CHANGED func Div") {
			t.Errorf("unexpected minor breaking error:\n%s", err.Error())
		}
		if strings.Contains(err.Error(), "ADDITIVE CHANGE") {
			t.Errorf("minor should not report additive change as error:\n%s", err.Error())
		}
	})

	t.Run("major allows both breaking and additive", func(t *testing.T) {
		var out bytes.Buffer
		if err := enforceTier1SemVer(base, apiSemVer{2, 0, 0}, []string{"./h: REMOVED func Legacy"}, []string{"./h: ADDED func Modern"}, &out); err != nil {
			t.Fatalf("major should allow breaking and additive changes, got: %v", err)
		}
		for _, want := range []string{"bump: MAJOR", "yes (MAJOR)"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("summary table missing %q:\n%s", want, out.String())
			}
		}
	})

	t.Run("downgrade rejected", func(t *testing.T) {
		var out bytes.Buffer
		if err := enforceTier1SemVer(base, apiSemVer{1, 1, 9}, nil, nil, &out); err == nil || !strings.Contains(err.Error(), "DOWNGRADE") {
			t.Fatalf("expected DOWNGRADE error, got: %v", err)
		}
	})
}

func TestRunAPIDiffEnforceTier1CLI(t *testing.T) {
	baseSrc := `package pkg

func Keep() int { return 1 }
func RemoveMe() {}
`
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), baseSrc)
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

	// 1. Additive change: blocked on patch, allowed on minor.
	writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), baseSrc+"\nfunc Added() {}\n")
	out.Reset()
	err := runAPIDiffTo([]string{
		"--root=" + dir,
		"--packages=./pkg",
		"--snapshot=" + snapPath,
		"--enforce-tier1",
		"--base-version=v1.2.0",
		"--release-version=v1.2.1",
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "MINOR bump required") || !strings.Contains(err.Error(), "ADDED func Added") {
		t.Fatalf("patch additive CLI = %v\n%s", err, out.String())
	}

	out.Reset()
	if err := runAPIDiffTo([]string{
		"--root=" + dir,
		"--packages=./pkg",
		"--snapshot=" + snapPath,
		"--enforce-tier1",
		"--base-version=v1.2.0",
		"--release-version=v1.3.0",
	}, &out); err != nil {
		t.Fatalf("minor additive CLI failed: %v\n%s", err, out.String())
	}

	// 2. Breaking change: blocked on minor, allowed on major.
	writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), "package pkg\nfunc Keep() int { return 1 }\n")
	out.Reset()
	err = runAPIDiffTo([]string{
		"--root=" + dir,
		"--packages=./pkg",
		"--snapshot=" + snapPath,
		"--enforce-tier1",
		"--base-version=v1.2.0",
		"--release-version=v1.3.0",
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "MAJOR bump required") || !strings.Contains(err.Error(), "REMOVED func RemoveMe") {
		t.Fatalf("minor breaking CLI = %v\n%s", err, out.String())
	}

	out.Reset()
	if err := runAPIDiffTo([]string{
		"--root=" + dir,
		"--packages=./pkg",
		"--snapshot=" + snapPath,
		"--enforce-tier1",
		"--base-version=v1.2.0",
		"--release-version=v2.0.0",
	}, &out); err != nil {
		t.Fatalf("major breaking CLI failed: %v\n%s", err, out.String())
	}

	// 3. Falls back to <root>/VERSION when --release-version is omitted.
	writeTestFile(t, filepath.Join(dir, "VERSION"), "1.2.1\n")
	writeTestFile(t, filepath.Join(dir, "pkg", "api.go"), baseSrc+"\nfunc AddedViaFile() {}\n")
	out.Reset()
	err = runAPIDiffTo([]string{
		"--root=" + dir,
		"--packages=./pkg",
		"--snapshot=" + snapPath,
		"--enforce-tier1",
		"--base-version=v1.2.0",
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "v1.2.1") || !strings.Contains(err.Error(), "ADDED func AddedViaFile") {
		t.Fatalf("VERSION fallback CLI = %v\n%s", err, out.String())
	}
}
