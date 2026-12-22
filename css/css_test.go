package css_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertPanicsCode(t *testing.T, wantCode errcode.Code, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic with code %s, got nil", wantCode)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("expected error panic, got %T: %v", r, r)
		}
		code, ok := errcode.CodeOf(err)
		if !ok {
			t.Fatalf("expected *errcode.Error, got %T: %v", err, err)
		}
		if code != wantCode {
			t.Fatalf("got errcode %s, want %s (err=%v)", code, wantCode, err)
		}
	}()
	fn()
}

func TestLayerPreludeAndString(t *testing.T) {
	const wantPrelude = "@layer fw-reset, fw-tokens, fw-base, fw-base-state, " +
		"fw-when, fw-when.p0, fw-when.p1, fw-when.p2, fw-when.p3, fw-when.p4, fw-when.p5, fw-when.p6, fw-when.p7, " +
		"fw-when-state, fw-when-state.p0, fw-when-state.p1, fw-when-state.p2, fw-when-state.p3, fw-when-state.p4, fw-when-state.p5, fw-when-state.p6, fw-when-state.p7, " +
		"fw-disabled;"
	if css.LayerPrelude != wantPrelude {
		t.Fatalf("got LayerPrelude %q, want %q", css.LayerPrelude, wantPrelude)
	}

	// Verify fw-when.p0..p7 and fw-when-state.p0..p7 appear in strict ascending order
	// between fw-when / fw-when-state and fw-disabled.
	rawList := strings.TrimSuffix(strings.TrimPrefix(css.LayerPrelude, "@layer "), ";")
	parts := strings.Split(rawList, ", ")
	pos := make(map[string]int, len(parts))
	for i, name := range parts {
		pos[name] = i
	}
	whenLayers := []string{
		"fw-when",
		"fw-when.p0", "fw-when.p1", "fw-when.p2", "fw-when.p3",
		"fw-when.p4", "fw-when.p5", "fw-when.p6", "fw-when.p7",
		"fw-when-state",
		"fw-when-state.p0", "fw-when-state.p1", "fw-when-state.p2", "fw-when-state.p3",
		"fw-when-state.p4", "fw-when-state.p5", "fw-when-state.p6", "fw-when-state.p7",
		"fw-disabled",
	}
	for i := 1; i < len(whenLayers); i++ {
		prev, okPrev := pos[whenLayers[i-1]]
		cur, okCur := pos[whenLayers[i]]
		if !okPrev || !okCur || prev >= cur {
			t.Fatalf("LayerPrelude order invalid for %s (%d) vs %s (%d)", whenLayers[i-1], prev, whenLayers[i], cur)
		}
	}

	cases := []struct {
		layer css.Layer
		want  string
	}{
		{css.LayerReset, "fw-reset"},
		{css.LayerTokens, "fw-tokens"},
		{css.LayerBase, "fw-base"},
		{css.LayerBaseState, "fw-base-state"},
		{css.LayerWhen, "fw-when"},
		{css.LayerWhenState, "fw-when-state"},
		{css.LayerDisabled, "fw-disabled"},
		{css.Layer(99), ""},
	}
	for _, tc := range cases {
		if got := tc.layer.String(); got != tc.want {
			t.Errorf("Layer(%d).String(): got %q, want %q", tc.layer, got, tc.want)
		}
	}
}

func TestLengthConstructors(t *testing.T) {
	cases := []struct {
		name string
		got  css.Length
		want css.Length
	}{
		{"Zero", css.Zero, "0"},
		{"Auto", css.Auto, "auto"},
		{"Full", css.Full, "100%"},
		{"Px", css.Px(12.5), "12.5px"},
		{"PxZero", css.Px(0), "0px"},
		{"PxNaN", css.Px(math.NaN()), "0px"},
		{"PxInf", css.Px(math.Inf(1)), "0px"},
		{"Rem", css.Rem(1.5), "1.5rem"},
		{"Pct", css.Pct(50), "50%"},
		{"Em", css.Em(2), "2em"},
		{"Vw", css.Vw(100), "100vw"},
		{"Vh", css.Vh(100), "100vh"},
		{"Var", css.Var("--space-4"), "var(--space-4)"},
		{"Calc", css.Calc("100% - 2rem"), "calc(100% - 2rem)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("got %q, want %q", tc.got, tc.want)
			}
		})
	}

	assertPanicsCode(t, errcode.SecRawCSSEscape, func() { _ = css.Var("bad") })
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() { _ = css.Calc("100%; }") })
}

func TestStyleDeterministicHashAndLayers(t *testing.T) {
	s1 := css.Style(
		css.DisplayFlex(),
		css.Padding(css.Rem(1)),
		css.Padding(css.Rem(2)), // last-write-wins
		css.Hover(css.Bg("#111"), css.Bg("#222")),
		css.Disabled(css.Opacity(0.5)),
	)
	s2 := css.Style(
		css.DisplayFlex(),
		css.Padding(css.Rem(2)),
		css.Hover(css.Bg("#222")),
		css.Disabled(css.Opacity(0.5)),
	)

	if s1.ClassName() != s2.ClassName() {
		t.Fatalf("expected deterministic identical class names: got %q vs %q", s1.ClassName(), s2.ClassName())
	}
	if !strings.HasPrefix(s1.ClassName(), "fw-") || len(s1.ClassName()) != 19 {
		t.Fatalf("got invalid class name %q, want fw-<16-hex>", s1.ClassName())
	}
	if s1.StyleClassName() != s1.ClassName() {
		t.Fatalf("StyleClassName %q != ClassName %q", s1.StyleClassName(), s1.ClassName())
	}

	entries := s1.StyleEntries()
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3", len(entries))
	}
	if entries[0].Layer != "fw-base" || !strings.Contains(entries[0].CSS, "padding:2rem") {
		t.Errorf("unexpected base entry: %+v", entries[0])
	}
	if entries[1].Layer != "fw-base-state" || !strings.Contains(entries[1].CSS, ":hover{background-color:#222}") {
		t.Errorf("unexpected state entry: %+v", entries[1])
	}
	if entries[2].Layer != "fw-disabled" || !strings.Contains(entries[2].CSS, ":disabled{opacity:0.5}") {
		t.Errorf("unexpected disabled entry: %+v", entries[2])
	}
}

func TestStyleNestedSheetAndVariants(t *testing.T) {
	base := css.Style(
		css.DisplayFlex(),
		css.Padding(css.Px(8)),
		css.Focus(css.Outline("2px solid blue")),
	)
	composed := css.Style(
		nil,
		base,
		css.Padding(css.Px(16)),
		css.Active(css.Opacity(0.8)),
		css.FocusVisible(css.Outline("2px solid red")),
		css.FocusWithin(css.BorderColor("green")),
		css.Before(css.RawDecl("content", `""`)),
		css.After(css.RawDecl("content", `""`)),
		css.Dark(css.Hover(css.Bg("#000"))),
		css.ReducedMotion(css.Transition("none")),
		css.AttrSel(`data-open="true"`, css.DisplayBlock()),
		css.AttrSel(`[aria-selected="true"]`, css.FontBold()),
		css.Media("(min-width: 768px)", css.FlexRow()),
		css.Container("(min-width: 400px)", css.GridCols(2)),
	)

	entries := composed.StyleEntries()
	if len(entries) < 10 {
		t.Fatalf("expected >=10 entries, got %d", len(entries))
	}
	if !strings.Contains(entries[0].CSS, "padding:16px") {
		t.Errorf("expected composed padding override, got %s", entries[0].CSS)
	}

	var sawDarkHover, sawReduced, sawAttr, sawMedia, sawContainer bool
	for _, e := range entries {
		if strings.Contains(e.CSS, "@media (prefers-color-scheme: dark){.") && strings.Contains(e.CSS, ":hover{") {
			sawDarkHover = true
		}
		if strings.Contains(e.CSS, "@media (prefers-reduced-motion: reduce)") {
			sawReduced = true
		}
		if strings.Contains(e.CSS, `[data-open="true"]`) {
			sawAttr = true
		}
		if strings.Contains(e.CSS, "@media (min-width: 768px)") {
			sawMedia = true
		}
		if strings.Contains(e.CSS, "@container (min-width: 400px)") {
			sawContainer = true
		}
	}
	if !sawDarkHover || !sawReduced || !sawAttr || !sawMedia || !sawContainer {
		t.Fatalf("missing expected variants: darkHover=%v reduced=%v attr=%v media=%v container=%v",
			sawDarkHover, sawReduced, sawAttr, sawMedia, sawContainer)
	}
}

