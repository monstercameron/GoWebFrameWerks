package tools

import (
	"go/build/constraint"
	"testing"
)

// TestServerBuildable covers issue #172: a file that can never build for the
// server is skipped, and a file that some server build includes is kept.
func TestServerBuildable(t *testing.T) {
	tests := []struct {
		name string
		file string
		src  string
		want bool
	}{
		{name: "js and wasm tag", file: "ui/section.go", src: "//go:build js && wasm\n\npackage ui\n", want: false},
		{name: "wasm tag alone", file: "ui/section.go", src: "//go:build wasm\n\npackage ui\n", want: false},
		{name: "js and linux tag", file: "ui/section.go", src: "//go:build js && linux\n\npackage ui\n", want: false},
		{name: "js or linux keeps linux", file: "ui/section.go", src: "//go:build js || linux\n\npackage ui\n", want: true},
		{name: "not js and wasm", file: "ui/section.go", src: "//go:build !(js && wasm)\n\npackage ui\n", want: true},
		{name: "not js", file: "ui/section.go", src: "//go:build !js\n\npackage ui\n", want: true},
		{name: "unconstrained", file: "ui/section.go", src: "package ui\n", want: true},
		{name: "wasm suffix", file: "ui/section_wasm.go", src: "package ui\n", want: false},
		{name: "js suffix", file: "ui/section_js.go", src: "package ui\n", want: false},
		{name: "js suffix with test", file: "ui/section_js_test.go", src: "package ui\n", want: false},
		{name: "wasm suffix with linux", file: "ui/section_wasm_linux.go", src: "package ui\n", want: true},
		{name: "linux suffix", file: "ui/section_linux.go", src: "package ui\n", want: true},
		{name: "js word without underscore", file: "ui/js.go", src: "package ui\n", want: true},
		{name: "unparseable constraint is kept", file: "ui/section.go", src: "//go:build js &&\n\npackage ui\n", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := serverBuildable(tc.file, []byte(tc.src)); got != tc.want {
				t.Errorf("serverBuildable(%q) got %v, want %v", tc.file, got, tc.want)
			}
		})
	}
}

// TestConstraintAllowsServerEvaluatesExpressions checks the boolean core apart
// from the file-name rule.
func TestConstraintAllowsServerEvaluatesExpressions(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"js && wasm", false},
		{"js && linux", false},
		{"js || linux", true},
		{"linux && !linux", false},
		{"!js || wasm", true},
		{"(js || wasm) && amd64", false},
	} {
		expr, err := constraint.Parse("//go:build " + tc.expr)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.expr, err)
		}
		if got := constraintAllowsServer(expr); got != tc.want {
			t.Errorf("constraintAllowsServer(%q) got %v, want %v", tc.expr, got, tc.want)
		}
	}
}

// TestGlobalSignalRespectsBuildTags runs the whole vet over a package that
// splits a browser-only signal from a server stand-in, the fix the hint names.
func TestGlobalSignalRespectsBuildTags(t *testing.T) {
	dir := t.TempDir()
	const decl = `package ui

import "github.com/monstercameron/GoWebFrameWerks/rx"

var section = rx.New("")
`
	writeTempGoFile(t, dir, "ui/section_wasm.go", "//go:build js && wasm\n\n"+decl)
	writeTempGoFile(t, dir, "ui/browser_only.go", "//go:build js && wasm\n\n"+decl)
	writeTempGoFile(t, dir, "ui/either_tag.go", "//go:build js || linux\n\n"+decl)
	writeTempGoFile(t, dir, "ui/shared_section.go", decl)

	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet() err = %v", err)
	}
	var files []string
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-GLOBAL-SIGNAL" {
			files = append(files, d.File)
		}
	}
	want := map[string]bool{"ui/either_tag.go": true, "ui/shared_section.go": true}
	if len(files) != len(want) {
		t.Fatalf("FW-VET-GLOBAL-SIGNAL files got %v, want the server-buildable ones", files)
	}
	for _, f := range files {
		if !want[f] {
			t.Errorf("FW-VET-GLOBAL-SIGNAL fired on %s, which cannot build for the server", f)
		}
	}
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-GLOBAL-SIGNAL" && !containsWord(d.Hint, "build tag") {
			t.Errorf("hint %q does not mention the build-tag split", d.Hint)
		}
	}
}

func containsWord(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
