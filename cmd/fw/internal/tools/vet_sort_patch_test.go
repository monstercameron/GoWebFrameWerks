package tools

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// TestSortSlicePatchCompiles covers issue #172: FW-VET-WASM-REFLECT-SORT attaches
// a patch only when applying it leaves a file that type-checks. The patched
// source is compiled, so a placeholder or a dangling import fails the test.
func TestSortSlicePatchCompiles(t *testing.T) {
	const head = `package order

import (
	"slices"
	"sort"
)

`
	tests := []struct {
		name      string
		body      string
		wantPatch bool
	}{
		{
			name: "ordered ints, sort still used",
			body: `func order(out []int) {
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	sort.Ints(out)
	_ = slices.Index(out, 0)
}
`,
			wantPatch: true,
		},
		{
			name: "ordered strings, sort still used",
			body: `func order(out []string) {
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	sort.Strings(out)
	_ = slices.Index(out, "")
}
`,
			wantPatch: true,
		},
		{
			name: "descending less func gets the hint only",
			body: `func order(out []int) {
	sort.Slice(out, func(i, j int) bool { return out[i] > out[j] })
	sort.Ints(out)
	_ = slices.Index(out, 0)
}
`,
		},
		{
			name: "removing the call would leave sort unused",
			body: `func order(out []int) {
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	_ = slices.Index(out, 0)
}
`,
		},
		{
			name: "less func compares another slice",
			body: `func order(out, other []int) {
	sort.Slice(out, func(i, j int) bool { return other[i] < other[j] })
	sort.Ints(out)
	_ = slices.Index(out, 0)
}
`,
		},
		{
			name: "stable sort gets the hint only",
			body: `func order(out []int) {
	sort.SliceStable(out, func(i, j int) bool { return out[i] < out[j] })
	sort.Ints(out)
	_ = slices.Index(out, 0)
}
`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := head + tc.body
			dir := t.TempDir()
			writeTempGoFile(t, dir, "order/order.go", src)
			res, err := RunPerfVet(dir)
			if err != nil {
				t.Fatalf("RunPerfVet() err = %v", err)
			}
			var patchOld, patchNew string
			hasPatch, found := false, false
			for _, diag := range res.Diagnostics {
				if diag.Code != "FW-VET-WASM-REFLECT-SORT" {
					continue
				}
				found = true
				if diag.Hint == "" {
					t.Error("REFLECT-SORT has no hint")
				}
				if diag.Patch == nil {
					if tc.wantPatch {
						t.Fatalf("no patch, want one: %+v", diag)
					}
					continue
				}
				if !tc.wantPatch {
					t.Fatalf("patch %+v, want the hint only", diag.Patch)
				}
				patchOld, patchNew, hasPatch = diag.Patch.Old, diag.Patch.New, true
			}
			if !found {
				t.Fatal("no FW-VET-WASM-REFLECT-SORT diagnostic")
			}
			if err := typeCheckGoSource(src); err != nil {
				t.Fatalf("original source does not compile: %v", err)
			}
			if !hasPatch {
				return
			}
			if strings.Count(src, patchOld) != 1 {
				t.Fatalf("patch Old %q must occur once in the source", patchOld)
			}
			patched := strings.Replace(src, patchOld, patchNew, 1)
			if !strings.Contains(patched, "slices.Sort(") {
				t.Fatalf("patch New %q is not slices.Sort", patchNew)
			}
			if err := typeCheckGoSource(patched); err != nil {
				t.Fatalf("patched source does not compile: %v\n%s", err, patched)
			}
		})
	}
}

// typeCheckGoSource type-checks one standard-library-only file, which is enough
// to catch a bad generic call, an undefined name or an unused import.
func typeCheckGoSource(src string) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "order.go", src, 0)
	if err != nil {
		return err
	}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	_, err = conf.Check("order", fset, []*ast.File{f}, nil)
	return err
}
