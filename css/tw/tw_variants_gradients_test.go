package tw_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
)

func TestAriaVariantsNamedAndStacked(t *testing.T) {
	namedCases := []struct {
		variant string
		wantSel string
	}{
		{"aria-expanded", `[aria-expanded="true"]`},
		{"aria-selected", `[aria-selected="true"]`},
		{"aria-disabled", `[aria-disabled="true"]`},
		{"aria-checked", `[aria-checked="true"]`},
		{"aria-current", `[aria-current="page"]`},
		{"aria-pressed", `[aria-pressed="true"]`},
		{"aria-busy", `[aria-busy="true"]`},
		{"aria-hidden", `[aria-hidden="true"]`},
		{"aria-readonly", `[aria-readonly="true"]`},
		{"aria-required", `[aria-required="true"]`},
		{"aria-invalid", `[aria-invalid="true"]`},
	}

	for _, tc := range namedCases {
		tok := tc.variant + ":opacity-50"
		if bad := tw.ValidateClassList(tok); len(bad) != 0 {
			t.Errorf("ValidateClassList(%q) = %v, want nil", tok, bad)
		}
		rules, err := tw.Parse(tok)
		if err != nil {
			t.Fatalf("Parse(%q) unexpected error: %v", tok, err)
		}
		cls, out, _ := sheetCSS(t, tw.Use(rules...))
		assertContains(t, out, "fw-base-state|."+cls+tc.wantSel+"{opacity:0.5}")
	}

	// Arbitrary aria-[...] variants.
	arbCases := []struct {
		tok     string
		wantSel string
		wantVal string
	}{
		{`aria-[sort=ascending]:font-bold`, `[aria-sort="ascending"]`, `font-weight:700`},
		{`aria-[current=step]:underline`, `[aria-current="step"]`, `text-decoration:underline`},
		{`aria-[haspopup]:cursor-pointer`, `[aria-haspopup]`, `cursor:pointer`},
		{`aria-[sort="descending"]:italic`, `[aria-sort="descending"]`, `font-style:italic`},
	}
	for _, tc := range arbCases {
		if bad := tw.ValidateClassList(tc.tok); len(bad) != 0 {
			t.Errorf("ValidateClassList(%q) = %v, want nil", tc.tok, bad)
		}
		cls, out, _ := sheetCSS(t, tw.Class(tc.tok))
		assertContains(t, out, "fw-base-state|."+cls+tc.wantSel+"{"+tc.wantVal+"}")
	}

	// Stacked combinations with breakpoint, state, dark, and disabled modifiers.
	combo := "hover:aria-expanded:bg-slate-100 md:aria-selected:font-semibold aria-disabled:opacity-50 dark:md:hover:aria-checked:text-white aria-current:underline disabled:aria-invalid:border-rose-500"
	if bad := tw.ValidateClassList(combo); len(bad) != 0 {
		t.Fatalf("ValidateClassList(%q) = %v, want nil", combo, bad)
	}
	cls, out, _ := sheetCSS(t, tw.Class(combo))
	assertContains(t, out, "fw-base-state|."+cls+`:hover[aria-expanded="true"]{background-color:#f1f5f9}`)
	assertContains(t, out, "fw-base-state|@media (min-width: 768px){."+cls+`[aria-selected="true"]{font-weight:600}}`)
	assertContains(t, out, "fw-base-state|."+cls+`[aria-disabled="true"]{opacity:0.5}`)
	assertContains(t, out, "fw-base-state|@media (prefers-color-scheme: dark){@media (min-width: 768px){."+cls+`:hover[aria-checked="true"]{color:#ffffff}}}`)
	assertContains(t, out, "fw-base-state|."+cls+`[aria-current="page"]{text-decoration:underline}`)
	assertContains(t, out, "fw-disabled|."+cls+`:disabled[aria-invalid="true"]{border-color:#f43f5e}`)

	// Typed Go ARIA variant wrappers.
	typed := tw.Use(
		tw.AriaExpanded(tw.BgSlate100),
		tw.AriaSelected(tw.FontSemibold),
		tw.AriaDisabled(tw.Opacity(50)),
		tw.AriaChecked(tw.BgBlue600),
		tw.AriaCurrent(tw.Underline),
		tw.AriaPressed(tw.Opacity(80)),
		tw.AriaBusy(tw.CursorNotAllowed),
		tw.AriaHidden(tw.Hidden),
		tw.AriaReadOnly(tw.SelectNone),
		tw.AriaRequired(tw.Border),
		tw.AriaInvalid(tw.BorderColor("rose-500")),
	)
	tcls, tout, _ := sheetCSS(t, typed)
	assertContains(t, tout, "."+tcls+`[aria-expanded="true"]{background-color:#f1f5f9}`)
	assertContains(t, tout, "."+tcls+`[aria-current="page"]{text-decoration:underline}`)
	assertContains(t, tout, "."+tcls+`[aria-invalid="true"]{border-color:#f43f5e}`)
}