func TestAttrSelNestedConjoinsInOrder(t *testing.T) {
	s := css.Style(css.AttrSel(`[data-size=sm]`, css.AttrSel(`[aria-pressed=true]`, css.RawDecl("display", "block"))))
	entries := s.StyleEntries()
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	want := `[data-size=sm][aria-pressed=true]{display:block}`
	if !strings.Contains(entries[0].CSS, want) {
		t.Errorf("got %q, want selector suffix %q", entries[0].CSS, want)
	}
}

func TestMergeSheets(t *testing.T) {
	cls, entries := css.MergeSheets()
	if cls != "" || len(entries) != 0 {
		t.Fatalf("empty MergeSheets: got (%q, %v), want empty", cls, entries)
	}

	s1 := css.Style(css.DisplayFlex(), css.Padding(css.Px(4)), css.Bg("red"))
	cls1, ent1 := css.MergeSheets(nil, s1)
	if cls1 != s1.ClassName() || len(ent1) != len(s1.StyleEntries()) {
		t.Fatalf("single sheet MergeSheets mismatch: got %q vs %q", cls1, s1.ClassName())
	}

	s2 := css.Style(css.Bg("blue"), css.Disabled(css.Opacity(0.4)))
	ext := view.StaticStyle{
		ClassName: "fw-ext",
		Entries: []view.StyleRuleEntry{
			{Hash: "fw-ext", Layer: "fw-base", CSS: ".fw-ext{color:white}"},
			{Hash: "fw-ext-dis", Layer: "fw-disabled", CSS: ".fw-ext:disabled{cursor:not-allowed}"},
		},
	}

	mergedCls, mergedEntries := css.MergeSheets(s1, s2, ext)
	if mergedCls == "" || mergedCls == s1.ClassName() {
		t.Fatalf("expected new merged class name, got %q", mergedCls)
	}
	if len(mergedEntries) != 2 {
		t.Fatalf("expected 2 merged entries (fw-base, fw-disabled), got %d: %+v", len(mergedEntries), mergedEntries)
	}
	if !strings.Contains(mergedEntries[0].CSS, "background-color:blue") || strings.Contains(mergedEntries[0].CSS, "background-color:red") {
		t.Errorf("expected last-write-wins bg:blue, got %s", mergedEntries[0].CSS)
	}
	if !strings.Contains(mergedEntries[0].CSS, "color:white") {
		t.Errorf("expected external StaticStyle color:white, got %s", mergedEntries[0].CSS)
	}
	if mergedEntries[1].Layer != "fw-disabled" {
		t.Errorf("expected fw-disabled layer, got %s", mergedEntries[1].Layer)
	}
}

func TestMergeSheetsNonSheetVariantsAndAtRules(t *testing.T) {
	base := css.Style(
		css.Bg("green"),
		css.Hover(css.Bg("red")),
	)
	ext := view.StaticStyle{
		ClassName: "fw-ext",
		Entries: []view.StyleRuleEntry{
			{Hash: "h1", Layer: "fw-base", CSS: ".fw-ext{color:white}"},
			{Hash: "h2", Layer: "fw-base-state", CSS: ".fw-ext:hover{background-color:blue}"},
			{Hash: "h3", Layer: "fw-base-state", CSS: `.fw-ext[data-open="true"]{display:block}`},
			{Hash: "h4", Layer: "fw-base-state", CSS: "@media (min-width: 768px){.fw-ext{padding:2rem}}"},
			{Hash: "h5", Layer: "fw-base-state", CSS: "@container (min-width: 400px){.fw-ext:hover{color:gold}}"},
			{Hash: "h6", Layer: "fw-base-state", CSS: "@media (prefers-color-scheme: dark){@media (min-width: 768px){.fw-ext:hover{background-color:#111}}}"},
			{Hash: "h7", Layer: "fw-disabled", CSS: "@media (prefers-color-scheme: dark){.fw-ext:disabled{opacity:0.3}}"},
		},
	}

	mergedCls, mergedEntries := css.MergeSheets(base, ext)
	if !strings.HasPrefix(mergedCls, "fw-") {
		t.Fatalf("expected merged fw- class, got %q", mergedCls)
	}

	byLayer := make(map[string][]string)
	for _, e := range mergedEntries {
		byLayer[e.Layer] = append(byLayer[e.Layer], e.CSS)
	}

	if len(byLayer["fw-base"]) != 1 {
		t.Fatalf("expected 1 fw-base entry, got %v", byLayer["fw-base"])
	}
	baseCSS := byLayer["fw-base"][0]
	if !strings.Contains(baseCSS, "background-color:green") || !strings.Contains(baseCSS, "color:white") {
		t.Fatalf("unexpected fw-base CSS: %s", baseCSS)
	}
	for _, leaked := range []string{"background-color:blue", "display:block", "padding:2rem", "color:gold", "#111", "opacity:0.3"} {
		if strings.Contains(baseCSS, leaked) {
			t.Errorf("variant declaration %q leaked into fw-base: %s", leaked, baseCSS)
		}
	}

	stateJoined := strings.Join(byLayer["fw-base-state"], "\n")
	for _, want := range []string{
		"." + mergedCls + ":hover{background-color:blue}",
		"." + mergedCls + `[data-open="true"]{display:block}`,
		"@media (min-width: 768px){." + mergedCls + "{padding:2rem}}",
		"@container (min-width: 400px){." + mergedCls + ":hover{color:gold}}",
		"@media (prefers-color-scheme: dark){@media (min-width: 768px){." + mergedCls + ":hover{background-color:#111}}}",
	} {
		if !strings.Contains(stateJoined, want) {
			t.Errorf("fw-base-state missing %q\ngot:\n%s", want, stateJoined)
		}
	}
	if strings.Contains(stateJoined, "background-color:red") {
		t.Errorf("expected :hover background-color:red to be overridden last-write-wins by blue, got:\n%s", stateJoined)
	}

	disabledJoined := strings.Join(byLayer["fw-disabled"], "\n")
	wantDisabled := "@media (prefers-color-scheme: dark){." + mergedCls + ":disabled{opacity:0.3}}"
	if !strings.Contains(disabledJoined, wantDisabled) {
		t.Errorf("fw-disabled missing %q\ngot:\n%s", wantDisabled, disabledJoined)
	}
}

