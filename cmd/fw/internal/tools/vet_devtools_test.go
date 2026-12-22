package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVetFlagsDevtoolsCallsInTestFiles(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/app\n\ngo 1.25\n")
	write("helper_test.go", `package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
)

func TestHelper(t *testing.T) {
	devtools.Break("in.test", devtools.Int("n", 1))
	devtools.Probe("in.test")
}
`)
	write("clean_test.go", `package app

import "testing"

func TestClean(t *testing.T) {}
`)
	write("prod.go", `package app

import "github.com/monstercameron/GoWebFrameWerks/devtools"

func Handle() { devtools.Break("handler") }
`)

	res, err := RunVet(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-DEVTOOLS-TEST" {
			got = append(got, d.File)
			if d.Severity != "error" || d.Line == 0 || d.Hint == "" {
				t.Fatalf("incomplete diagnostic: %+v", d)
			}
		}
	}
	if len(got) != 2 {
		t.Fatalf("want 2 FW-VET-DEVTOOLS-TEST findings (Break and Probe in helper_test.go), got %d: %v", len(got), got)
	}
	for _, f := range got {
		if f != "helper_test.go" {
			t.Fatalf("finding in %q, want helper_test.go only (prod.go and clean_test.go must not be flagged)", f)
		}
	}
}