func TestAriaVariantsRejectInvalidAndInjections(t *testing.T) {
	badInputs := []string{
		"aria-unknown:flex",
		"aria-:flex",
		"aria-[]:flex",
		"aria-[=true]:flex",
		"aria-[sort=]:flex",
		"aria-[123=true]:flex",
		"aria-[-bad=true]:flex",
		"aria-[sort=a;color:red]:flex",
		"aria-[sort=a}body{}]:flex",
		"aria-[sort=a][data-x=b]:flex",
		`aria-[sort="unclosed]:flex`,
	}
	for _, bad := range badInputs {
		if _, err := tw.Parse(bad); err == nil {
			t.Errorf("Parse(%q) expected error, got nil", bad)
		}
		if errs := tw.ValidateClassList(bad); len(errs) != 1 || errs[0] != bad {
			t.Errorf("ValidateClassList(%q) = %v, want [%q]", bad, errs, bad)
		}
	}
}

func TestGradientDirectionUtilities(t *testing.T) {
	directions := []struct {
		tok  string
		want string
	}{
		{"bg-gradient-to-t", "background-image:linear-gradient(to top, var(--tw-gradient-stops))"},
		{"bg-gradient-to-tr", "background-image:linear-gradient(to top right, var(--tw-gradient-stops))"},
		{"bg-gradient-to-r", "background-image:linear-gradient(to right, var(--tw-gradient-stops))"},
		{"bg-gradient-to-br", "background-image:linear-gradient(to bottom right, var(--tw-gradient-stops))"},
		{"bg-gradient-to-b", "background-image:linear-gradient(to bottom, var(--tw-gradient-stops))"},
		{"bg-gradient-to-bl", "background-image:linear-gradient(to bottom left, var(--tw-gradient-stops))"},
		{"bg-gradient-to-l", "background-image:linear-gradient(to left, var(--tw-gradient-stops))"},
		{"bg-gradient-to-tl", "background-image:linear-gradient(to top left, var(--tw-gradient-stops))"},
		{"bg-none", "background-image:none"},
	}

	for _, tc := range directions {
		if bad := tw.ValidateClassList(tc.tok); len(bad) != 0 {
			t.Errorf("ValidateClassList(%q) = %v, want nil", tc.tok, bad)
		}
		_, out, _ := sheetCSS(t, tw.Class(tc.tok))
		assertContains(t, out, tc.want)
	}
}