func TestWhenAndWithWhenSublayer(t *testing.T) {
	active := rx.New(true)

	item := css.When(
		active.Get,
		css.Bg("yellow"),
		css.Hover(css.Bg("gold")),
		css.Disabled(css.Opacity(0.3)),
	)
	dyn, ok := item.(view.DynamicStyleItem)
	if !ok {
		t.Fatalf("expected view.DynamicStyleItem, got %T", item)
	}
	if !dyn.When(rx.Untracked()) {
		t.Fatalf("expected dyn.When to be true")
	}
	active.Set(false)
	if dyn.When(rx.Untracked()) {
		t.Fatalf("expected dyn.When to be false")
	}

	if len(dyn.Entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(dyn.Entries))
	}
	if dyn.Entries[0].Layer != "fw-when" || dyn.Entries[1].Layer != "fw-when-state" || dyn.Entries[2].Layer != "fw-disabled" {
		t.Fatalf("unexpected layers: %+v", dyn.Entries)
	}

	p0 := css.WithWhenSublayer(dyn.Entries, 0)
	p1 := css.WithWhenSublayer(dyn.Entries, 1)
	if p0[0].Layer != "fw-when.p0" || p0[1].Layer != "fw-when-state.p0" || p0[2].Layer != "fw-disabled" {
		t.Fatalf("unexpected p0 layers: %+v", p0)
	}
	if p1[0].Layer != "fw-when.p1" || p0[0].Hash == p1[0].Hash {
		t.Fatalf("expected distinct p1 hash and layer: p0=%+v p1=%+v", p0[0], p1[0])
	}
	if got := css.WithWhenSublayer(nil, 0); got != nil {
		t.Fatalf("expected nil for empty WithWhenSublayer, got %v", got)
	}

	// Verify MaxWhenSublayer and clamping for < 0 and > MaxWhenSublayer.
	if css.MaxWhenSublayer != 7 {
		t.Fatalf("MaxWhenSublayer = %d, want 7", css.MaxWhenSublayer)
	}
	neg := css.WithWhenSublayer(dyn.Entries, -5)
	if neg[0].Layer != "fw-when.p0" || neg[1].Layer != "fw-when-state.p0" {
		t.Fatalf("negative priority not clamped to p0: %+v", neg)
	}
	p7 := css.WithWhenSublayer(dyn.Entries, css.MaxWhenSublayer)
	over := css.WithWhenSublayer(dyn.Entries, 99)
	if p7[0].Layer != "fw-when.p7" || over[0].Layer != "fw-when.p7" || over[1].Layer != "fw-when-state.p7" {
		t.Fatalf("over-max priority not clamped to p7: p7=%+v over=%+v", p7, over)
	}
	if over[0].Hash != p7[0].Hash {
		t.Fatalf("clamped hash mismatch: got %q, want %q", over[0].Hash, p7[0].Hash)
	}

	nilWhen := css.When(nil, css.DisplayNone()).(view.DynamicStyleItem)
	if nilWhen.When(rx.Untracked()) {
		t.Fatalf("expected nil cond to evaluate false")
	}
}

func TestBindVarsAndSecurityValidation(t *testing.T) {
	w := rx.New(42.5)
	p := rx.New(75.0)
	c := rx.New("#336699")

	bPx := css.BindPx("--width", w.Get).(view.DynamicCSSVarItem)
	bPct := css.BindPercent("--progress", p.Get).(view.DynamicCSSVarItem)
	bProp := css.BindProp("--accent", c.Get).(view.DynamicCSSVarItem)

	if bPx.Eval(rx.Untracked()) != "42.5px" {
		t.Errorf("BindPx: got %q, want 42.5px", bPx.Eval(rx.Untracked()))
	}
	if bPct.Eval(rx.Untracked()) != "75%" {
		t.Errorf("BindPercent: got %q, want 75%%", bPct.Eval(rx.Untracked()))
	}
	if bProp.Eval(rx.Untracked()) != "#336699" {
		t.Errorf("BindProp: got %q, want #336699", bProp.Eval(rx.Untracked()))
	}

	// Nil getters
	if css.BindPx("--x", nil).(view.DynamicCSSVarItem).Eval(nil) != "0px" {
		t.Errorf("expected 0px for nil BindPx")
	}
	if css.BindPercent("--x", nil).(view.DynamicCSSVarItem).Eval(nil) != "0%" {
		t.Errorf("expected 0%% for nil BindPercent")
	}
	if css.BindProp("--x", nil).(view.DynamicCSSVarItem).Eval(nil) != "" {
		t.Errorf("expected empty for nil BindProp")
	}

	// Malicious runtime value in BindProp
	c.Set("red; } body { display: none")
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		_ = bProp.Eval(rx.Untracked())
	})

	// Invalid var names
	for _, badName := range []string{"", "x", "--", "--a$b", "--a b", "-foo"} {
		assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
			_ = css.BindPx(badName, nil)
		})
	}

	// UnsafeExternalClass
	ext := css.UnsafeExternalClass("language-go").(view.ExternalClassItem)
	if ext.ClassName != "language-go" {
		t.Errorf("got %q, want language-go", ext.ClassName)
	}
}

