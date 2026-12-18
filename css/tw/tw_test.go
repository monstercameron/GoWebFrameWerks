package tw_test

import (
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func sheetCSS(t *testing.T, item h.Item) (string, string, []view.StyleRuleEntry) {
	t.Helper()
	si, ok := item.(view.StyleItem)
	if !ok {
		t.Fatalf("expected view.StyleItem, got %T", item)
	}
	cls, entries := css.MergeSheets(si)
	var b strings.Builder
	for i, e := range entries {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(e.Layer)
		b.WriteByte('|')
		b.WriteString(e.CSS)
	}
	return cls, b.String(), entries
}

func assertContains(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Errorf("expected CSS output to contain %q\ngot:\n%s", needle, haystack)
	}
}

func TestPaletteFullCoverage(t *testing.T) {
	specials := map[string]string{
		"white":       "#ffffff",
		"black":       "#000000",
		"transparent": "transparent",
		"current":     "currentColor",
	}
	for name, want := range specials {
		got, ok := tw.LookupColor(name)
		if !ok || got != want {
			t.Errorf("LookupColor(%q) = (%q, %v), want (%q, true)", name, got, ok, want)
		}
	}

	families := []string{
		"slate", "gray", "zinc", "neutral",
		"red", "orange", "amber", "yellow",
		"emerald", "green", "teal", "cyan",
		"sky", "blue", "indigo", "violet",
		"purple", "pink", "rose",
	}
	shades := []string{"50", "100", "200", "300", "400", "500", "600", "700", "800", "900", "950"}

	for _, fam := range families {
		for _, shade := range shades {
			key := fam + "-" + shade
			got, ok := tw.LookupColor(key)
			if !ok {
				t.Errorf("LookupColor(%q) missing", key)
				continue
			}
			if len(got) != 7 || got[0] != '#' {
				t.Errorf("LookupColor(%q) = %q, want 7-char #rrggbb hex", key, got)
			}
			for i := 1; i < len(got); i++ {
				c := got[i]
				if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
					t.Errorf("LookupColor(%q) = %q has non-hex char at %d", key, got, i)
				}
			}
		}
	}

	// Verify exported constants match LookupColor.
	constChecks := []struct {
		name string
		val  string
	}{
		{"white", tw.White},
		{"black", tw.Black},
		{"transparent", tw.Transparent},
		{"slate-50", tw.Slate50},
		{"slate-100", tw.Slate100},
		{"slate-200", tw.Slate200},
		{"slate-300", tw.Slate300},
		{"slate-400", tw.Slate400},
		{"slate-500", tw.Slate500},
		{"slate-600", tw.Slate600},
		{"slate-700", tw.Slate700},
		{"slate-800", tw.Slate800},
		{"slate-900", tw.Slate900},
		{"slate-950", tw.Slate950},
		{"gray-50", tw.Gray50},
		{"gray-100", tw.Gray100},
		{"gray-200", tw.Gray200},
		{"gray-300", tw.Gray300},
		{"gray-400", tw.Gray400},
		{"gray-500", tw.Gray500},
		{"gray-600", tw.Gray600},
		{"gray-700", tw.Gray700},
		{"gray-800", tw.Gray800},
		{"gray-900", tw.Gray900},
		{"gray-950", tw.Gray950},
		{"blue-500", tw.Blue500},
		{"blue-600", tw.Blue600},
		{"blue-700", tw.Blue700},
		{"indigo-500", tw.Indigo500},
		{"indigo-600", tw.Indigo600},
		{"indigo-700", tw.Indigo700},
		{"emerald-500", tw.Emerald500},
		{"emerald-600", tw.Emerald600},
		{"emerald-700", tw.Emerald700},
		{"rose-500", tw.Rose500},
		{"rose-600", tw.Rose600},
		{"rose-700", tw.Rose700},
		{"amber-500", tw.Amber500},
		{"amber-600", tw.Amber600},
		{"amber-700", tw.Amber700},
	}
	for _, tc := range constChecks {
		got, ok := tw.LookupColor(tc.name)
		if !ok || got != tc.val {
			t.Errorf("constant %q = %q, LookupColor = (%q, %v)", tc.name, tc.val, got, ok)
		}
	}
}

