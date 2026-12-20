package tools

import (
	"strings"
	"testing"
)

func TestVetTWClassResolution(t *testing.T) {
	const header = `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
)

`
	tests := []struct {
		name        string
		body        string
		wantInvalid []string // tokens expected in FW-VET-TW-CLASS messages, in order
		wantDynamic int
	}{
		{
			name:        "package_const_invalid",
			body:        "const card = \"flex border-q-4\"\nfunc A() { _ = tw.Class(card) }",
			wantInvalid: []string{"border-q-4"},
		},
		{
			name: "package_const_valid",
			body: "const card = \"flex border-b-2 p-4\"\nfunc A() { _ = tw.Class(card) }",
		},
		{
			name:        "grouped_typed_const_and_concat",
			body:        "const (\n\tbase string = \"flex \"\n\textra = base + \"border-q\"\n)\nfunc A() { _ = tw.Class(extra) }",
			wantInvalid: []string{"border-q"},
		},
		{
			name:        "const_concatenated_with_literal",
			body:        "const base = \"flex \"\nfunc A() { _ = tw.Class(base + \"bogus-thing\") }",
			wantInvalid: []string{"bogus-thing"},
		},
		{
			name:        "function_local_const",
			body:        "func A() {\n\tconst c = \"border-q-4\"\n\t_ = tw.Class(c)\n}",
			wantInvalid: []string{"border-q-4"},
		},
		{
			name:        "local_assigned_once",
			body:        "func A() {\n\tcls := \"flex border-q-red-500\"\n\t_ = tw.Class(cls)\n}",
			wantInvalid: []string{"border-q-red-500"},
		},
		{
			name:        "local_var_decl_assigned_once_and_chain",
			body:        "func A() {\n\tvar a = \"flex \"\n\tb := a + \"border-q-4\"\n\t_ = tw.Class(b)\n}",
			wantInvalid: []string{"border-q-4"},
		},
		{
			name: "local_valid",
			body: "func A() {\n\tcls := \"flex p-4\"\n\t_ = tw.Class(cls)\n}",
		},
		{
			name:        "parse_and_validate_class_list",
			body:        "const bad = \"border-q-4\"\nfunc A() {\n\t_, _ = tw.Parse(bad)\n\t_ = tw.ValidateClassList(bad)\n\t_ = tw.Parse\n}",
			wantInvalid: []string{"border-q-4", "border-q-4"},
		},
		{
			name:        "class_when_resolves_second_argument",
			body:        "const bad = \"border-q\"\nfunc A(on func() bool) { _ = tw.ClassWhen(on, bad) }",
			wantInvalid: []string{"border-q"},
		},
		{
			name:        "local_in_closure_of_same_function",
			body:        "func A() {\n\tcls := \"border-q-4\"\n\tf := func() { _ = tw.Class(cls) }\n\tf()\n}",
			wantInvalid: []string{"border-q-4"},
		},
		{
			name:        "reassigned_local_is_dynamic",
			body:        "func A(x bool) {\n\tcls := \"flex\"\n\tif x {\n\t\tcls = \"border-q-4\"\n\t}\n\t_ = tw.Class(cls)\n}",
			wantDynamic: 1,
		},
		{
			name:        "appended_local_is_dynamic",
			body:        "func A() {\n\tcls := \"flex\"\n\tcls += \" border-q-4\"\n\t_ = tw.Class(cls)\n}",
			wantDynamic: 1,
		},
		{
			name:        "address_taken_local_is_dynamic",
			body:        "func A() {\n\tcls := \"border-q-4\"\n\tp := &cls\n\t*p = \"flex\"\n\t_ = tw.Class(cls)\n}",
			wantDynamic: 1,
		},
		{
			name:        "reassigned_in_closure_is_dynamic",
			body:        "func A() {\n\tcls := \"border-q-4\"\n\tf := func() { cls = \"flex\" }\n\tf()\n\t_ = tw.Class(cls)\n}",
			wantDynamic: 1,
		},
		{
			name:        "parameter_is_dynamic",
			body:        "func A(cls string) { _ = tw.Class(cls) }",
			wantDynamic: 1,
		},
		{
			name:        "local_shadows_package_const",
			body:        "const card = \"border-q-4\"\nfunc A(card string) { _ = tw.Class(card) }",
			wantDynamic: 1,
		},
		{
			name:        "redeclared_in_nested_scope_is_dynamic",
			body:        "func A(x bool) {\n\tcls := \"flex\"\n\tif x {\n\t\tcls := \"border-q-4\"\n\t\t_ = cls\n\t}\n\t_ = tw.Class(cls)\n}",
			wantDynamic: 1,
		},
		{
			name:        "range_variable_is_dynamic",
			body:        "func A(l []string) {\n\tfor _, c := range l {\n\t\t_ = tw.Class(c)\n\t}\n}",
			wantDynamic: 1,
		},
		{
			name:        "iota_const_is_dynamic",
			body:        "const (\n\ta = iota\n\tb\n)\nfunc A() { _ = tw.Class(b) }",
			wantDynamic: 1,
		},
		{
			name:        "const_cycle_is_dynamic",
			body:        "const a = b\nconst b = a\nfunc A() { _ = tw.Class(a) }",
			wantDynamic: 1,
		},
		{
			name:        "other_package_const_is_dynamic",
			body:        "func A() { _ = tw.Class(styles.Card) }",
			wantDynamic: 1,
		},
		{
			name:        "partially_dynamic_concat_is_dynamic",
			body:        "func A(extra string) { _ = tw.Class(\"flex border-q-4 \" + extra) }",
			wantDynamic: 1,
		},
		{
			name:        "one_dynamic_diagnostic_per_call_site",
			body:        "func A(a, b string) { _ = tw.Class(a); _ = tw.ClassWhen(nil, b) }",
			wantDynamic: 2,
		},
		{
			name:        "literal_still_checked",
			body:        "func A() { _ = tw.Class(\"flex border-q-4\") }",
			wantInvalid: []string{"border-q-4"},
		},
		{
			name: "no_class_argument_is_ignored",
			body: "func A() { _ = tw.Class() }",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTempGoFile(t, dir, "ui/tw.go", header+tc.body+"\n")
			res, err := RunVet(dir)
			if err != nil {
				t.Fatalf("RunVet() err = %v", err)
			}
			var gotInvalid []string
			gotDynamic := 0
			for _, d := range res.Diagnostics {
				switch d.Code {
				case "FW-VET-TW-CLASS":
					gotInvalid = append(gotInvalid, d.Message)
					if d.Severity != "error" {
						t.Errorf("got severity %q for TW-CLASS, want error", d.Severity)
					}
				case "FW-VET-TW-DYNAMIC":
					gotDynamic++
					if d.Severity != "info" || d.File != "ui/tw.go" || d.Line <= 0 {
						t.Errorf("invalid TW-DYNAMIC diagnostic: %+v", d)
					}
					if !strings.Contains(d.Message, "not statically checkable") {
						t.Errorf("got message %q, want it to say the list is not statically checkable", d.Message)
					}
				}
			}
			if len(gotInvalid) != len(tc.wantInvalid) {
				t.Fatalf("got %d TW-CLASS diagnostics %q, want %d %q", len(gotInvalid), gotInvalid, len(tc.wantInvalid), tc.wantInvalid)
			}
			for i, tok := range tc.wantInvalid {
				if !strings.Contains(gotInvalid[i], `"`+tok+`"`) {
					t.Errorf("diagnostic %d = %q, want token %q", i, gotInvalid[i], tok)
				}
			}
			if gotDynamic != tc.wantDynamic {
				t.Errorf("got %d TW-DYNAMIC diagnostics, want %d: %+v", gotDynamic, tc.wantDynamic, res.Diagnostics)
			}
		})
	}

	t.Run("constant_in_another_file_is_not_resolved", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/consts.go", "package ui\n\nconst sharedCard = \"border-q-4\"\n")
		writeTempGoFile(t, dir, "ui/use.go", header+"func A() { _ = tw.Class(sharedCard) }\n")
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TW-CLASS"); got != 0 {
			t.Errorf("got %d TW-CLASS, want 0 (same-file resolution only)", got)
		}
		if got := countCode(res, "FW-VET-TW-DYNAMIC"); got != 1 {
			t.Errorf("got %d TW-DYNAMIC, want 1: %+v", got, res.Diagnostics)
		}
	})

	t.Run("run_tw_vet_never_reports_dynamic", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/tw.go", header+"func A(cls string) { _ = tw.Class(cls) }\n")
		res, err := RunTWVet(dir)
		if err != nil {
			t.Fatalf("RunTWVet() err = %v", err)
		}
		if len(res.Diagnostics) != 0 {
			t.Fatalf("got %+v, want none: fw build and fw dev fail on any RunTWVet diagnostic", res.Diagnostics)
		}
	})

	t.Run("resolved_identifier_gets_no_patch_literal_does", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/tw.go", header+"const c = \"flx\"\nfunc A() { _ = tw.Class(c); _ = tw.Class(\"flx\") }\n")
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		var patches []bool
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-TW-CLASS" {
				patches = append(patches, d.Patch != nil)
			}
		}
		if len(patches) != 2 || patches[0] || !patches[1] {
			t.Fatalf("got patch presence %v, want [false true]: %+v", patches, res.Diagnostics)
		}
	})
}