func TestRawDeclAndEscapeCSS(t *testing.T) {
	if got := css.EscapeCSS("color:red"); got != "color:red" {
		t.Errorf("EscapeCSS clean: got %q", got)
	}
	if got := css.EscapeCSS("content:'</script>'"); got != `content:'<\/script>'` {
		t.Errorf("EscapeCSS </: got %q", got)
	}

	valid := css.RawDecl("content", `'hello "world"'`)
	s := css.Style(valid)
	if !strings.Contains(s.StyleEntries()[0].CSS, `content:'hello "world"'`) {
		t.Errorf("unexpected RawDecl output: %s", s.StyleEntries()[0].CSS)
	}

	badPayloads := []struct {
		prop string
		val  string
	}{
		{"", "1px"},
		{"bad prop", "1px"},
		{"color", ""},
		{"color", "red; background:blue"},
		{"color", "red { }"},
		{"color", "red }"},
		{"color", "</style><script>alert(1)</script>"},
		{"color", "</STYLE>"},
		{"background", "url(javascript:alert(1))"},
		{"background", "URL(https://evil.test/x)"},
		{"background", `\u\r\l(https://evil)`},
		{"background", `u\72l(https://evil)`},
		{"background", `a\b`},
		{"background", "image-set(url(https://evil.test/x) 1x)"},
		{"background", "IMAGE-SET(https://evil.test/x)"},
		{"background", "-webkit-image-set(https://evil.test/x)"},
		{"width", "expression(alert(1))"},
		{"width", "EXPRESSION(1+1)"},
		{"content", `"unclosed`},
		{"content", `'unclosed`},
		{"content", `trailing\`},
		{"content", "nul\x00byte"},
	}
	for _, tc := range badPayloads {
		assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
			_ = css.RawDecl(tc.prop, tc.val)
		})
	}
}

func TestTypedWidgetDeclarationHelpers(t *testing.T) {
	tests := []struct {
		name string
		rule css.Rule
		want string
	}{
		{"animation", css.Animation("pulse 1s ease-in-out"), "animation:pulse 1s ease-in-out"},
		{"inset inline start", css.InsetInlineStart(css.Px(4)), "inset-inline-start:4px"},
		{"inset inline end", css.InsetInlineEnd(css.Zero), "inset-inline-end:0"},
		{"inset block start", css.InsetBlockStart(css.Auto), "inset-block-start:auto"},
		{"inset block end", css.InsetBlockEnd(css.Var("--offset")), "inset-block-end:var(--offset)"},
		{"outline offset", css.OutlineOffset(css.Px(2)), "outline-offset:2px"},
		{"custom property", css.CustomProp("--card-gap", "8px"), "--card-gap:8px"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := css.Style(tt.rule).StyleEntries()[0].CSS
			if !strings.Contains(got, tt.want) {
				t.Errorf("got %q, want declaration %q", got, tt.want)
			}
		})
	}
	t.Run("invalid animation is rejected", func(t *testing.T) {
		assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
			_ = css.Animation("pulse; color: red")
		})
	})
	t.Run("invalid custom property is rejected", func(t *testing.T) {
		tests := []struct {
			name string
			fn   func()
		}{
			{"name without dashes", func() { _ = css.CustomProp("gap", "8px") }},
			{"name with semicolon", func() { _ = css.CustomProp("--gap;x", "8px") }},
			{"value with brace", func() { _ = css.CustomProp("--gap", "8px}") }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				assertPanicsCode(t, errcode.SecRawCSSEscape, tt.fn)
			})
		}
	})
}

func TestGlobalRulesAndSink(t *testing.T) {
	globals := []css.GlobalRule{
		css.ImportLayered("https://fonts.example.com/inter.css", css.LayerReset),
		css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
		css.RootVars(css.VarDecl{Name: "--bg", Value: "#fff"}, css.VarDecl{Name: "--fg", Value: "#111"}),
		css.Theme(`[data-theme="dark"]`, css.VarDecl{Name: "--bg", Value: "#111"}),
		css.FontFace(css.FontFaceDef{
			Family:  "Inter",
			Src:     `url("/fonts/inter.woff2") format("woff2")`,
			Weight:  "400",
			Style:   "normal",
			Display: "swap",
		}),
		css.Keyframes("fadeIn",
			css.KeyframeStop{Offset: "0%", Rules: []css.Rule{css.Opacity(0)}},
			css.KeyframeStop{Offset: "100%", Rules: []css.Rule{css.Opacity(1)}},
		),
	}

	renderedGlobals := css.RenderGlobalCSS(globals)
	for _, want := range []string{
		`@import url("https://fonts.example.com/inter.css") layer(fw-reset);`,
		`@layer fw-reset{*,*::before,*::after{box-sizing:border-box;margin:0}[hidden]{display:none!important}}`,
		`@layer fw-tokens{:root{--bg:#fff;--fg:#111}[data-theme="dark"]{--bg:#111}}`,
		`@font-face{font-family:Inter;`,
		`@keyframes fadeIn{0%{opacity:0}100%{opacity:1}}`,
	} {
		if !strings.Contains(renderedGlobals, want) {
			t.Errorf("RenderGlobalCSS missing %q in:\n%s", want, renderedGlobals)
		}
	}

	sink := css.NewSink(globals...)
	s1 := css.Style(css.DisplayFlex(), css.Hover(css.Bg("#eee")), css.Disabled(css.Opacity(0.5)))
	s2 := css.Style(css.DisplayFlex(), css.Hover(css.Bg("#eee")), css.Disabled(css.Opacity(0.5))) // duplicate

	sink.AddEntries(s1.StyleEntries())
	sink.AddEntries(s2.StyleEntries())

	w0 := css.When(nil, css.Bg("red")).(view.DynamicStyleItem)
	w1 := css.When(nil, css.Bg("blue")).(view.DynamicStyleItem)
	sink.AddEntries(css.WithWhenSublayer(w1.Entries, 1))
	sink.AddEntries(css.WithWhenSublayer(w0.Entries, 0))

	sink.AddVarRule("7", "--x", "10px")
	sink.AddVarRule("7", "--x", "20px") // overwrite same scope+var

	hashes := sink.Hashes()
	if len(hashes) != 5 { // 3 from s1 + 1 from w1 + 1 from w0
		t.Fatalf("expected 5 deduplicated hashes, got %d (%v)", len(hashes), hashes)
	}

	out := sink.Render()
	if !strings.HasPrefix(out, css.LayerPrelude) {
		t.Fatalf("Sink.Render must start with LayerPrelude")
	}
	idxBase := strings.Index(out, "@layer fw-base{")
	idxState := strings.Index(out, "@layer fw-base-state{")
	idxP0 := strings.Index(out, "@layer fw-when.p0{")
	idxP1 := strings.Index(out, "@layer fw-when.p1{")
	idxDis := strings.Index(out, "@layer fw-disabled{")
	if !(idxBase < idxState && idxState < idxP0 && idxP0 < idxP1 && idxP1 < idxDis) {
		t.Fatalf("layers out of order: base=%d state=%d p0=%d p1=%d dis=%d\n%s",
			idxBase, idxState, idxP0, idxP1, idxDis, out)
	}
	if !strings.Contains(out, `[data-fw="7"]{--x:20px}`) {
		t.Errorf("expected updated var rule in Sink.Render: %s", out)
	}

	// Test AddGlobal, empty Render, Hashes on empty Sink, and fw-when-state sublayers
	emptySink := css.NewSink()
	if emptySink.Hashes() != nil {
		t.Errorf("expected nil hashes on empty sink")
	}
	if emptySink.Render() != css.LayerPrelude {
		t.Errorf("expected LayerPrelude on empty sink")
	}
	emptySink.AddGlobal(css.Reset(css.Margin(css.Zero), css.ReducedMotion(css.Transition("none"))))
	emptySink.AddEntries(css.WithWhenSublayer(
		css.When(nil, css.Hover(css.Bg("pink"))).(view.DynamicStyleItem).Entries,
		0,
	))
	emptySink.AddEntries(css.WithWhenSublayer(
		css.When(nil, css.Hover(css.Bg("cyan"))).(view.DynamicStyleItem).Entries,
		1,
	))
	emptySink.AddEntries([]view.StyleRuleEntry{
		{Hash: "fw-reset-1", Layer: "fw-reset", CSS: "*{margin:0}"},
		{Hash: "fw-tok-1", Layer: "fw-tokens", CSS: ":root{--a:1}"},
		{Hash: "fw-custom-1", Layer: "custom-layer", CSS: ".x{color:red}"},
	})
	rendered2 := emptySink.Render()
	if !strings.Contains(rendered2, "@layer fw-when-state.p0{") || !strings.Contains(rendered2, "@layer fw-when-state.p1{") {
		t.Errorf("expected fw-when-state sublayers in %s", rendered2)
	}

	if got := css.RenderGlobalCSS(nil); got != "" {
		t.Errorf("expected empty RenderGlobalCSS(nil), got %q", got)
	}
	if got := css.RenderGlobalCSS([]css.GlobalRule{
		nil,
		css.Theme(":root"),
		css.FontFace(css.FontFaceDef{}),
		css.Keyframes("empty"),
	}); got != "" {
		t.Errorf("expected empty RenderGlobalCSS for empty rules, got %q", got)
	}

	// Invalid selector/query panics
	for _, fn := range []func(){
		func() { _ = css.AttrSel("") },
		func() { _ = css.AttrSel("a;b") },
		func() { _ = css.AttrSel("</style>") },
		func() { _ = css.AttrSel(`"unclosed`) },
		func() { _ = css.AttrSel("[x], *") },
		func() { _ = css.AttrSel("x, *") },
		func() { _ = css.AttrSel(`[x="1"], [y="2"]`) },
		func() { _ = css.AttrSel(`data-x="a\}b"`) },
		func() { _ = css.Media("screen\x00") },
		func() { _ = css.Container(`bad\`) },
		func() { _ = css.Theme("{bad}", css.VarDecl{Name: "--a", Value: "1"}) },
		func() { _ = css.ImportLayered("https://x.test/a.css", css.Layer(99)) },
		func() { _ = css.ImportLayered("bad;url", css.LayerReset) },
		func() { _ = css.Keyframes("bad name") },
		func() { _ = css.Keyframes("ok", css.KeyframeStop{Offset: "0%;"}) },
		// FontFace injection payloads across all fields
		func() { _ = css.FontFace(css.FontFaceDef{Family: "Inter; } body { display:none"}) },
		func() { _ = css.FontFace(css.FontFaceDef{Family: `Inter</style><script>alert(1)</script>`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Family: `Inter\0022`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Weight: "400} body{color:red"}) },
		func() { _ = css.FontFace(css.FontFaceDef{Style: "normal; color:red"}) },
		func() { _ = css.FontFace(css.FontFaceDef{Display: "swap\\"}) },
		func() { _ = css.FontFace(css.FontFaceDef{UnicodeRange: "U+0-FF; } *{}"}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url("/f.woff2"); } body { display:none`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url("/f.woff2")</style><script>alert(1)</script>`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url("javascript:alert(1)")`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url(vbscript:msgbox(1))`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url("data:text/html,<script>alert(1)</script>")`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url("data:font/woff2;base64,AAA;evil")`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `\75rl("/f.woff2")`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url("/f.woff2") { color:red }`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `expression(alert(1))`}) },
		func() { _ = css.FontFace(css.FontFaceDef{Src: `url("/f.woff2") format("woff2") trailing`}) },
	} {
		assertPanicsCode(t, errcode.SecRawCSSEscape, fn)
	}

	// Valid FontFace variants (local, https, http, relative, data:font/, unicode-range)
	validFonts := css.RenderGlobalCSS([]css.GlobalRule{
		css.FontFace(css.FontFaceDef{
			Family:       `"Inter Var"`,
			Src:          `local("Inter"), url("https://cdn.example.com/inter.woff2") format("woff2"), url('./inter.woff') format('woff'), url(../f.ttf), url("http://cdn.example.com/f.otf")`,
			Weight:       "100 900",
			Style:        "normal",
			Display:      "swap",
			UnicodeRange: "U+0000-00FF, U+0131",
		}),
		css.FontFace(css.FontFaceDef{
			Family: "EmbeddedFont",
			Src:    `url("data:font/woff2;base64,d09GMgABAAAA") format("woff2")`,
		}),
	})
	if !strings.Contains(validFonts, `data:font/woff2;base64,d09GMgABAAAA`) || !strings.Contains(validFonts, `unicode-range:U+0000-00FF, U+0131`) {
		t.Errorf("valid FontFace output missing expected content: %s", validFonts)
	}

	// Quoted comma inside AttrSel attribute value remains allowed
	quotedComma := css.Style(css.AttrSel(`data-list="a,b"`, css.DisplayBlock()))
	if !strings.Contains(quotedComma.StyleEntries()[0].CSS, `[data-list="a,b"]`) {
		t.Errorf("expected quoted comma AttrSel to compile, got %+v", quotedComma.StyleEntries())
	}

	// GridCols clamping
	if s := css.Style(css.GridCols(0)); !strings.Contains(s.StyleEntries()[0].CSS, "repeat(1,minmax(0,1fr))") {
		t.Errorf("expected GridCols(0) clamped to 1, got %s", s.StyleEntries()[0].CSS)
	}
}

func TestImportLayeredStrictURLValidation(t *testing.T) {
	validURLs := []string{
		"https://fonts.example.com/inter.css",
		"HTTPS://cdn.example.com/theme.css?v=1",
		"http://localhost:8080/app.css",
		"/static/styles.css",
		"./local.css",
		"../shared/reset.css",
	}
	for _, u := range validURLs {
		got := css.RenderGlobalCSS([]css.GlobalRule{css.ImportLayered(u, css.LayerReset)})
		want := `@import url("` + u + `") layer(fw-reset);`
		if got != want {
			t.Errorf("ImportLayered(%q) = %q, want %q", u, got, want)
		}
	}

	badURLs := []string{
		"",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:text/css,body{color:red}",
		"data:font/woff2;base64,d09GMgABAAAA",
		"ftp://cdn.example.com/a.css",
		"relative/no-prefix.css",
		`https://a.test/a.css") layer(fw-disabled) /*"`,
		`https://a.test/a.css'`,
		`https://a.test/a.css with space`,
		"https://a.test/a.css\t",
		"https://a.test/a.css\n@import",
		"https://a.test/a.css\x00",
		"https://a.test/a.css\x7f",
		"https://a.test/a.css;evil",
		"https://a.test/a.css{}",
		`https://a.test/a.css\escape`,
		"https://a.test/a.css</style><script>alert(1)</script>",
		"https://a.test/a.css>",
	}
	for _, u := range badURLs {
		assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
			_ = css.ImportLayered(u, css.LayerReset)
		})
	}
}

