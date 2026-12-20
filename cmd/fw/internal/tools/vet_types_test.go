package tools

import (
	"path/filepath"
	"testing"
)

func vetNilFindings(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	dir := writeTypedFixture(t, "package main\n\nfunc main() {}\n")
	for name, src := range files {
		writeTestFile(t, filepath.Join(dir, name), src)
	}
	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet: %v", err)
	}
	got := map[string]string{}
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-GET-NIL" {
			got[d.File] = d.Severity
		}
	}
	return got
}

const vetNilTypes = `package main

import "github.com/monstercameron/GoWebFrameWerks/rx"

type Model struct{ List *rx.KeyedList[int, string] }

type Plain struct{}

func (Plain) At(track any, i int) int { return i }
`

func TestVetNilTrackResolvesTypes(t *testing.T) {
	t.Run("field_typed_in_other_file_without_rx_import", func(t *testing.T) {
		got := vetNilFindings(t, map[string]string{
			"types.go": vetNilTypes,
			"view.go":  "package main\n\nfunc read(m *Model) { m.List.At(nil, 0) }\n",
		})
		if got["view.go"] != "error" {
			t.Fatalf("got %v, want error in view.go", got)
		}
	})
	t.Run("application_type_with_same_method", func(t *testing.T) {
		got := vetNilFindings(t, map[string]string{
			"types.go": vetNilTypes,
			"view.go":  "package main\n\nfunc read(p Plain) { p.At(nil, 0) }\n",
		})
		if len(got) != 0 {
			t.Fatalf("got %v, want no findings", got)
		}
	})
	t.Run("wasm_file", func(t *testing.T) {
		got := vetNilFindings(t, map[string]string{
			"types.go":   vetNilTypes,
			"ui_wasm.go": "//go:build js && wasm\n\npackage main\n\nfunc read(m *Model) { m.List.At(nil, 0) }\n",
		})
		if got["ui_wasm.go"] != "error" {
			t.Fatalf("got %v, want error in ui_wasm.go", got)
		}
	})
}

func TestLoadVetTypesSkippedWithoutCandidates(t *testing.T) {
	src := "package main\n\nfunc f(m map[int]int) int { return len(m) + m[0] }\nfunc g(p interface{ Get(x any) int }) int { return p.Get(1) }\n"
	fset, f := parseVetSnippet(t, "a.go", src)
	if vt := loadVetTypes(fset, []vetFile{{abs: "a.go", rel: "a.go", f: f}}); vt != nil {
		t.Fatalf("got type info, want none when no call has a nil tracked-read argument")
	}
	fset, f = parseVetSnippet(t, "b.go", "package main\n\nfunc g(p interface{ Get(x any) int }) int { return p.Get(nil) }\n")
	if !hasNilTrackCandidate(f) {
		t.Fatalf("got no candidate, want one for Get(nil)")
	}
	_ = fset
}