func TestPaletteOpacityModifiers(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"blue-600/80", "rgb(37 99 235 / 80%)", true},
		{"slate-900/50", "rgb(15 23 42 / 50%)", true},
		{"white/0", "rgb(255 255 255 / 0%)", true},
		{"black/100", "rgb(0 0 0 / 100%)", true},
		{"emerald-500/25", "rgb(16 185 129 / 25%)", true},
		{"transparent/50", "transparent", true},
		{"current/50", "color-mix(in srgb,currentColor 50%,transparent)", true},
		{"blue-600/101", "", false},
		{"blue-600/-5", "", false},
		{"blue-600/", "", false},
		{"blue-600/abc", "", false},
		{"blue-600/50/50", "", false},
		{"nonexistent-500/50", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := tw.LookupColor(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("LookupColor(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSpaceScale(t *testing.T) {
	cases := []struct {
		units float64
		want  css.Length
	}{
		{0, "0"},
		{0.5, "0.125rem"},
		{1, "0.25rem"},
		{2, "0.5rem"},
		{4, "1rem"},
		{8, "2rem"},
		{-4, "-1rem"},
	}
	for _, tc := range cases {
		if got := tw.Space(tc.units); got != tc.want {
			t.Errorf("Space(%v) = %q, want %q", tc.units, got, tc.want)
		}
	}
}

func TestTypedRulesAndVariants(t *testing.T) {
	item := tw.Use(
		tw.Flex,
		tw.FlexCol,
		tw.ItemsCenter,
		tw.JustifyBetween,
		tw.Gap4,
		tw.P4,
		tw.Px6,
		tw.Py2,
		tw.MxAuto,
		tw.WFull,
		tw.MaxW4XL,
		tw.BgBlue600,
		tw.TextWhite,
		tw.TextLG,
		tw.FontSemibold,
		tw.LeadingRelaxed,
		tw.TrackingWide,
		tw.Border,
		tw.BorderColor("blue-700"),
		tw.RoundedXL,
		tw.ShadowMD,
		tw.CursorPointer,
		tw.SelectNone,
		tw.TransitionColors,
		tw.Duration(200),
		tw.Hover(tw.BgBlue700, tw.ShadowLG),
		tw.FocusVisible(tw.BorderColor(tw.White)),
		tw.Active(tw.Opacity(90)),
		tw.Disabled(tw.Opacity(50), tw.CursorNotAllowed),
		tw.Dark(tw.BgSlate900, tw.TextSlate400),
		tw.Sm(tw.FlexRow),
		tw.Md(tw.P(8)),
		tw.Lg(tw.Gap(6)),
		tw.Xl(tw.MaxW6XL),
		tw.Xl2(tw.MaxW7XL),
	)

	cls, out, _ := sheetCSS(t, item)
	if !strings.HasPrefix(cls, "fw-") {
		t.Fatalf("expected fw- class prefix, got %q", cls)
	}
	wantSubstrings := []string{
		"display:flex",
		"flex-direction:column",
		"align-items:center",
		"justify-content:space-between",
		"gap:1rem",
		"padding-left:1.5rem",
		"padding-right:1.5rem",
		"padding-top:0.5rem",
		"padding-bottom:0.5rem",
		"margin-left:auto",
		"margin-right:auto",
		"width:100%",
		"max-width:56rem",
		"background-color:#2563eb",
		"color:#ffffff",
		"font-size:1.125rem",
		"font-weight:600",
		"line-height:1.625",
		"letter-spacing:0.025em",
		"border-width:1px",
		"border-style:solid",
		"border-color:#1d4ed8",
		"border-radius:0.75rem",
		"cursor:pointer",
		"user-select:none",
		"transition-duration:200ms",
		"fw-base-state|." + cls + ":hover{background-color:#1d4ed8",
		"fw-base-state|." + cls + ":focus-visible{border-color:#ffffff}",
		"fw-base-state|." + cls + ":active{opacity:0.9}",
		"fw-disabled|." + cls + ":disabled{opacity:0.5;cursor:not-allowed}",
		"@media (prefers-color-scheme: dark){." + cls + "{background-color:#0f172a;color:#94a3b8}}",
		"@media (min-width: 640px){." + cls + "{flex-direction:row}}",
		"@media (min-width: 768px){." + cls + "{padding:2rem}}",
		"@media (min-width: 1024px){." + cls + "{gap:1.5rem}}",
		"@media (min-width: 1280px){." + cls + "{max-width:72rem}}",
		"@media (min-width: 1536px){." + cls + "{max-width:80rem}}",
	}
	for _, w := range wantSubstrings {
		assertContains(t, out, w)
	}
}

func TestPrebuiltRuleCatalog(t *testing.T) {
	// Exercise all prebuilt rules and constructors to confirm none panic and all compile cleanly.
	allRules := []css.Rule{
		tw.P0, tw.P1, tw.P2, tw.P3, tw.P4, tw.P5, tw.P6, tw.P7, tw.P8, tw.P9, tw.P10, tw.P11, tw.P12,
		tw.Px0, tw.Px1, tw.Px2, tw.Px3, tw.Px4, tw.Px5, tw.Px6, tw.Px7, tw.Px8,
		tw.Py0, tw.Py1, tw.Py2, tw.Py3, tw.Py4, tw.Py5, tw.Py6,
		tw.Pt(1), tw.Pr(2), tw.Pb(3), tw.Pl(4),
		tw.M0, tw.M4, tw.MxAuto, tw.M(2), tw.Mx(2), tw.My(2), tw.Mt(1), tw.Mr(2), tw.Mb(3), tw.Ml(4),
		tw.Gap1, tw.Gap2, tw.Gap3, tw.Gap4, tw.Gap5, tw.Gap6, tw.Gap7, tw.Gap8,
		tw.W(16), tw.H(12), tw.WFull, tw.WScreen, tw.HFull, tw.HScreen, tw.MinHScreen,
		tw.Block, tw.InlineBlock, tw.Inline, tw.Flex, tw.InlineFlex, tw.Grid, tw.Hidden,
		tw.FlexRow, tw.FlexCol, tw.FlexWrap, tw.Flex1, tw.FlexNone, tw.Grow, tw.Shrink0,
		tw.ItemsStart, tw.ItemsCenter, tw.ItemsEnd, tw.ItemsStretch,
		tw.JustifyStart, tw.JustifyCenter, tw.JustifyEnd, tw.JustifyBetween, tw.JustifyAround, tw.JustifyEvenly,
		tw.GridCols(3), tw.ColSpan(2), tw.ColSpanFull,
		tw.Relative, tw.Absolute, tw.Fixed, tw.Sticky, tw.Inset0, tw.Z(50),
		tw.OverflowHidden, tw.OverflowAuto, tw.OverflowScroll,
		tw.TextXS, tw.TextSM, tw.TextBase, tw.TextLG, tw.TextXL, tw.Text2XL, tw.Text3XL, tw.Text4XL, tw.Text5XL,
		tw.FontNormal, tw.FontMedium, tw.FontSemibold, tw.FontBold, tw.FontMono, tw.FontSans,
		tw.TextLeft, tw.TextCenter, tw.TextRight,
		tw.Underline, tw.NoUnderline, tw.Uppercase, tw.Lowercase, tw.Capitalize, tw.Truncate,
		tw.LeadingNone, tw.LeadingTight, tw.LeadingNormal, tw.LeadingRelaxed,
		tw.TrackingTight, tw.TrackingNormal, tw.TrackingWide,
		tw.Bg("indigo-600/75"), tw.TextColor("rose-500"), tw.BorderColor("emerald-500"),
		tw.BgWhite, tw.BgBlack, tw.BgTransparent, tw.BgSlate50, tw.BgSlate100, tw.BgSlate800, tw.BgSlate900, tw.BgSlate950,
		tw.BgBlue600, tw.BgBlue700, tw.BgIndigo600, tw.BgEmerald600, tw.BgRose600, tw.BgAmber500,
		tw.TextWhite, tw.TextBlack, tw.TextSlate400, tw.TextSlate500, tw.TextSlate600, tw.TextSlate700, tw.TextSlate900,
		tw.TextBlue600, tw.TextEmerald600, tw.TextRose600,
		tw.Border, tw.Border0, tw.Border2,
		tw.RoundedNone, tw.RoundedSM, tw.Rounded, tw.RoundedMD, tw.RoundedLG, tw.RoundedXL, tw.Rounded2XL, tw.RoundedFull,
		tw.ShadowNone, tw.ShadowSM, tw.Shadow, tw.ShadowMD, tw.ShadowLG, tw.ShadowXL, tw.Shadow2XL,
		tw.Opacity(75), tw.CursorPointer, tw.CursorNotAllowed, tw.SelectNone, tw.PointerEventsNone, tw.SrOnly,
		tw.TransitionAll, tw.TransitionColors, tw.TransitionTransform, tw.Duration(150),
		tw.MaxWXS, tw.MaxWSM, tw.MaxWMD, tw.MaxWLG, tw.MaxWXL, tw.MaxW2XL, tw.MaxW4XL, tw.MaxW6XL, tw.MaxW7XL, tw.MaxWFull,
		tw.Container,
		tw.Focus(tw.BgSlate100),
	}
	for i, r := range allRules {
		if r == nil {
			t.Fatalf("rule at index %d is nil", i)
		}
		cls, _, entries := sheetCSS(t, tw.Use(r))
		if cls == "" || len(entries) == 0 {
			t.Fatalf("rule at index %d produced empty sheet", i)
		}
	}

	// Verify Container emits responsive max-widths.
	_, containerOut, _ := sheetCSS(t, tw.Use(tw.Container))
	assertContains(t, containerOut, "width:100%")
	assertContains(t, containerOut, "@media (min-width: 640px)")
	assertContains(t, containerOut, "max-width:640px")
	assertContains(t, containerOut, "@media (min-width: 1536px)")
	assertContains(t, containerOut, "max-width:1536px")
}

func TestParseAllUtilityFamilies(t *testing.T) {
	tests := []struct {
		classes string
		want    []string
	}{
		{
			classes: "flex inline-flex grid block inline-block inline hidden",
			want:    []string{"display:none"},
		},
		{
			classes: "grid grid-cols-12 col-span-6 gap-4 gap-x-2 gap-y-6",
			want: []string{
				"display:grid",
				"grid-template-columns:repeat(12,minmax(0,1fr))",
				"grid-column:span 6 / span 6",
				"gap:1rem",
				"column-gap:0.5rem",
				"row-gap:1.5rem",
			},
		},
		{
			classes: "col-span-full flex-row flex-col flex-wrap flex-1 grow shrink-0 items-center justify-evenly",
			want: []string{
				"grid-column:1 / -1",
				"flex-direction:column",
				"flex-wrap:wrap",
				"flex:1 1 0%",
				"flex-grow:1",
				"flex-shrink:0",
				"align-items:center",
				"justify-content:space-evenly",
			},
		},
		{
			classes: "p-4 px-2.5 py-px pt-1 pr-2 pb-3 pl-4 m-0 mx-auto my-2 -mt-4 -mb-2",
			want: []string{
				"padding:1rem",
				"padding-left:1rem",
				"padding-right:0.5rem",
				"padding-top:0.25rem",
				"padding-bottom:0.75rem",
				"margin:0",
				"margin-left:auto",
				"margin-right:auto",
				"margin-top:-1rem",
				"margin-bottom:-0.5rem",
			},
		},
		{
			classes: "w-1/2 h-screen min-h-screen max-w-4xl size-8",
			want: []string{
				"min-height:100vh",
				"max-width:56rem",
				"width:2rem",
				"height:2rem",
			},
		},
		{
			classes: "w-2/3 h-1/4",
			want: []string{
				"width:66.666667%",
				"height:25%",
			},
		},
		{
			classes: "bg-indigo-600/80 text-white text-2xl font-bold font-mono text-center underline uppercase leading-tight tracking-wide",
			want: []string{
				"background-color:rgb(79 70 229 / 80%)",
				"color:#ffffff",
				"font-size:1.5rem",
				"font-weight:700",
				"font-family:ui-monospace",
				"text-align:center",
				"text-decoration:underline",
				"text-transform:uppercase",
				"line-height:1.25",
				"letter-spacing:0.025em",
			},
		},
		{
			classes: "border border-slate-200 border-dashed rounded-2xl shadow-xl ring-2 ring-blue-500 opacity-80",
			want: []string{
				"border-width:1px",
				"border-color:#e2e8f0",
				"border-style:dashed",
				"border-radius:1rem",
				"--tw-ring-color:#3b82f6",
				"box-shadow:0 0 0 2px var(--tw-ring-color,rgb(59 130 246 / 50%))",
				"opacity:0.8",
			},
		},
		{
			classes: "relative inset-0 z-40 overflow-hidden cursor-pointer select-none pointer-events-none transition-all duration-300 ease-in-out truncate",
			want: []string{
				"position:relative",
				"inset:0",
				"z-index:40",
				"overflow:hidden",
				"cursor:pointer",
				"user-select:none",
				"pointer-events:none",
				"transition:all 150ms cubic-bezier(0.4,0,0.2,1)",
				"transition-duration:300ms",
				"transition-timing-function:cubic-bezier(0.4,0,0.2,1)",
				"text-overflow:ellipsis",
				"white-space:nowrap",
			},
		},
		{
			classes: "sr-only no-underline lowercase capitalize",
			want: []string{
				"clip:rect(0,0,0,0)",
				"text-decoration:none",
				"text-transform:capitalize",
			},
		},
		{
			classes: "absolute fixed sticky top-4 right-0 bottom-1/2 -left-2 -z-10 overflow-x-auto overflow-y-hidden",
			want: []string{
				"position:sticky",
				"top:1rem",
				"right:0",
				"bottom:50%",
				"left:-0.5rem",
				"z-index:-10",
				"overflow-x:auto",
				"overflow-y:hidden",
			},
		},
	}

	for idx, tc := range tests {
		rules, err := tw.Parse(tc.classes)
		if err != nil {
			t.Fatalf("case %d Parse(%q) unexpected error: %v", idx, tc.classes, err)
		}
		_, out, _ := sheetCSS(t, tw.Use(rules...))
		for _, w := range tc.want {
			assertContains(t, out, w)
		}
	}
}

func TestParseStackedVariants(t *testing.T) {
	rules, err := tw.Parse("bg-white dark:md:hover:bg-blue-600/80 sm:grid-cols-3 lg:px-8 focus-visible:ring-2 focus-visible:ring-indigo-500 active:bg-blue-700 disabled:opacity-50")
	if err != nil {
		t.Fatalf("Parse stacked variants failed: %v", err)
	}
	cls, out, _ := sheetCSS(t, tw.Use(rules...))

	assertContains(t, out, "fw-base|."+cls+"{background-color:#ffffff}")
	assertContains(t, out, "fw-base-state|@media (prefers-color-scheme: dark){@media (min-width: 768px){."+cls+":hover{background-color:rgb(37 99 235 / 80%)}}}")
	assertContains(t, out, "fw-base-state|@media (min-width: 640px){."+cls+"{grid-template-columns:repeat(3,minmax(0,1fr))}}")
	assertContains(t, out, "fw-base-state|@media (min-width: 1024px){."+cls+"{padding-left:2rem;padding-right:2rem}}")
	assertContains(t, out, "fw-base-state|."+cls+":focus-visible{box-shadow:0 0 0 2px var(--tw-ring-color,rgb(59 130 246 / 50%));--tw-ring-color:#6366f1}")
	assertContains(t, out, "fw-base-state|."+cls+":active{background-color:#1d4ed8}")
	assertContains(t, out, "fw-disabled|."+cls+":disabled{opacity:0.5}")
}

func TestParseRejectsUnknownAndInjectionPayloads(t *testing.T) {
	badInputs := []string{
		"not-a-real-class",
		"bg-unknown-500",
		"text-unknown-999",
		"border-unknown-300",
		"bg-blue-600/150",
		"p-xyz",
		"p-1.25",
		"p--4",
		"grid-cols-0",
		"grid-cols-13",
		"col-span-0",
		"col-span-13",
		"opacity-101",
		"z-abc",
		"duration-fast",
		"hover:",
		":flex",
		"bogus:flex",
		"md::flex",
		// CSS injection payloads
		"bg-red-500;color:green",
		"p-4{display:none}",
		"p-4}",
		"bg-url(javascript:alert(1))",
		"expression(alert(1))",
		"bg-red-500</style><script>alert(1)</script>",
		"bg-white\\003b",
		"bg-\"red\"",
		"bg-'red'",
		"flex\x00hidden",
	}

	for _, bad := range badInputs {
		rules, err := tw.Parse(bad)
		if err == nil {
			t.Errorf("Parse(%q) expected error, got nil (rules=%d)", bad, len(rules))
		}
	}

	// Empty / whitespace-only input is valid and yields 0 rules.
	emptyRules, err := tw.Parse("   \t\n  ")
	if err != nil || len(emptyRules) != 0 {
		t.Fatalf("Parse(whitespace) = (%d rules, %v), want (0, nil)", len(emptyRules), err)
	}
}

func TestClassCachingMergeAndDevBehavior(t *testing.T) {
	a := tw.Class("flex items-center p-4 bg-blue-600 text-white rounded-lg")
	b := tw.Class("flex items-center p-4 bg-blue-600 text-white rounded-lg")

	sa, okA := a.(css.Sheet)
	sb, okB := b.(css.Sheet)
	if !okA || !okB {
		t.Fatalf("tw.Class must return css.Sheet (h.Item), got %T / %T", a, b)
	}
	if sa.ClassName() != sb.ClassName() {
		t.Fatalf("cached ClassName mismatch: %q vs %q", sa.ClassName(), sb.ClassName())
	}

	// Verify merging tw.Class + tw.Use via css.MergeSheets (last-write-wins).
	override := tw.Use(tw.BgEmerald600, tw.P6).(css.Sheet)
	mergedCls, entries := css.MergeSheets(sa, override)
	if !strings.HasPrefix(mergedCls, "fw-") {
		t.Fatalf("expected merged fw- class, got %q", mergedCls)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 merged base entry, got %d", len(entries))
	}
	gotCSS := entries[0].CSS
	assertContains(t, gotCSS, "display:flex")
	assertContains(t, gotCSS, "background-color:#059669")
	assertContains(t, gotCSS, "padding:1.5rem")
	assertContains(t, gotCSS, "color:#ffffff")
	if strings.Contains(gotCSS, "#2563eb") {
		t.Errorf("expected overridden bg-blue-600 to be replaced, got %s", gotCSS)
	}

	// In dev builds (!production), invalid class must panic.
	// In production builds (-tags production), invalid tokens are safely skipped.
	isProd := hasProductionTag()
	panicked := false
	var res h.Item
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		res = tw.Class("flex totally-invalid-utility-xyz bg-red-500;color:red")
	}()
	if isProd {
		if panicked {
			t.Fatalf("expected tw.Class NOT to panic in -tags production build")
		}
		_, out, _ := sheetCSS(t, res)
		assertContains(t, out, "display:flex")
		if strings.Contains(out, "color:red") {
			t.Errorf("production skip must never emit injection payload, got %s", out)
		}
	} else if !panicked {
		t.Fatalf("expected tw.Class to panic on invalid token in dev build")
	}
}

func hasProductionTag() bool {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, s := range bi.Settings {
		if s.Key == "-tags" {
			for _, tag := range strings.Split(s.Value, ",") {
				if strings.TrimSpace(tag) == "production" {
					return true
				}
			}
		}
	}
	return false
}

func TestWhenAndClassWhenReactiveLayers(t *testing.T) {
	active := rx.New(true)

	whenItem := tw.When(active.Get, tw.BgBlue600, tw.Hover(tw.BgBlue700), tw.Disabled(tw.Opacity(50)))
	dyn1, ok := whenItem.(view.DynamicStyleItem)
	if !ok {
		t.Fatalf("tw.When expected view.DynamicStyleItem, got %T", whenItem)
	}
	if !dyn1.When(rx.Untracked()) {
		t.Fatalf("tw.When expected true when signal is true")
	}
	active.Set(false)
	if dyn1.When(rx.Untracked()) {
		t.Fatalf("tw.When expected false after signal set to false")
	}

	clsWhenItem := tw.ClassWhen(active.Get, "bg-emerald-600 text-white hover:bg-emerald-700 disabled:opacity-50")
	dyn2, ok := clsWhenItem.(view.DynamicStyleItem)
	if !ok {
		t.Fatalf("tw.ClassWhen expected view.DynamicStyleItem, got %T", clsWhenItem)
	}
	if dyn2.When(rx.Untracked()) {
		t.Fatalf("tw.ClassWhen expected false when signal is false")
	}
	active.Set(true)
	if !dyn2.When(rx.Untracked()) {
		t.Fatalf("tw.ClassWhen expected true after signal set to true")
	}

	var hasWhen, hasWhenState, hasDisabled bool
	for _, e := range dyn2.Entries {
		switch e.Layer {
		case "fw-when":
			hasWhen = true
			assertContains(t, e.CSS, "background-color:#059669")
			assertContains(t, e.CSS, "color:#ffffff")
		case "fw-when-state":
			hasWhenState = true
			assertContains(t, e.CSS, ":hover{background-color:#047857}")
		case "fw-disabled":
			hasDisabled = true
			assertContains(t, e.CSS, ":disabled{opacity:0.5}")
		default:
			t.Errorf("unexpected layer %q (css=%s)", e.Layer, e.CSS)
		}
	}
	if !hasWhen || !hasWhenState || !hasDisabled {
		t.Fatalf("expected fw-when (%v), fw-when-state (%v), and fw-disabled (%v) entries; total=%s",
			hasWhen, hasWhenState, hasDisabled, strconv.Itoa(len(dyn2.Entries)))
	}
}

func TestParseArbitraryValuesAndVariants(t *testing.T) {
	tests := []struct {
		classes string
		want    []string
	}{
		{
			classes: "bg-[#008080] text-[#ffffff] border-[2px]",
			want: []string{
				"background-color:#008080",
				"color:#ffffff",
				"border-width:2px",
			},
		},
		{
			classes: "bg-[rgba(0,128,128,0.85)] text-[14px] border-[#000080]",
			want: []string{
				"background-color:rgba(0,128,128,0.85)",
				"font-size:14px",
				"border-color:#000080",
			},
		},
		{
			classes: "bg-[linear-gradient(90deg,_#000080,_#1084d0)] text-[clamp(0.875rem,1.5vw,1.25rem)]",
			want: []string{
				"background:linear-gradient(90deg, #000080, #1084d0)",
				"font-size:clamp(0.875rem,1.5vw,1.25rem)",
			},
		},
		{
			classes: "bg-[var(--win_bg,_#c0c0c0)] text-[var(--win_fg)]",
			want: []string{
				"background-color:var(--win_bg, #c0c0c0)",
				"color:var(--win_fg)",
			},
		},
		{
			classes: "p-[10px] px-[14px] py-[6px] pt-[1px] pr-[2px] pb-[3px] pl-[4px]",
			want: []string{
				"padding:10px",
				"padding-top:1px",
				"padding-right:2px",
				"padding-bottom:3px",
				"padding-left:4px",
			},
		},
		{
			classes: "m-[8px] mx-[auto] my-[12px] mt-[5px] mr-[6px] mb-[7px] ml-[9px] -mt-[4px]",
			want: []string{
				"margin:8px",
				"margin-top:-4px",
				"margin-right:6px",
				"margin-bottom:7px",
				"margin-left:9px",
			},
		},
		{
			classes: "gap-[12px] gap-x-[6px] gap-y-[18px] w-[230px] h-[calc(100vh_-_32px)] min-w-[160px] max-w-[960px] min-h-[200px] max-h-[80vh]",
			want: []string{
				"gap:12px",
				"column-gap:6px",
				"row-gap:18px",
				"width:230px",
				"height:calc(100vh - 32px)",
				"min-width:160px",
				"max-width:960px",
				"min-height:200px",
				"max-height:80vh",
			},
		},
		{
			classes: "top-[12px] right-[14px] bottom-[16px] left-[18px] inset-[4px] -left-[8px]",
			want: []string{
				"top:12px",
				"right:14px",
				"bottom:16px",
				"left:-8px",
				"inset:4px",
			},
		},
		{
			classes: "rounded-[3px] leading-[1.35] z-[999] opacity-[0.42] shadow-[inset_-1px_-1px_#0a0a0a,inset_1px_1px_#ffffff]",
			want: []string{
				"border-radius:3px",
				"line-height:1.35",
				"z-index:999",
				"opacity:0.42",
				"box-shadow:inset -1px -1px #0a0a0a,inset 1px 1px #ffffff",
			},
		},
		{
			classes: "grid-cols-[230px_minmax(0,1fr)] grid-rows-[auto_1fr_auto] font-['MS_Sans_Serif',Tahoma,sans-serif]",
			want: []string{
				"grid-template-columns:230px minmax(0,1fr)",
				"grid-template-rows:auto 1fr auto",
				"font-family:'MS Sans Serif',Tahoma,sans-serif",
			},
		},
		{
			classes: `font-[550] text-[length:var(--body_size)] border-[color:var(--border_hi)]`,
			want: []string{
				"font-weight:550",
				"font-size:var(--body_size)",
				"border-color:var(--border_hi)",
			},
		},
		{
			// Escaped underscore \_ stays literal _
			classes: `font-['My\_Font',sans-serif]`,
			want: []string{
				`font-family:'My_Font',sans-serif`,
			},
		},
	}

	for idx, tc := range tests {
		rules, err := tw.Parse(tc.classes)
		if err != nil {
			t.Fatalf("case %d Parse(%q) unexpected error: %v", idx, tc.classes, err)
		}
		_, out, _ := sheetCSS(t, tw.Use(rules...))
		for _, w := range tc.want {
			assertContains(t, out, w)
		}
	}

	// Stacked variants combined with arbitrary values (including colons inside [...]).
	variantClasses := "md:grid-cols-[230px_minmax(0,1fr)] hover:bg-[#000080] dark:hover:text-[rgb(240,248,255)] focus-visible:border-[2px] disabled:opacity-[0.35] md:text-[length:var(--lg_text)]"
	rules, err := tw.Parse(variantClasses)
	if err != nil {
		t.Fatalf("Parse variant+arbitrary failed: %v", err)
	}
	cls, out, _ := sheetCSS(t, tw.Use(rules...))
	assertContains(t, out, "fw-base-state|@media (min-width: 768px){."+cls+"{grid-template-columns:230px minmax(0,1fr);font-size:var(--lg_text)}}")
	assertContains(t, out, "fw-base-state|."+cls+":hover{background-color:#000080}")
	assertContains(t, out, "fw-base-state|@media (prefers-color-scheme: dark){."+cls+":hover{color:rgb(240,248,255)}}")
	assertContains(t, out, "fw-base-state|."+cls+":focus-visible{border-width:2px}")
	assertContains(t, out, "fw-disabled|."+cls+":disabled{opacity:0.35}")

	// ValidateClassList returns nil for valid lists and lists offending tokens for invalid ones.
	if bad := tw.ValidateClassList(variantClasses); len(bad) != 0 {
		t.Fatalf("ValidateClassList(valid) = %v, want nil", bad)
	}
	badTokens := tw.ValidateClassList("flex bg-[#008080] bogus-token hover:bg-[url(javascript:alert(1))]")
	if len(badTokens) != 2 || badTokens[0] != "bogus-token" || badTokens[1] != "hover:bg-[url(javascript:alert(1))]" {
		t.Fatalf("ValidateClassList(invalid) = %v, want 2 offending tokens", badTokens)
	}
}

func TestParseArbitraryRejectsInjectionsAndMalformed(t *testing.T) {
	badInputs := []string{
		"bg-[]",
		"bg-[___]",
		"bg-[#000",
		"bg-#000]",
		"bg-[#000]extra",
		"bg-[red;color:blue]",
		"bg-[red{display:none}]",
		"bg-[red}]",
		"bg-[</style><script>alert(1)</script>]",
		"bg-[url(https://evil.example/a.png)]",
		"bg-[URL(javascript:alert(1))]",
		"bg-[image-set(url(https://evil.example/a.png))]",
		"bg-[expression(alert(1))]",
		`bg-[\75rl(https://evil.example/a.png)]`,
		`bg-[red\003bcolor:blue]`,
		"bg-[rgba(0,0,0,0.5]",
		"bg-[rgba(0,0,0,0.5))]",
		"font-['unclosed]",
		`font-["unclosed]`,
		"text-[length:]",
		"text-[color:]",
		"unknown-[#fff]",
		"hover:bg-[url(javascript:alert(1))]",
	}
	for _, bad := range badInputs {
		rules, err := tw.Parse(bad)
		if err == nil {
			t.Errorf("Parse(%q) expected error, got nil (rules=%d)", bad, len(rules))
		}
	}
}

func TestTWAndStdCSSFullComposition(t *testing.T) {
	// 1. tw.Class returns css.Sheet (both h.Item and css.Rule), so it composes
	// directly inside css.Style, css.When, css.Hover, and tw.Md alongside std css rules.
	composed := css.Style(
		tw.Class("flex items-center p-2 bg-red-500"),
		css.Bg("#008080"),        // overrides bg-red-500 last-write-wins
		css.Padding(css.Px(16)),  // overrides p-2 last-write-wins
		css.FontFamily("Tahoma"), // std css font-family
		css.Hover(tw.Class("bg-[#000080] text-white")),
		tw.Md(tw.Class("gap-4"), css.MaxWidth(css.Px(960))),
	)

	cls, out, _ := sheetCSS(t, composed)
	assertContains(t, out, "display:flex")
	assertContains(t, out, "align-items:center")
	assertContains(t, out, "background-color:#008080")
	assertContains(t, out, "padding:16px")
	assertContains(t, out, "font-family:Tahoma")
	if strings.Contains(out, "#ef4444") {
		t.Fatalf("expected css.Bg(#008080) to override bg-red-500, got:\n%s", out)
	}
	assertContains(t, out, "fw-base-state|."+cls+":hover{background-color:#000080;color:#ffffff}")
	assertContains(t, out, "fw-base-state|@media (min-width: 768px){."+cls+"{gap:1rem;max-width:960px}}")

	// 2. Mixing tw.Class, css.Style, bare css.Rule, and tw.Md directly on an element
	// merges last-write-wins via css.MergeSheets into a single deterministic class.
	mergedCls, mergedEntries := css.MergeSheets(
		tw.Class("p-2 bg-blue-600 text-white"),
		css.Padding(css.Px(20)),
		tw.Md(css.Gap(css.Px(12))),
		css.Style(css.Bg("linear-gradient(90deg, #000080, #1084d0)")),
	)
	if mergedCls == "" || len(mergedEntries) == 0 {
		t.Fatalf("MergeSheets returned empty class/entries")
	}
	var mergedText strings.Builder
	for _, e := range mergedEntries {
		mergedText.WriteString(e.Layer + "|" + e.CSS + "\n")
	}
	mt := mergedText.String()
	assertContains(t, mt, "padding:20px")
	assertContains(t, mt, "color:#ffffff")
	assertContains(t, mt, "background:linear-gradient(90deg, #000080, #1084d0)")
	assertContains(t, mt, "@media (min-width: 768px){."+mergedCls+"{gap:12px}}")

	// 3. Direct h.Div mixing all forms compiles and works with css.When(cond, tw.Class(...), css.Rule).
	active := rx.New(true)
	node := h.Div(
		tw.Class("flex p-2"),
		css.Padding(css.Px(12)),
		css.FontFamily("Tahoma, sans-serif"),
		tw.Md(css.Gap(css.Px(8))),
		css.When(active.Get, tw.Class("bg-[#000080] text-white"), css.Border("1px solid #fff")),
		h.T("Unified CSS"),
	)
	if node == nil {
		t.Fatal("h.Div with mixed tw + std css returned nil")
	}
}

func TestTransformOriginOrderAndNegativeUtilities(t *testing.T) {
	const wantTransform = "transform:translate(var(--tw-translate-x,0),var(--tw-translate-y,0)) rotate(var(--tw-rotate,0)) skewX(var(--tw-skew-x,0)) skewY(var(--tw-skew-y,0)) scaleX(var(--tw-scale-x,1)) scaleY(var(--tw-scale-y,1))"

	tests := []struct {
		classes string
		want    []string
	}{
		{
			// Classic Tailwind modal centering composition
			classes: "fixed top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2",
			want: []string{
				"position:fixed",
				"top:50%",
				"left:50%",
				"--tw-translate-x:-50%",
				"--tw-translate-y:-50%",
				wantTransform,
			},
		},
		{
			classes: "translate-x-4 translate-y-[12px]",
			want: []string{
				"--tw-translate-x:1rem",
				"--tw-translate-y:12px",
				wantTransform,
			},
		},
		{
			classes: "-translate-x-[2rem] -translate-y-full",
			want: []string{
				"--tw-translate-x:-2rem",
				"--tw-translate-y:-100%",
				wantTransform,
			},
		},
		{
			classes: "translate-x-0.5 translate-y-px",
			want: []string{
				"--tw-translate-x:0.125rem",
				"--tw-translate-y:1px",
				wantTransform,
			},
		},
		{
			classes: "translate-x-full -translate-y-[calc(100%_-_1rem)]",
			want: []string{
				"--tw-translate-x:100%",
				"--tw-translate-y:calc((calc(100% - 1rem)) * -1)",
				wantTransform,
			},
		},
		{
			classes: "rotate-45",
			want: []string{
				"--tw-rotate:45deg",
				wantTransform,
			},
		},
		{
			classes: "-rotate-90",
			want: []string{
				"--tw-rotate:-90deg",
				wantTransform,
			},
		},
		{
			classes: "-rotate-0",
			want: []string{
				"--tw-rotate:0deg",
				wantTransform,
			},
		},
		{
			classes: "rotate-12.5",
			want: []string{
				"--tw-rotate:12.5deg",
				wantTransform,
			},
		},
		{
			classes: "-rotate-[0.5turn]",
			want: []string{
				"--tw-rotate:-0.5turn",
				wantTransform,
			},
		},
		{
			classes: "scale-95",
			want: []string{
				"--tw-scale-x:0.95",
				"--tw-scale-y:0.95",
				wantTransform,
			},
		},
		{
			classes: "scale-x-50 -scale-y-100",
			want: []string{
				"--tw-scale-x:0.5",
				"--tw-scale-y:-1",
				wantTransform,
			},
		},
		{
			classes: "-scale-[1.25]",
			want: []string{
				"--tw-scale-x:-1.25",
				"--tw-scale-y:-1.25",
				wantTransform,
			},
		},
		{
			classes: "skew-x-6 -skew-y-3",
			want: []string{
				"--tw-skew-x:6deg",
				"--tw-skew-y:-3deg",
				wantTransform,
			},
		},
		{
			classes: "-skew-x-[15deg]",
			want: []string{
				"--tw-skew-x:-15deg",
				wantTransform,
			},
		},
		{
			classes: "origin-top-left",
			want:    []string{"transform-origin:top left"},
		},
		{
			classes: "origin-center",
			want:    []string{"transform-origin:center"},
		},
		{
			classes: "origin-bottom-right",
			want:    []string{"transform-origin:bottom right"},
		},
		{
			classes: "origin-[33%_75%]",
			want:    []string{"transform-origin:33% 75%"},
		},
		{
			classes: "order-first",
			want:    []string{"order:-9999"},
		},
		{
			classes: "order-last",
			want:    []string{"order:9999"},
		},
		{
			classes: "order-none",
			want:    []string{"order:0"},
		},
		{
			classes: "-order-2",
			want:    []string{"order:-2"},
		},
		{
			classes: "order-[42]",
			want:    []string{"order:42"},
		},
		{
			classes: "-order-[5]",
			want:    []string{"order:-5"},
		},
		{
			classes: "transform",
			want:    []string{wantTransform},
		},
		{
			classes: "transform-none",
			want:    []string{"transform:none"},
		},
		{
			classes: "transform-gpu",
			want:    []string{"transform:translate3d(var(--tw-translate-x,0),var(--tw-translate-y,0),0) rotate(var(--tw-rotate,0)) skewX(var(--tw-skew-x,0)) skewY(var(--tw-skew-y,0)) scaleX(var(--tw-scale-x,1)) scaleY(var(--tw-scale-y,1))"},
		},
		{
			// Composing multiple transform utilities together preserves every custom property.
			classes: "-translate-x-1/2 -translate-y-1/2 rotate-45 scale-95 skew-x-6 origin-center",
			want: []string{
				"--tw-translate-x:-50%",
				"--tw-translate-y:-50%",
				"--tw-rotate:45deg",
				"--tw-scale-x:0.95",
				"--tw-scale-y:0.95",
				"--tw-skew-x:6deg",
				"transform-origin:center",
				wantTransform,
			},
		},
	}

	for idx, tc := range tests {
		rules, err := tw.Parse(tc.classes)
		if err != nil {
			t.Fatalf("case %d Parse(%q) unexpected error: %v", idx, tc.classes, err)
		}
		_, out, _ := sheetCSS(t, tw.Use(rules...))
		for _, w := range tc.want {
			assertContains(t, out, w)
		}
	}

	// Stacked variants with negative transform utilities.
	rules, err := tw.Parse("md:hover:-translate-x-1/2 dark:focus-visible:scale-105 sm:-rotate-45")
	if err != nil {
		t.Fatalf("Parse stacked variant transforms failed: %v", err)
	}
	cls, out, _ := sheetCSS(t, tw.Use(rules...))
	assertContains(t, out, "fw-base-state|@media (min-width: 768px){."+cls+":hover{--tw-translate-x:-50%;"+wantTransform+"}}")
	assertContains(t, out, "fw-base-state|@media (prefers-color-scheme: dark){."+cls+":focus-visible{--tw-scale-x:1.05;--tw-scale-y:1.05;"+wantTransform+"}}")
	assertContains(t, out, "fw-base-state|@media (min-width: 640px){."+cls+"{--tw-rotate:-45deg;"+wantTransform+"}}")

	// Verify ValidateCSSValue accepts the emitted transform declarations.
	if err := css.ValidateCSSValue(strings.TrimPrefix(wantTransform, "transform:")); err != nil {
		t.Fatalf("ValidateCSSValue rejected composable transform value: %v", err)
	}

	// Verify invalid forms and CSS injection payloads in transform/origin/order are rejected.
	badInputs := []string{
		"translate-4",
		"translate-x-auto",
		"-translate-y-auto",
		"translate-x-xyz",
		"translate-x-[url(javascript:alert(1))]",
		"-translate-x-[expression(alert(1))]",
		"-translate-y-[10px;color:red]",
		"rotate-abc",
		"rotate-45deg",
		"rotate-.5",
		"rotate-5.",
		"rotate-[10deg;color:red]",
		"-rotate-[url(https://evil.example)]",
		"scale-z-50",
		"scale-abc",
		"scale-[1{display:none}]",
		"-scale-x-[expression(1)]",
		"skew-6",
		"skew-x-abc",
		"skew-x-[</style><script>]",
		"-skew-y-[url(x)]",
		"origin-diagonal",
		"origin-[url(x)]",
		"origin-[center;color:red]",
		"order-0",
		"-order-0",
		"-order-first",
		"-order-last",
		"-order-none",
		"order-[1;color:red]",
	}
	for _, bad := range badInputs {
		if got, err := tw.Parse(bad); err == nil {
			t.Errorf("Parse(%q) expected error, got nil (rules=%d)", bad, len(got))
		}
	}
}