func TestAllPropertyHelpers(t *testing.T) {
	s := css.Style(
		css.DisplayGrid(),
		css.DisplayBlock(),
		css.DisplayInlineFlex(),
		css.DisplayNone(),
		css.DisplayFlex(),
		css.FlexRow(),
		css.FlexCol(),
		css.FlexWrap(),
		css.Flex1(),
		css.ItemsCenter(),
		css.ItemsStart(),
		css.ItemsEnd(),
		css.JustifyCenter(),
		css.JustifyBetween(),
		css.JustifyStart(),
		css.JustifyEnd(),
		css.GridCols(3),
		css.Width(css.Px(100)),
		css.WidthFull(),
		css.MaxWidth(css.Rem(40)),
		css.MinWidth(css.Px(10)),
		css.Height(css.Px(50)),
		css.HeightFull(),
		css.MinHeightScreen(),
		css.PaddingTop(css.Px(1)),
		css.PaddingRight(css.Px(2)),
		css.PaddingBottom(css.Px(3)),
		css.PaddingLeft(css.Px(4)),
		css.PaddingX(css.Px(5)),
		css.PaddingY(css.Px(6)),
		css.Margin(css.Px(7)),
		css.MarginX(css.Px(8)),
		css.MarginY(css.Px(9)),
		css.MarginAuto(),
		css.Gap(css.Rem(1)),
		css.FontSize(css.Px(14)),
		css.FontSizeXS(),
		css.FontSizeSM(),
		css.FontSizeBase(),
		css.FontSizeLG(),
		css.FontSizeXL(),
		css.FontSize2XL(),
		css.FontSize3XL(),
		css.FontSize4XL(),
		css.FontSize5XL(),
		css.FontNormal(),
		css.FontMedium(),
		css.FontSemibold(),
		css.FontBold(),
		css.FontMono(),
		css.FontSans(),
		css.LineHeight("1.5"),
		css.TextAlign("center"),
		css.TextDecoration("none"),
		css.Color("#111"),
		css.Bg("#fff"),
		css.Border("1px solid #ccc"),
		css.BorderColor("#ddd"),
		css.BorderWidth(css.Px(2)),
		css.Radius(css.Px(6)),
		css.RadiusFull(),
		css.Shadow("0 1px 2px rgba(0,0,0,0.1)"),
		css.Opacity(0.9),
		css.CursorPointer(),
		css.CursorNotAllowed(),
		css.Position("relative"),
		css.Top(css.Zero),
		css.Right(css.Zero),
		css.Bottom(css.Zero),
		css.Left(css.Zero),
		css.ZIndex(10),
		css.Overflow("hidden"),
		css.Transition("opacity 200ms"),
		css.TransitionAll(),
		css.Transform("translateY(0)"),
		css.SROnly(),
		css.ViewTransitionName("card"),
		css.PointerEvents("none"),
		css.UserSelect("none"),
		css.BoxSizing("border-box"),
		css.ListStyle("none"),
		css.Outline("none"),
		css.WhiteSpace("nowrap"),
	)
	if len(s.StyleEntries()) == 0 || s.ClassName() == "" {
		t.Fatalf("expected compiled sheet")
	}

	// Verify ValidateCSSValue error type directly
	if err := css.ValidateCSSValue("10px"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var fwErr *errcode.Error
	if err := css.ValidateCSSValue("10px; evil"); !errors.As(err, &fwErr) || fwErr.Code != errcode.SecRawCSSEscape {
		t.Fatalf("expected SecRawCSSEscape, got %v", err)
	}
}

func TestBgGradientsBackgroundAndFontFamily(t *testing.T) {
	// Plain color continues to emit background-color for full v1.0 compatibility.
	plain := css.Style(css.Bg("#2563eb"))
	if got := plain.StyleEntries()[0].CSS; !strings.Contains(got, "background-color:#2563eb") {
		t.Fatalf("css.Bg plain color got %q, want background-color", got)
	}

	// All CSS gradient functions emit background so browsers render them.
	gradients := []string{
		"linear-gradient(90deg, #000080, #1084d0)",
		"linear-gradient(135deg, #2563eb 0%, #38bdf8 100%)",
		"RADIAL-GRADIENT(circle at top, rgba(37,99,235,0.2), transparent)",
		"conic-gradient(from 90deg, #2563eb, #22c55e, #2563eb)",
		"repeating-linear-gradient(45deg, #111 0 8px, #222 8px 16px)",
		"repeating-radial-gradient(circle, #000 0 4px, #333 4px 8px)",
		"repeating-conic-gradient(#000 0 15deg, #222 15deg 30deg)",
	}
	for _, g := range gradients {
		sh := css.Style(css.Bg(g))
		got := sh.StyleEntries()[0].CSS
		if !strings.Contains(got, "background:"+g) || strings.Contains(got, "background-color:") {
			t.Fatalf("css.Bg(%q) got %q, want background: shorthand", g, got)
		}
	}

	// rgba(...) and var(...) remain background-color.
	for _, colorVal := range []string{"rgba(0, 128, 128, 0.75)", "var(--surface-bg)"} {
		sh := css.Style(css.Bg(colorVal))
		got := sh.StyleEntries()[0].CSS
		if !strings.Contains(got, "background-color:"+colorVal) {
			t.Fatalf("css.Bg(%q) got %q, want background-color", colorVal, got)
		}
	}

	// Background shorthand helper.
	bgSh := css.Style(css.Background("linear-gradient(to right, #0f172a, #1e293b)"))
	if got := bgSh.StyleEntries()[0].CSS; !strings.Contains(got, "background:linear-gradient(to right, #0f172a, #1e293b)") {
		t.Fatalf("css.Background got %q", got)
	}

	// FontFamily helper accepts quoted & unquoted font stacks and rejects injection.
	ff := css.Style(css.FontFamily(`"Inter", 'Noto Sans', system-ui, sans-serif`))
	if got := ff.StyleEntries()[0].CSS; !strings.Contains(got, `font-family:"Inter", 'Noto Sans', system-ui, sans-serif`) {
		t.Fatalf("css.FontFamily got %q", got)
	}

	for _, bad := range []string{
		"linear-gradient(red, blue); position: fixed",
		"url(https://evil.example/x.png)",
		`"Inter"; } body { display: none }`,
	} {
		func(val string) {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic for unsafe css value %q", val)
				}
			}()
			_ = css.Style(css.Bg(val))
		}(bad)
	}
}

