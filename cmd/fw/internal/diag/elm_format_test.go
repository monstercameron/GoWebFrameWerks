package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatElmWithSnippetAndCaret(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "app", "page.go")
	if err := os.MkdirAll(filepath.Dir(srcPath), 0o755); err != nil {
		t.Fatal(err)
	}
	src := strings.Join([]string{
		"package app",
		"func View() {",
		"    h.Div(",
		"        h.Img(h.Src(\"/logo.png\")),",
		"    )",
		"}",
	}, "\n")
	if err := os.WriteFile(srcPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	d := Diagnostic{
		Code:     "FW-A11Y-ALT",
		Severity: "warning",
		File:     "app/page.go",
		Line:     4,
		Col:      9,
		Message:  "<img> element is missing an alt attribute.",
		Hint:     "Add h.Alt(\"...\") describing the image, or h.Alt(\"\") for decorative images.",
	}
	got := FormatElm(d, dir)

	checks := []string{
		"-- WARNING: FW-A11Y-ALT ",
		"app/page.go:4:9",
		"<img> element is missing an alt attribute.",
		"  3 |     h.Div(",
		"  4 |         h.Img(h.Src(\"/logo.png\")),",
		"    |         ^^^^^^^^^^^^^^^^^^^^^^^^^",
		"  5 |     )",
		"Hint:\n  Add h.Alt(\"...\") describing the image, or h.Alt(\"\") for decorative images.",
	}
	for _, want := range checks {
		if !strings.Contains(got, want) {
			t.Errorf("expected output to contain %q\ngot:\n%s", want, got)
		}
	}
}

func TestFormatElmWithTabsAlignsCaret(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "tab.go")
	if err := os.WriteFile(srcPath, []byte("a\n\tb := 1\nc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := Diagnostic{
		Code:     "FW-BUILD-TYPE",
		Severity: "error",
		File:     "tab.go",
		Line:     2,
		Col:      2,
		Message:  "b declared and not used",
	}
	got := FormatElm(d, dir)
	if !strings.Contains(got, "  2 |     b := 1\n    |     ^^^^^^") {
		t.Fatalf("tab caret alignment mismatch:\n%s", got)
	}
}

func TestFormatElmOmitsSnippetSafely(t *testing.T) {
	dir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.go")
	if err := os.WriteFile(outsideFile, []byte("secret line 1\nsecret line 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		d    Diagnostic
		root string
	}{
		{
			name: "missing file",
			d:    Diagnostic{Code: "FW-BUILD-TYPE", Severity: "error", File: "missing.go", Line: 2, Message: "boom", Hint: "fix it"},
			root: dir,
		},
		{
			name: "no file build level diagnostic",
			d:    Diagnostic{Code: "FW-BUILD-LINK", Severity: "error", Message: "linker failed", Hint: "check flags"},
			root: dir,
		},
		{
			name: "path traversal relative",
			d:    Diagnostic{Code: "FW-SEC", Severity: "error", File: "../" + filepath.Base(outsideDir) + "/secret.go", Line: 1, Message: "oops"},
			root: dir,
		},
		{
			name: "path traversal absolute",
			d:    Diagnostic{Code: "FW-SEC", Severity: "error", File: outsideFile, Line: 1, Message: "oops"},
			root: dir,
		},
		{
			name: "empty rootDir",
			d:    Diagnostic{Code: "FW-SEC", Severity: "error", File: outsideFile, Line: 1, Message: "oops"},
			root: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatElm(tc.d, tc.root)
			if strings.Contains(got, "secret line") || strings.Contains(got, " | ") || strings.Contains(got, "^^^") {
				t.Fatalf("case %q leaked snippet:\n%s", tc.name, got)
			}
			if !strings.Contains(got, tc.d.Message) {
				t.Fatalf("case %q missing message:\n%s", tc.name, got)
			}
		})
	}
}

func TestFormatElmRejectsOversizedFile(t *testing.T) {
	dir := t.TempDir()
	bigPath := filepath.Join(dir, "big.go")
	big := make([]byte, maxElmSourceBytes+10)
	for i := range big {
		big[i] = 'a'
	}
	if err := os.WriteFile(bigPath, big, 0o644); err != nil {
		t.Fatal(err)
	}
	got := FormatElm(Diagnostic{Code: "FW-BIG", Severity: "error", File: "big.go", Line: 1, Message: "too big"}, dir)
	if strings.Contains(got, " | ") {
		t.Fatalf("expected snippet to be omitted for oversized file, got:\n%s", got)
	}
}

func TestFormatElmReport(t *testing.T) {
	if got := FormatElmReport(nil, t.TempDir()); got != "" {
		t.Fatalf("expected empty report, got %q", got)
	}
	diags := []Diagnostic{
		{Code: "FW-1", Severity: "error", Message: "first issue"},
		{Code: "FW-2", Severity: "warning", Message: "second issue", Hint: "try this"},
	}
	got := FormatElmReport(diags, "")
	if !strings.Contains(got, "-- ERROR: FW-1 ") || !strings.Contains(got, "-- WARNING: FW-2 ") {
		t.Fatalf("report missing headers:\n%s", got)
	}
	if !strings.Contains(got, "first issue\n\n-- WARNING: FW-2 ") {
		t.Fatalf("report missing separator between diagnostics:\n%s", got)
	}
}
