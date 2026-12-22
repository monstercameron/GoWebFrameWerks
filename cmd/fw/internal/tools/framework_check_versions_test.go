package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCheckProject writes a go.mod and an optional main.go that imports the
// given packages, then returns the project directory.
func writeCheckProject(t *testing.T, goMod string, imports ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	var src strings.Builder
	src.WriteString("package app\n\nimport (\n")
	for _, p := range imports {
		src.WriteString("\t_ \"" + p + "\"\n")
	}
	src.WriteString(")\n")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func diagCodes(got FrameworkCheck) []string {
	var codes []string
	for _, d := range got.Diagnostics {
		codes = append(codes, d.Code)
	}
	return codes
}

func TestInspectFrameworkModuleVersions(t *testing.T) {
	const sqlPath = wireProviders + "sql"
	testCases := []struct {
		name    string
		goMod   string
		imports []string
		want    []string
	}{
		{
			name:    "published Wire and framework that meets its minimum",
			goMod:   "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.19.0\n\tgithub.com/monstercameron/GoWebFrameWire v0.3.0\n\tgithub.com/monstercameron/GoWebFrameWire/providers/sql v0.3.0\n)\n",
			imports: []string{sqlPath + "/postgres"},
		},
		{
			name:  "framework older than the Wire minimum",
			goMod: "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.17.0\n\tgithub.com/monstercameron/GoWebFrameWire v0.3.0\n)\n",
			want:  []string{"FW-CHECK-VERSION"},
		},
		{
			name:  "framework pinned to a dirty stamp",
			goMod: "module example.com/app\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.19.1-0.20261221120000-abcdef123456+dirty\n",
			want:  []string{"FW-CHECK-VERSION"},
		},
		{
			name:  "Wire pinned to a pseudo-version",
			goMod: "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.19.0\n\tgithub.com/monstercameron/GoWebFrameWire v0.3.1-0.20261222010120-973cad685f13\n)\n",
			want:  []string{"FW-CHECK-VERSION"},
		},
		{
			name:    "provider imported without its module",
			goMod:   "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.19.0\n\tgithub.com/monstercameron/GoWebFrameWire v0.3.0\n)\n",
			imports: []string{sqlPath + "/postgres"},
			want:    []string{"FW-CHECK-PROVIDER"},
		},
		{
			name:    "provider at a different release than Wire",
			goMod:   "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.19.0\n\tgithub.com/monstercameron/GoWebFrameWire v0.3.0\n\tgithub.com/monstercameron/GoWebFrameWire/providers/sql v0.2.0\n)\n",
			imports: []string{sqlPath},
			want:    []string{"FW-CHECK-VERSION"},
		},
		{
			name:  "local checkout replaces the framework and keeps its pseudo-version",
			goMod: "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.19.1-0.20261221120000-abcdef123456\n\tgithub.com/monstercameron/GoWebFrameWire v0.3.0\n)\n\nreplace github.com/monstercameron/GoWebFrameWerks => ../GoWebFrameWerks\n",
		},
		{
			name:  "Wire release missing from the minimum table is not compared",
			goMod: "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.10.0\n\tgithub.com/monstercameron/GoWebFrameWire v0.9.0\n)\n",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := inspectFramework(writeCheckProject(t, tc.goMod, tc.imports...))
			if strings.Join(diagCodes(got), ",") != strings.Join(tc.want, ",") {
				t.Fatalf("diagnostics got %v, want %v: %+v", diagCodes(got), tc.want, got.Diagnostics)
			}
		})
	}
}

func TestInspectFrameworkReportsWireVersion(t *testing.T) {
	got := inspectFramework(writeCheckProject(t, "module example.com/app\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v1.19.0\n\tgithub.com/monstercameron/GoWebFrameWire v0.3.0\n)\n"))
	if got.Wire != "v0.3.0" || got.Version != "v1.19.0" {
		t.Fatalf("got wire %q framework %q, want v0.3.0 and v1.19.0", got.Wire, got.Version)
	}
	if len(got.Diagnostics) != 0 {
		t.Fatalf("valid requirements produced diagnostics: %+v", got.Diagnostics)
	}
}

func TestSemverLess(t *testing.T) {
	testCases := []struct {
		a, b string
		want bool
	}{
		{"v1.17.0", "v1.18.0", true},
		{"v1.18.0", "v1.18.0", false},
		{"v1.19.0", "v1.18.0", false},
		{"v2.0.0", "v1.99.9", false},
		{"v1.18.0-rc.1", "v1.18.0", false},
		{"v1.18", "v1.18.0", false},
		{"v1.18.0+dirty", "v1.18.1", true},
	}
	for _, tc := range testCases {
		if got := semverLess(tc.a, tc.b); got != tc.want {
			t.Errorf("semverLess(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseGoModRequiresBlockAndReplace(t *testing.T) {
	requires, replaced := parseGoModRequires("module m\n\nrequire (\n\tgithub.com/a/b v1.2.3 // indirect\n)\n\nreplace (\n\tgithub.com/c/d => ../d\n)\n")
	if requires["github.com/a/b"] != "v1.2.3" {
		t.Fatalf("block require got %v", requires)
	}
	if !replaced["github.com/c/d"] {
		t.Fatalf("block replace got %v", replaced)
	}
}