func TestBareRuleAsViewStyleItemAndMerge(t *testing.T) {
	decl := css.Padding(css.Px(16))
	multi := css.SROnly()
	padX := css.PaddingX(css.Px(8))
	hover := css.Hover(css.Bg("#006060"))
	media := css.Media("(min-width: 768px)", css.FlexRow())
	dis := css.Disabled(css.Opacity(0.5))

	// Every bare css.Rule satisfies view.Item and view.StyleItem, and never view.Node
	// or view.ExternalClassItem.
	for i, r := range []css.Rule{decl, multi, padX, hover, media, dis} {
		var item view.Item = r
		si, ok := item.(view.StyleItem)
		if !ok {
			t.Fatalf("rule[%d] does not satisfy view.StyleItem", i)
		}
		if _, isNode := item.(view.Node); isNode {
			t.Fatalf("rule[%d] must not satisfy view.Node", i)
		}
		if _, isExt := item.(view.ExternalClassItem); isExt {
			t.Fatalf("rule[%d] must not match concrete view.ExternalClassItem", i)
		}

		expected := css.Style(r)
		if si.StyleClassName() != expected.ClassName() {
			t.Fatalf("rule[%d] StyleClassName=%q, want %q", i, si.StyleClassName(), expected.ClassName())
		}
		gotEntries := si.StyleEntries()
		wantEntries := expected.StyleEntries()
		if len(gotEntries) != len(wantEntries) || gotEntries[0] != wantEntries[0] {
			t.Fatalf("rule[%d] StyleEntries=%+v, want %+v", i, gotEntries, wantEntries)
		}

		// Single-item MergeSheets fast-path must also match css.Style(r).
		mCls, mEntries := css.MergeSheets(si)
		if mCls != expected.ClassName() || len(mEntries) != len(wantEntries) || mEntries[0] != wantEntries[0] {
			t.Fatalf("rule[%d] single MergeSheets=(%q, %+v), want (%q, %+v)", i, mCls, mEntries, expected.ClassName(), wantEntries)
		}
	}

	// Merging bare rules directly produces the EXACT same class name and entries
	// as wrapping them in css.Style(...).
	bareCls, bareEntries := css.MergeSheets(
		css.Padding(css.Px(16)),
		css.Bg("#008080"),
		css.PaddingX(css.Px(12)),
		css.Hover(css.Bg("#006060")),
		css.Media("(min-width: 768px)", css.FlexRow()),
		css.Disabled(css.Opacity(0.5)),
	)
	styled := css.Style(
		css.Padding(css.Px(16)),
		css.Bg("#008080"),
		css.PaddingX(css.Px(12)),
		css.Hover(css.Bg("#006060")),
		css.Media("(min-width: 768px)", css.FlexRow()),
		css.Disabled(css.Opacity(0.5)),
	)
	if bareCls != styled.ClassName() {
		t.Fatalf("bare MergeSheets class=%q != css.Style class=%q", bareCls, styled.ClassName())
	}
	wantEntries := styled.StyleEntries()
	if len(bareEntries) != len(wantEntries) {
		t.Fatalf("bare MergeSheets entries=%d != css.Style entries=%d", len(bareEntries), len(wantEntries))
	}
	for i := range wantEntries {
		if bareEntries[i] != wantEntries[i] {
			t.Fatalf("entry[%d] mismatch:\ngot:  %+v\nwant: %+v", i, bareEntries[i], wantEntries[i])
		}
	}

	// Mixing a compiled Sheet with bare css.Rule overrides resolves last-write-wins identically.
	base := css.Style(css.Padding(css.Px(8)), css.Bg("#008080"), css.Hover(css.Bg("#004040")))
	mixedCls, mixedEntries := css.MergeSheets(base, css.Bg("#1084d0"), css.Hover(css.Bg("#000080")), css.SROnly())
	expectedMixed := css.Style(base, css.Bg("#1084d0"), css.Hover(css.Bg("#000080")), css.SROnly())
	if mixedCls != expectedMixed.ClassName() {
		t.Fatalf("mixed MergeSheets class=%q != css.Style class=%q", mixedCls, expectedMixed.ClassName())
	}
	if len(mixedEntries) != len(expectedMixed.StyleEntries()) {
		t.Fatalf("mixed MergeSheets entries len=%d != %d", len(mixedEntries), len(expectedMixed.StyleEntries()))
	}
}