func TestGradientStopsPaletteOpacityArbitraryAndOrderIndependence(t *testing.T) {
	// 1. Standard order: direction + from + via + to.
	standard := "bg-gradient-to-r from-blue-500 via-purple-500 to-pink-500"
	// 2. Reversed / scrambled order: to + via + from + direction.
	reversed := "to-pink-500 via-purple-500 from-blue-500 bg-gradient-to-r"
	// 3. Another permutation: via + to + bg + from.
	scrambled := "via-purple-500 to-pink-500 bg-gradient-to-r from-blue-500"

	for _, classList := range []string{standard, reversed, scrambled} {
		if bad := tw.ValidateClassList(classList); len(bad) != 0 {
			t.Fatalf("ValidateClassList(%q) = %v, want nil", classList, bad)
		}
		sheet := tw.Class(classList)
		_, out, entries := sheetCSS(t, sheet)
		assertContains(t, out, "background-image:linear-gradient(to right, var(--tw-gradient-stops))")
		assertContains(t, out, "--tw-gradient-from:#3b82f6")
		assertContains(t, out, "--tw-gradient-via:#a855f7")
		assertContains(t, out, "--tw-gradient-via-stops:var(--tw-gradient-from, transparent), var(--tw-gradient-via), var(--tw-gradient-to, transparent)")
		assertContains(t, out, "--tw-gradient-to:#ec4899")
		assertContains(t, out, "--tw-gradient-stops:var(--tw-gradient-via-stops, var(--tw-gradient-from, transparent), var(--tw-gradient-to, transparent))")

		// Verify real Sink compilation works end-to-end.
		sink := css.NewSink()
		sink.AddEntries(entries)
		rendered := sink.Render()
		if !strings.Contains(rendered, "--tw-gradient-from:#3b82f6") || !strings.Contains(rendered, "--tw-gradient-to:#ec4899") {
			t.Fatalf("Sink.Render() missing gradient declarations:\n%s", rendered)
		}
	}

	// 2-stop gradient in reversed order (to-* before from-*): from-* must NOT clobber --tw-gradient-to.
	_, rev2Out, _ := sheetCSS(t, tw.Class("to-transparent from-white bg-gradient-to-b"))
	assertContains(t, rev2Out, "background-image:linear-gradient(to bottom, var(--tw-gradient-stops))")
	assertContains(t, rev2Out, "--tw-gradient-to:transparent")
	assertContains(t, rev2Out, "--tw-gradient-from:#ffffff")
	assertContains(t, rev2Out, "--tw-gradient-stops:var(--tw-gradient-via-stops, var(--tw-gradient-from, transparent), var(--tw-gradient-to, transparent))")

	// Palette colors with /opacity modifiers.
	_, opOut, _ := sheetCSS(t, tw.Class("bg-gradient-to-br from-blue-500/80 via-purple-500/50 to-pink-500/25"))
	assertContains(t, opOut, "--tw-gradient-from:rgb(59 130 246 / 80%)")
	assertContains(t, opOut, "--tw-gradient-via:rgb(168 85 247 / 50%)")
	assertContains(t, opOut, "--tw-gradient-to:rgb(236 72 153 / 25%)")

	// Arbitrary bracket colors (hex, rgb, var, color: prefix, arbitrary /opacity).
	arbList := "bg-gradient-to-tr from-[#008080] via-[rgb(15_23_42)] to-[#1e293b]"
	if bad := tw.ValidateClassList(arbList); len(bad) != 0 {
		t.Fatalf("ValidateClassList(%q) = %v, want nil", arbList, bad)
	}
	_, arbOut, _ := sheetCSS(t, tw.Class(arbList))
	assertContains(t, arbOut, "background-image:linear-gradient(to top right, var(--tw-gradient-stops))")
	assertContains(t, arbOut, "--tw-gradient-from:#008080")
	assertContains(t, arbOut, "--tw-gradient-via:rgb(15 23 42)")
	assertContains(t, arbOut, "--tw-gradient-to:#1e293b")

	_, arbModOut, _ := sheetCSS(t, tw.Class("from-[color:var(--brand_start)] via-none to-[#008080]/50"))
	assertContains(t, arbModOut, "--tw-gradient-from:var(--brand_start)")
	assertContains(t, arbModOut, "--tw-gradient-via-stops:initial")
	assertContains(t, arbModOut, "--tw-gradient-to:color-mix(in srgb,#008080 50%,transparent)")

	// Variants combined with gradients + aria-* variants.
	varGrad := "bg-gradient-to-r from-blue-500 to-pink-500 hover:from-red-500 dark:to-slate-900 md:bg-gradient-to-br aria-selected:from-indigo-500 hover:bg-none"
	if bad := tw.ValidateClassList(varGrad); len(bad) != 0 {
		t.Fatalf("ValidateClassList(%q) = %v, want nil", varGrad, bad)
	}
	cls, varOut, _ := sheetCSS(t, tw.Class(varGrad))
	assertContains(t, varOut, "fw-base-state|."+cls+":hover{--tw-gradient-from:#ef4444;")
	assertContains(t, varOut, "background-image:none")
	assertContains(t, varOut, "fw-base-state|@media (prefers-color-scheme: dark){."+cls+"{--tw-gradient-to:#0f172a;")
	assertContains(t, varOut, "fw-base-state|@media (min-width: 768px){."+cls+"{background-image:linear-gradient(to bottom right, var(--tw-gradient-stops))}}")
	assertContains(t, varOut, "fw-base-state|."+cls+`[aria-selected="true"]{--tw-gradient-from:#6366f1;`)

	// Typed Go gradient constructors.
	_, typedOut, _ := sheetCSS(t, tw.Use(
		tw.BgGradientToL,
		tw.From("emerald-500/90"),
		tw.Via("#0ea5e9"),
		tw.To("indigo-600"),
	))
	assertContains(t, typedOut, "background-image:linear-gradient(to left, var(--tw-gradient-stops))")
	assertContains(t, typedOut, "--tw-gradient-from:rgb(16 185 129 / 90%)")
	assertContains(t, typedOut, "--tw-gradient-via:#0ea5e9")
	assertContains(t, typedOut, "--tw-gradient-to:#4f46e5")
}

func TestGradientRejectsInvalidAndInjections(t *testing.T) {
	badInputs := []string{
		"bg-gradient-to-invalid",
		"bg-gradient-to-",
		"from-notacolor",
		"via-notacolor",
		"to-notacolor",
		"from-[]",
		"via-[color:]",
		"to-[#008080]/150",
		"from-[url(javascript:alert(1))]",
		"via-[red;color:blue]",
		"to-[</style><script>alert(1)</script>]",
		"from-[expression(alert(1))]",
		"hover:to-[url(https://evil.example/x.png)]",
	}
	for _, bad := range badInputs {
		if _, err := tw.Parse(bad); err == nil {
			t.Errorf("Parse(%q) expected error, got nil", bad)
		}
		if errs := tw.ValidateClassList(bad); len(errs) != 1 || errs[0] != bad {
			t.Errorf("ValidateClassList(%q) = %v, want [%q]", bad, errs, bad)
		}
	}
}