func TestValidateCSSValueBreakoutRejections(t *testing.T) {
	// Comment open, unbalanced parens/brackets, and newlines inside quotes must all be rejected.
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() { _ = css.Color("red/*") })
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() { _ = css.Bg("linear-gradient(red,blue") })
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() { _ = css.FontFamily("x[") })
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() { _ = css.FontFamily("\"a\nb\"") })

	for _, bad := range []string{
		"red/*",
		`"red/*"`,
		"linear-gradient(red,blue",
		"x[",
		"(",
		")",
		"]",
		"([)]",
		"\"a\nb\"",
		"'a\rb'",
		"\"a\fb\"",
	} {
		if err := css.ValidateCSSValue(bad); err == nil {
			t.Errorf("ValidateCSSValue(%q) = nil, want error", bad)
		}
	}

	// Valid CSS values with '/', balanced '()'/'[]', and newlines outside quotes must still pass.
	for _, good := range []string{
		"rgb(255 0 0 / 0.5)",
		"linear-gradient(90deg, #000080, #1084d0)",
		"[main-start] 1fr [main-end]",
		"\"a b\"\n\"c d\"",
	} {
		if err := css.ValidateCSSValue(good); err != nil {
			t.Errorf("ValidateCSSValue(%q) = %v, want nil", good, err)
		}
	}

	// tw.Class("bg-[red/*]") must be rejected.
	if _, err := tw.Parse("bg-[red/*]"); err == nil {
		t.Fatalf("tw.Parse(\"bg-[red/*]\") = nil, want error")
	}
	if twLenientClassParsing {
		// Production builds drop the malformed token rather than panicking,
		// so the class must carry no rules.
		if got, want := tw.Class("bg-[red/*]").ClassName(), tw.Class("").ClassName(); got != want {
			t.Fatalf("tw.Class(\"bg-[red/*]\").ClassName() = %q, want %q (token dropped)", got, want)
		}
		return
	}
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatalf("expected tw.Class(\"bg-[red/*]\") to panic")
			}
		}()
		_ = tw.Class("bg-[red/*]")
	}()
}

func TestResponsiveBreakpointCascadeOrder(t *testing.T) {
	rev := tw.Class("md:p-4 sm:p-2")
	fwd := tw.Class("sm:p-2 md:p-4")

	if rev.ClassName() != fwd.ClassName() {
		t.Fatalf("responsive class hash mismatch: md-first=%q vs sm-first=%q", rev.ClassName(), fwd.ClassName())
	}
	entries := rev.StyleEntries()
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries for md:p-4 sm:p-2, got %d: %+v", len(entries), entries)
	}
	if !strings.Contains(entries[0].CSS, "@media (min-width: 640px)") {
		t.Fatalf("entries[0] = %q, want 640px first", entries[0].CSS)
	}
	if !strings.Contains(entries[1].CSS, "@media (min-width: 768px)") {
		t.Fatalf("entries[1] = %q, want 768px second", entries[1].CSS)
	}

	// Non-breakpoint variants keep order before ascending min-width breakpoints,
	// and stacked dark + responsive variants also sort ascending.
	mixed := css.Style(
		css.Media("(min-width: 1024px)", css.Padding(css.Px(24))),
		css.Hover(css.Bg("#eee")),
		css.Dark(css.Media("(min-width: 768px)", css.Bg("#222"))),
		css.Media("(min-width: 640px)", css.Padding(css.Px(12))),
		css.Dark(css.Media("(min-width: 640px)", css.Bg("#111"))),
	)
	mEntries := mixed.StyleEntries()
	if len(mEntries) != 5 {
		t.Fatalf("expected 5 mixed entries, got %d: %+v", len(mEntries), mEntries)
	}
	if !strings.Contains(mEntries[0].CSS, ":hover") {
		t.Fatalf("expected :hover first, got %q", mEntries[0].CSS)
	}
	if !strings.Contains(mEntries[1].CSS, "640px") || !strings.Contains(mEntries[2].CSS, "640px") {
		t.Fatalf("expected both 640px variants before 768px, got [1]=%q [2]=%q", mEntries[1].CSS, mEntries[2].CSS)
	}
	if !strings.Contains(mEntries[3].CSS, "768px") {
		t.Fatalf("expected 768px at index 3, got %q", mEntries[3].CSS)
	}
	if !strings.Contains(mEntries[4].CSS, "1024px") {
		t.Fatalf("expected 1024px at index 4, got %q", mEntries[4].CSS)
	}
}

func TestGridHelpersAndValidation(t *testing.T) {
	// GridRows clamping (matches GridCols)
	if got := css.Style(css.GridRows(3)).StyleEntries()[0].CSS; !strings.Contains(got, "grid-template-rows:repeat(3,minmax(0,1fr))") {
		t.Errorf("GridRows(3) got %q", got)
	}
	for _, n := range []int{0, -1, -10} {
		if got := css.Style(css.GridRows(n)).StyleEntries()[0].CSS; !strings.Contains(got, "grid-template-rows:repeat(1,minmax(0,1fr))") {
			t.Errorf("GridRows(%d) not clamped to 1: got %q", n, got)
		}
	}

	cases := []struct {
		name string
		rule css.Rule
		want string
	}{
		{"GridTemplateCols", css.GridTemplateCols("240px minmax(0, 1fr)"), "grid-template-columns:240px minmax(0, 1fr)"},
		{"GridTemplateRows", css.GridTemplateRows("auto minmax(0, 1fr)"), "grid-template-rows:auto minmax(0, 1fr)"},
		{"GridTemplateAreas", css.GridTemplateAreas("\"header header\"\n\"nav main\""), "grid-template-areas:\"header header\"\n\"nav main\""},
		{"GridColSpan", css.GridCol("1 / -1"), "grid-column:1 / -1"},
		{"GridColKeyword", css.GridCol("span 2"), "grid-column:span 2"},
		{"GridRow", css.GridRow("2 / span 3"), "grid-row:2 / span 3"},
		{"GridArea", css.GridArea("main"), "grid-area:main"},
		{"GridAutoFlow", css.GridAutoFlow("row dense"), "grid-auto-flow:row dense"},
		{"GridAutoCols", css.GridAutoCols("minmax(120px, auto)"), "grid-auto-columns:minmax(120px, auto)"},
		{"GridAutoRows", css.GridAutoRows("minmax(48px, auto)"), "grid-auto-rows:minmax(48px, auto)"},
		{"PlaceItems", css.PlaceItems("center stretch"), "place-items:center stretch"},
		{"PlaceContent", css.PlaceContent("space-between center"), "place-content:space-between center"},
		{"PlaceSelf", css.PlaceSelf("end start"), "place-self:end start"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := css.Style(css.DisplayGrid(), tc.rule)
			got := s.StyleEntries()[0].CSS
			if !strings.Contains(got, tc.want) {
				t.Fatalf("%s: got %q, want substring %q", tc.name, got, tc.want)
			}
		})
	}

	// Every string-accepting grid helper must validate via propDecl and reject injection payloads.
	gridFns := []struct {
		name string
		fn   func(string) css.Rule
	}{
		{"GridTemplateCols", css.GridTemplateCols},
		{"GridTemplateRows", css.GridTemplateRows},
		{"GridTemplateAreas", css.GridTemplateAreas},
		{"GridCol", css.GridCol},
		{"GridRow", css.GridRow},
		{"GridArea", css.GridArea},
		{"GridAutoFlow", css.GridAutoFlow},
		{"GridAutoCols", css.GridAutoCols},
		{"GridAutoRows", css.GridAutoRows},
		{"PlaceItems", css.PlaceItems},
		{"PlaceContent", css.PlaceContent},
		{"PlaceSelf", css.PlaceSelf},
	}
	badPayloads := []string{
		"",
		"1fr; color: red",
		"1fr { background: red }",
		"1fr } body { display: none",
		"url(https://evil.example/x)",
		"URL(javascript:alert(1))",
		"</style><script>alert(1)</script>",
	}
	for _, gf := range gridFns {
		for _, payload := range badPayloads {
			assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
				_ = gf.fn(payload)
			})
		}
	}
}

func TestGridTrackBuilders(t *testing.T) {
	trackCases := []struct {
		name string
		got  css.GridTrack
		want css.GridTrack
	}{
		{"AutoTrack", css.AutoTrack, "auto"},
		{"MinContent", css.MinContent, "min-content"},
		{"MaxContent", css.MaxContent, "max-content"},
		{"FrInt", css.Fr(1), "1fr"},
		{"FrFloat", css.Fr(1.5), "1.5fr"},
		{"FrZero", css.Fr(0), "0fr"},
		{"FrNegZero", css.Fr(math.Copysign(0, -1)), "0fr"},
		{"FrNeg", css.Fr(-2), "0fr"},
		{"FrNaN", css.Fr(math.NaN()), "0fr"},
		{"FrPosInf", css.Fr(math.Inf(1)), "0fr"},
		{"FrNegInf", css.Fr(math.Inf(-1)), "0fr"},
		{"PxTrack", css.PxTrack(240), "240px"},
		{"PxTrackFloat", css.PxTrack(12.5), "12.5px"},
		{"PxTrackZero", css.PxTrack(0), "0px"},
		{"PxTrackNeg", css.PxTrack(-10), "0px"},
		{"PxTrackNaN", css.PxTrack(math.NaN()), "0px"},
		{"PxTrackInf", css.PxTrack(math.Inf(1)), "0px"},
		{"PercentTrack", css.PercentTrack(50), "50%"},
		{"PercentTrackFloat", css.PercentTrack(33.3), "33.3%"},
		{"PercentTrackNeg", css.PercentTrack(-5), "0%"},
		{"PercentTrackNaN", css.PercentTrack(math.NaN()), "0%"},
		{"PercentTrackInf", css.PercentTrack(math.Inf(-1)), "0%"},
		{"MinMaxPxFr", css.MinMax(css.PxTrack(0), css.Fr(1)), "minmax(0px, 1fr)"},
		{"MinMaxKeywords", css.MinMax(css.MinContent, css.MaxContent), "minmax(min-content, max-content)"},
		{"MinMaxEmptyDefaultsAuto", css.MinMax("", css.Fr(1)), "minmax(auto, 1fr)"},
		{"Repeat", css.Repeat(3, css.Fr(1)), "repeat(3, 1fr)"},
		{"RepeatZeroClamped", css.Repeat(0, css.Fr(1)), "repeat(1, 1fr)"},
		{"RepeatNegClamped", css.Repeat(-4, css.PxTrack(100)), "repeat(1, 100px)"},
		{"RepeatNestedMinMax", css.Repeat(2, css.MinMax(css.PxTrack(0), css.Fr(1))), "repeat(2, minmax(0px, 1fr))"},
		{"RepeatAutoFill", css.RepeatAutoFill(css.PxTrack(240), css.Fr(1)), "repeat(auto-fill, minmax(240px, 1fr))"},
		{"RepeatAutoFit", css.RepeatAutoFit(css.PxTrack(180), css.Fr(1)), "repeat(auto-fit, minmax(180px, 1fr))"},
	}
	for _, tc := range trackCases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("got %q, want %q", tc.got, tc.want)
			}
		})
	}

	ruleCases := []struct {
		name string
		rule css.Rule
		want string
	}{
		{
			"GridColsTracksMulti",
			css.GridColsTracks(css.PxTrack(240), css.MinMax(css.PxTrack(0), css.Fr(1)), css.AutoTrack),
			"grid-template-columns:240px minmax(0px, 1fr) auto",
		},
		{
			"GridColsTracksRepeatAutoFit",
			css.GridColsTracks(css.RepeatAutoFit(css.PxTrack(200), css.Fr(1))),
			"grid-template-columns:repeat(auto-fit, minmax(200px, 1fr))",
		},
		{
			"GridColsTracksEmpty",
			css.GridColsTracks(),
			"grid-template-columns:none",
		},
		{
			"GridColsTracksBlankOnly",
			css.GridColsTracks("", "   "),
			"grid-template-columns:none",
		},
		{
			"GridColsTracksSkipsBlank",
			css.GridColsTracks(css.Fr(1), "", css.Fr(2)),
			"grid-template-columns:1fr 2fr",
		},
		{
			"GridRowsTracksMulti",
			css.GridRowsTracks(css.AutoTrack, css.MinMax(css.PxTrack(0), css.Fr(1)), css.PercentTrack(20)),
			"grid-template-rows:auto minmax(0px, 1fr) 20%",
		},
		{
			"GridRowsTracksRepeat",
			css.GridRowsTracks(css.Repeat(3, css.Fr(1))),
			"grid-template-rows:repeat(3, 1fr)",
		},
		{
			"GridRowsTracksEmpty",
			css.GridRowsTracks(),
			"grid-template-rows:none",
		},
	}
	for _, tc := range ruleCases {
		t.Run(tc.name, func(t *testing.T) {
			s := css.Style(css.DisplayGrid(), tc.rule)
			got := s.StyleEntries()[0].CSS
			if !strings.Contains(got, tc.want) {
				t.Fatalf("%s: got %q, want substring %q", tc.name, got, tc.want)
			}
		})
	}

	// Cast raw injection payloads must still be rejected by CSS validation.
	for _, fn := range []func(){
		func() { _ = css.MinMax(css.GridTrack("0px; color: red"), css.Fr(1)) },
		func() { _ = css.Repeat(2, css.GridTrack("1fr } body { display: none")) },
		func() { _ = css.RepeatAutoFill(css.GridTrack("url(javascript:alert(1))"), css.Fr(1)) },
		func() { _ = css.RepeatAutoFit(css.PxTrack(100), css.GridTrack("</style>")) },
		func() { _ = css.GridColsTracks(css.GridTrack("1fr; color: red")) },
		func() { _ = css.GridRowsTracks(css.GridTrack("1fr { background: red }")) },
	} {
		assertPanicsCode(t, errcode.SecRawCSSEscape, fn)
	}
}

func BenchmarkStyle(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = css.Style(
			css.DisplayFlex(),
			css.FlexCol(),
			css.Padding(css.Rem(1)),
			css.Gap(css.Px(8)),
			css.Bg("#fff"),
			css.Hover(css.Bg("#f5f5f5")),
		)
	}
}

func BenchmarkMergeSheets(b *testing.B) {
	s1 := css.Style(css.DisplayFlex(), css.Padding(css.Rem(1)), css.Bg("#fff"))
	s2 := css.Style(css.Bg("#eee"), css.Radius(css.Px(8)))
	b.ReportAllocs()
	for b.Loop() {
		_, _ = css.MergeSheets(s1, s2)
	}
}
