package css_test

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertErrCodePanic(t *testing.T, label string, want errcode.Code, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("%s: got no panic, want panic with code %s", label, want)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("%s: got non-error panic %T (%v), want *errcode.Error(%s)", label, r, r, want)
		}
		var fwErr *errcode.Error
		if !errors.As(err, &fwErr) {
			t.Fatalf("%s: got %T (%v), want *errcode.Error(%s)", label, err, err, want)
		}
		if fwErr.Code != want {
			t.Fatalf("%s: got errcode %s, want %s (err=%v)", label, fwErr.Code, want, err)
		}
	}()
	fn()
}

func assertErrCode(t *testing.T, label string, err error, want errcode.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: got nil error, want code %s", label, want)
	}
	var fwErr *errcode.Error
	if !errors.As(err, &fwErr) {
		t.Fatalf("%s: got %T (%v), want *errcode.Error(%s)", label, err, err, want)
	}
	if fwErr.Code != want {
		t.Fatalf("%s: got errcode %s, want %s (err=%v)", label, fwErr.Code, want, err)
	}
}

func TestHashStabilityAndCollisionResistance(t *testing.T) {
	// Generate 256 distinct rules across base, state, and disabled variants and
	// verify: format is "fw-<12-hex>", identical calls produce identical hashes,
	// and zero collisions occur across distinct rules.
	seen := make(map[string]string, 256)
	for i := range 256 {
		px := float64(i + 1)
		s1 := css.Style(css.Padding(css.Px(px)), css.ZIndex(i))
		s2 := css.Style(css.Padding(css.Px(px)), css.ZIndex(i))
		cls := s1.ClassName()
		if cls != s2.ClassName() {
			t.Fatalf("i=%d: got unstable hash %q vs %q", i, cls, s2.ClassName())
		}
		if len(cls) != 15 || !strings.HasPrefix(cls, "fw-") {
			t.Fatalf("i=%d: got %q, want fw-<12-hex>", i, cls)
		}
		for _, c := range cls[3:] {
			isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
			if !isHex {
				t.Fatalf("i=%d: class %q has non-lowercase-hex char %q", i, cls, c)
			}
		}
		desc := "px=" + strconv.Itoa(i+1)
		if prev, dup := seen[cls]; dup {
			t.Fatalf("hash collision %q between %s and %s", cls, prev, desc)
		}
		seen[cls] = desc
	}

	// Same declarations inside different layers must produce distinct hashes.
	baseSheet := css.Style(css.Bg("#123456"))
	whenItem := css.When(nil, css.Bg("#123456")).(view.DynamicStyleItem)
	if baseSheet.ClassName() == whenItem.ClassName {
		t.Fatalf("got same class hash %q for fw-base and fw-when", baseSheet.ClassName())
	}

	// WithWhenSublayer must produce distinct hashes for p0..p7 without mutating input.
	orig := append([]view.StyleRuleEntry(nil), whenItem.Entries...)
	subHashes := make(map[string]int, css.MaxWhenSublayer+1)
	for p := 0; p <= css.MaxWhenSublayer; p++ {
		rewritten := css.WithWhenSublayer(whenItem.Entries, p)
		wantLayer := "fw-when.p" + strconv.Itoa(p)
		if rewritten[0].Layer != wantLayer {
			t.Fatalf("p=%d: got layer %q, want %q", p, rewritten[0].Layer, wantLayer)
		}
		if prev, dup := subHashes[rewritten[0].Hash]; dup {
			t.Fatalf("sublayer hash collision %q between p%d and p%d", rewritten[0].Hash, prev, p)
		}
		subHashes[rewritten[0].Hash] = p
		if whenItem.Entries[0] != orig[0] {
			t.Fatalf("p=%d: WithWhenSublayer mutated caller input slice: got %+v, want %+v", p, whenItem.Entries[0], orig[0])
		}
	}
}

func TestLayerOrderingAndSinkEdgeCases(t *testing.T) {
	// Nil receiver safety across every Sink method.
	var nilSink *css.Sink
	nilSink.AddGlobal(css.Reset())
	nilSink.AddEntries([]view.StyleRuleEntry{{Hash: "h1", Layer: "fw-base", CSS: ".h1{color:red}"}})
	nilSink.AddVarRule("1", "--x", "1px")
	if got := nilSink.Hashes(); got != nil {
		t.Fatalf("nil Sink.Hashes(): got %v, want nil", got)
	}
	if got := nilSink.Render(); got != css.LayerPrelude {
		t.Fatalf("nil Sink.Render(): got %q, want %q", got, css.LayerPrelude)
	}

	sink := css.NewSink()
	// Nil globals and empty entries are ignored.
	sink.AddGlobal(nil)
	sink.AddEntries(nil)
	sink.AddEntries([]view.StyleRuleEntry{
		{Hash: "", Layer: "fw-base", CSS: ".skip{color:red}"},
		{Hash: "skip2", Layer: "fw-base", CSS: ""},
	})
	if got := sink.Hashes(); got != nil {
		t.Fatalf("expected nil hashes after skipped entries, got %v", got)
	}

	// Register layers deliberately out of order including empty layer (defaults to fw-base),
	// malformed sublayer suffixes, all priority sublayers, and custom layers.
	entries := []view.StyleRuleEntry{
		{Hash: "h-custom-b", Layer: "zzz-custom", CSS: ".cb{color:black}"},
		{Hash: "h-custom-a", Layer: "aaa-custom", CSS: ".ca{color:white}"},
		{Hash: "h-dis", Layer: "fw-disabled", CSS: ".d:disabled{opacity:0.5}"},
		{Hash: "h-ws-bad", Layer: "fw-when-state.pbad", CSS: ".wsb:hover{color:red}"},
		{Hash: "h-ws-ovf", Layer: "fw-when-state.p9999999999999999", CSS: ".wso:hover{color:red}"},
		{Hash: "h-ws-p7", Layer: "fw-when-state.p7", CSS: ".ws7:hover{color:red}"},
		{Hash: "h-ws-p0", Layer: "fw-when-state.p0", CSS: ".ws0:hover{color:red}"},
		{Hash: "h-ws", Layer: "fw-when-state", CSS: ".ws:hover{color:red}"},
		{Hash: "h-w-bad", Layer: "fw-when.pbad", CSS: ".wb{color:red}"},
		{Hash: "h-w-empty", Layer: "fw-when.p", CSS: ".we{color:red}"},
		{Hash: "h-w-p7", Layer: "fw-when.p7", CSS: ".w7{color:red}"},
		{Hash: "h-w-p2", Layer: "fw-when.p2", CSS: ".w2{color:red}"},
		{Hash: "h-w-p0", Layer: "fw-when.p0", CSS: ".w0{color:red}"},
		{Hash: "h-w", Layer: "fw-when", CSS: ".w{color:red}"},
		{Hash: "h-bs", Layer: "fw-base-state", CSS: ".bs:hover{color:red}"},
		{Hash: "h-b-empty", Layer: "", CSS: ".be{color:green}"},
		{Hash: "h-tok", Layer: "fw-tokens", CSS: ":root{--t:1}"},
		{Hash: "h-res", Layer: "fw-reset", CSS: "*{margin:0}"},
		{Hash: "h-esc", Layer: "fw-base", CSS: ".esc{content:'</style>'}"},
	}
	sink.AddEntries(entries)

	// Defensive copy check for Hashes().
	hashes := sink.Hashes()
	if len(hashes) != len(entries) {
		t.Fatalf("Hashes len: got %d, want %d", len(hashes), len(entries))
	}
	hashes[0] = "mutated"
	if got := sink.Hashes()[0]; got != "h-custom-b" {
		t.Fatalf("Hashes mutation leaked: got %q, want %q", got, "h-custom-b")
	}

	// Empty scopeID is ignored; valid scopeIDs render after layered rules.
	sink.AddVarRule("", "--x", "10px")
	sink.AddVarRule("1", "--a", "10px")
	sink.AddVarRule("2", "--b", "20px")
	sink.AddVarRule("1", "--a", "30px")

	out := sink.Render()
	orderedMarkers := []string{
		css.LayerPrelude,
		"@layer fw-reset{",
		"@layer fw-tokens{",
		"@layer fw-base{",
		"@layer fw-base-state{",
		"@layer fw-when{",
		"@layer fw-when.p0{",
		"@layer fw-when.p2{",
		"@layer fw-when.p7{",
		"@layer fw-when-state{",
		"@layer fw-when-state.p0{",
		"@layer fw-when-state.p7{",
		"@layer fw-disabled{",
		"@layer aaa-custom{",
		"@layer zzz-custom{",
		`[data-fw="1"]{--a:30px}`,
		`[data-fw="2"]{--b:20px}`,
	}
	prev := -1
	for _, m := range orderedMarkers {
		idx := strings.Index(out, m)
		if idx < 0 {
			t.Fatalf("Sink.Render missing %q:\n%s", m, out)
		}
		if idx <= prev {
			t.Fatalf("Sink.Render marker %q at %d out of order (prev=%d):\n%s", m, idx, prev, out)
		}
		prev = idx
	}
	if strings.Contains(out, "</style") {
		t.Fatalf("Sink.Render leaked unescaped </style:\n%s", out)
	}
	if !strings.Contains(out, `.be{color:green}`) {
		t.Fatalf("empty layer entry did not default to fw-base:\n%s", out)
	}
	if strings.Contains(out, `[data-fw=""]`) {
		t.Fatalf("empty scopeID should have been skipped:\n%s", out)
	}
}

func TestSinkAddVarRuleScopeIDValidation(t *testing.T) {
	t.Skip("BUG: Sink.AddVarRule does not validate scopeID against CSS selector breakout (css/global.go:256)")
	sink := css.NewSink()
	assertErrCodePanic(t, "AddVarRule hostile scopeID", errcode.SecRawCSSEscape, func() {
		sink.AddVarRule(`1"]{body{display:none}}/*`, "--x", "1px")
	})
}

func TestConcurrentStyleAndIsolatedSinksDeterministic(t *testing.T) {
	const workers = 12
	var wg sync.WaitGroup
	results := make([]string, workers)
	classes := make([]string, workers)

	// Build a deterministic reference sheet & sink output sequentially.
	ref := css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Px(8)),
		css.Bg("linear-gradient(90deg, #000080, #1084d0)"),
		css.Hover(css.Opacity(0.9)),
		css.Media("(min-width: 1024px)", css.FlexRow()),
		css.Media("(min-width: 640px)", css.Padding(css.Px(12))),
		css.Disabled(css.Opacity(0.4)),
	)
	refSink := css.NewSink(css.Reset(css.BoxSizing("border-box")))
	refSink.AddEntries(ref.StyleEntries())
	refSink.AddVarRule("scope-1", "--x", "12px")
	wantRendered := refSink.Render()

	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			s := css.Style(
				css.DisplayFlex(),
				css.FlexCol(),
				css.Gap(css.Px(8)),
				css.Bg("linear-gradient(90deg, #000080, #1084d0)"),
				css.Hover(css.Opacity(0.9)),
				css.Media("(min-width: 1024px)", css.FlexRow()),
				css.Media("(min-width: 640px)", css.Padding(css.Px(12))),
				css.Disabled(css.Opacity(0.4)),
			)
			sink := css.NewSink(css.Reset(css.BoxSizing("border-box")))
			sink.AddEntries(s.StyleEntries())
			sink.AddVarRule("scope-1", "--x", "12px")
			classes[id] = s.ClassName()
			results[id] = sink.Render()
		}(i)
	}
	wg.Wait()

	for i := range workers {
		if classes[i] != ref.ClassName() {
			t.Fatalf("worker %d class: got %q, want %q", i, classes[i], ref.ClassName())
		}
		if results[i] != wantRendered {
			t.Fatalf("worker %d render mismatch:\ngot:  %s\nwant: %s", i, results[i], wantRendered)
		}
	}
}

func TestTokensZeroNilAndPrefixEdgeCases(t *testing.T) {
	// Zero-value Token behavior.
	var zero css.Token
	if got := zero.Name(); got != "" {
		t.Fatalf("zero Token.Name(): got %q, want empty", got)
	}
	if got := zero.Ref(); got != "" {
		t.Fatalf("zero Token.Ref(): got %q, want empty", got)
	}
	for _, tc := range []struct {
		name string
		fn   func()
	}{
		{"WithFallback", func() { _ = zero.WithFallback("red") }},
		{"Length", func() { _ = zero.Length() }},
		{"Color", func() { _ = zero.Color() }},
		{"Bg", func() { _ = zero.Bg() }},
		{"BorderColor", func() { _ = zero.BorderColor() }},
		{"FontFamily", func() { _ = zero.FontFamily() }},
		{"Shadow", func() { _ = zero.Shadow() }},
	} {
		t.Run("zeroToken/"+tc.name, func(t *testing.T) {
			assertErrCodePanic(t, tc.name, errcode.SecRawCSSEscape, tc.fn)
		})
	}

	// Nil *TokenSet receiver behavior.
	var nilTS *css.TokenSet
	if got := css.RenderGlobalCSS([]css.GlobalRule{nilTS.Global()}); got != "" {
		t.Fatalf("nil TokenSet.Global(): got %q, want empty", got)
	}
	if got := nilTS.Decls(); got != nil {
		t.Fatalf("nil TokenSet.Decls(): got %v, want nil", got)
	}
	if got := nilTS.Token("navy").Name(); got != "--navy" {
		t.Fatalf("nil TokenSet.Token(navy).Name(): got %q, want --navy", got)
	}
	nilTheme := css.RenderGlobalCSS([]css.GlobalRule{
		nilTS.Theme("data-mode", "dark", css.VarDecl{Name: "fg", Value: "#fff"}),
	})
	if nilTheme != `@layer fw-tokens{[data-mode="dark"]{--fg:#fff}}` {
		t.Fatalf("nil TokenSet.Theme(): got %q", nilTheme)
	}

	// Empty prefix emits "--*"; empty defs yields nil Decls and empty Global().
	emptyTS := css.NewTokens("")
	if got := emptyTS.Decls(); got != nil {
		t.Fatalf("empty TokenSet.Decls(): got %v, want nil", got)
	}
	if got := css.RenderGlobalCSS([]css.GlobalRule{emptyTS.Global()}); got != "" {
		t.Fatalf("empty TokenSet.Global(): got %q, want empty", got)
	}
	if got := emptyTS.Token("accent").Name(); got != "--accent" {
		t.Fatalf("empty prefix Token(accent): got %q, want --accent", got)
	}
	if got := css.RenderGlobalCSS([]css.GlobalRule{emptyTS.Theme("data-x", "1")}); got != "" {
		t.Fatalf("empty Theme overrides: got %q, want empty", got)
	}

	// Prefix normalization variations.
	for _, tc := range []struct {
		prefix string
		want   string
	}{
		{"win", "--win-navy"},
		{"--win", "--win-navy"},
		{"win-", "--win-navy"},
		{"--win-", "--win-navy"},
		{"----", "----navy"},
	} {
		t.Run("prefix/"+tc.prefix, func(t *testing.T) {
			ts := css.NewTokens(tc.prefix)
			if got := ts.Token("navy").Name(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	for _, badPrefix := range []string{"-", "--", "---", "a b", "a/b", "a\x00b", "a\u2028b", "a\xffb"} {
		t.Run("badPrefix/"+strconv.Quote(badPrefix), func(t *testing.T) {
			assertErrCodePanic(t, badPrefix, errcode.SecRawCSSEscape, func() {
				_ = css.NewTokens(badPrefix)
			})
		})
	}

	// Theme attribute name and value hostile cases.
	ts := css.NewTokens("app", css.VarDecl{Name: "c", Value: "#000"})
	for _, badAttr := range []string{"", "data theme", `data-theme]`, "data:theme", "data\"theme"} {
		t.Run("badThemeAttr/"+strconv.Quote(badAttr), func(t *testing.T) {
			assertErrCodePanic(t, badAttr, errcode.SecRawCSSEscape, func() {
				_ = ts.Theme(badAttr, "dark")
			})
		})
	}
	for _, badVal := range []string{"a\x00b", "a\x1fb", "a\x7fb", `a"b`, `a'b`, `a\b`, "a;b", "a{b", "a}b", "a<b", "a>b", "a]b"} {
		t.Run("badThemeVal/"+strconv.Quote(badVal), func(t *testing.T) {
			assertErrCodePanic(t, badVal, errcode.SecRawCSSEscape, func() {
				_ = ts.Theme("data-theme", badVal)
			})
		})
	}

	// Valid Var name boundaries and invalid Var names.
	for _, good := range []string{"--a", "--_", "---", "--0", "--A-z_0-9"} {
		if got := css.Var(good); got != css.Length("var("+good+")") {
			t.Fatalf("Var(%q): got %q, want %q", good, got, "var("+good+")")
		}
	}
	for _, bad := range []string{"", "-", "--", "-a", "a", "--a b", "--a.b", "--a\u2028b", "--a\u2029b", "--a\xffb"} {
		assertErrCodePanic(t, "Var/"+strconv.Quote(bad), errcode.SecRawCSSEscape, func() {
			_ = css.Var(bad)
		})
	}

	// Complex nested fallback token.
	nested := ts.Token("c").WithFallback("var(--fallback, #fff)")
	if got := nested.Ref(); got != "var(--app-c, var(--fallback, #fff))" {
		t.Fatalf("nested fallback Ref(): got %q", got)
	}
}

func TestVariantsCascadeShorthandAndMergeSheetsEdgeCases(t *testing.T) {
	// Empty variants produce no entries.
	emptyVariants := css.Style(
		css.Hover(),
		css.Active(),
		css.Focus(),
		css.Disabled(),
		css.Media("(min-width: 640px)"),
		css.Container("(min-width: 400px)"),
	)
	if got := emptyVariants.StyleEntries(); len(got) != 0 {
		t.Fatalf("empty variants entries: got %d (%+v), want 0", len(got), got)
	}

	// Disabled nested inside Hover and Hover nested inside Disabled both route to fw-disabled.
	dis1 := css.Style(css.Hover(css.Disabled(css.Opacity(0.3))))
	dis2 := css.Style(css.Disabled(css.Hover(css.Opacity(0.4))))
	if dis1.StyleEntries()[0].Layer != "fw-disabled" || dis2.StyleEntries()[0].Layer != "fw-disabled" {
		t.Fatalf("expected fw-disabled layer for nested disabled, got %+v and %+v", dis1.StyleEntries(), dis2.StyleEntries())
	}

	// Shorthand/longhand override reordering preserves last-write-wins order.
	reordered := css.Style(
		css.Padding(css.Px(8)),
		css.PaddingLeft(css.Px(20)),
		css.Padding(css.Px(16)),
	)
	cssText := reordered.StyleEntries()[0].CSS
	idxLeft := strings.Index(cssText, "padding-left:20px")
	idxPad := strings.Index(cssText, "padding:16px")
	if idxLeft < 0 || idxPad < 0 || idxPad < idxLeft {
		t.Fatalf("shorthand override did not move after longhand: %s", cssText)
	}

	// Responsive sorting: non-px units and compound queries stay before px min-width;
	// equal px widths preserve source order; nested @media uses max min-width.
	resp := css.Style(
		css.Media("(min-width: 1024px)", css.Media("(min-width: 640px)", css.Gap(css.Px(10)))),
		css.Media("screen and (min-width: 900px)", css.Gap(css.Px(2))),
		css.Media("(min-width: 40rem)", css.Gap(css.Px(4))),
		css.Media("(min-width: 768px)", css.Color("red")),
		css.Media("(MIN-WIDTH: 768.0PX)", css.Color("blue")),
		css.Media("(min-width: 640px)", css.Color("green")),
	)
	rEntries := resp.StyleEntries()
	if len(rEntries) != 6 {
		t.Fatalf("responsive entries len: got %d, want 6", len(rEntries))
	}
	wantOrder := []string{
		"screen and (min-width: 900px)",
		"(min-width: 40rem)",
		"(min-width: 640px)",
		"(min-width: 768px)",
		"(MIN-WIDTH: 768.0PX)",
		"(min-width: 1024px)",
	}
	for i, want := range wantOrder {
		if !strings.Contains(rEntries[i].CSS, want) {
			t.Fatalf("entry[%d]: got %q, want substring %q", i, rEntries[i].CSS, want)
		}
	}

	// MergeSheets with all-nil items returns empty.
	if cls, entries := css.MergeSheets(nil, nil); cls != "" || entries != nil {
		t.Fatalf("MergeSheets(nil, nil): got (%q, %v), want empty", cls, entries)
	}

	// MergeSheets with malformed external StyleRuleEntry entries skips bad ones safely
	// and handles quoted semicolons, non-matching dot selector, non-dot selector, and
	// fw-disabled without :disabled suffix.
	ext := view.StaticStyle{
		ClassName: "custom-a",
		Entries: []view.StyleRuleEntry{
			{Hash: "bad1", Layer: "fw-base", CSS: "no-braces"},
			{Hash: "bad2", Layer: "fw-base", CSS: "@media screen"},
			{Hash: "bad3", Layer: "fw-base", CSS: "@media screen{.a{color:red}"},
			{Hash: "bad4", Layer: "fw-base", CSS: "@media screen{.a{color:red}} extra"},
			{Hash: "bad5", Layer: "fw-base", CSS: ".a{color:red} extra"},
			{Hash: "bad6", Layer: "fw-base", CSS: ".a{{color:red}}"},
			{Hash: "bad7", Layer: "fw-base", CSS: ".a{}"},
			{Hash: "bad8", Layer: "fw-base", CSS: ".a{notadecl; :noval; empty:}"},
			{Hash: "bad9", Layer: "fw-base", CSS: "@{color:red}"},
			{Hash: "bad10", Layer: "fw-base", CSS: "@ {.a{color:red}}"},
			{Hash: "ok1", Layer: "fw-base", CSS: `.other-cls{content:"a;b";color:red}`},
			{Hash: "ok2", Layer: "fw-base", CSS: `div{font-weight:700}`},
			{Hash: "ok3", Layer: "fw-disabled", CSS: `.other-cls{opacity:0.2}`},
			{Hash: "ok4", Layer: "fw-base-state", CSS: `.other-cls:focus{outline:none}`},
		},
	}
	base := css.Style(css.DisplayBlock())
	mCls, mEntries := css.MergeSheets(base, ext)
	joined := ""
	for _, e := range mEntries {
		joined += e.Layer + "|" + e.CSS + "\n"
	}
	for _, want := range []string{
		`content:"a;b"`,
		"font-weight:700",
		"fw-disabled|." + mCls + ":disabled{opacity:0.2}",
		"fw-base-state|." + mCls + ":focus{outline:none}",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("merged output missing %q:\n%s", want, joined)
		}
	}
}

func TestAttrSelBracketBreakout(t *testing.T) {
	t.Skip("BUG: AttrSel does not balance square brackets, allowing descendant selector breakout (css/style.go:324)")
	assertErrCodePanic(t, "AttrSel bracket breakout", errcode.SecRawCSSEscape, func() {
		_ = css.AttrSel(`data-x="1"] span`, css.DisplayBlock())
	})
}

func TestGlobalRulesResetAndKeyframesEdgeCases(t *testing.T) {
	// Reset with nil rule and empty variant rule.
	res := css.RenderGlobalCSS([]css.GlobalRule{
		css.Reset(nil, css.Hover()),
	})
	if res != `@layer fw-reset{[hidden]{display:none!important}}` {
		t.Fatalf("Reset(nil, Hover()): got %q", res)
	}

	// Keyframes skips stops with no base decls (empty or variant-only).
	kf := css.RenderGlobalCSS([]css.GlobalRule{
		css.Keyframes("spin",
			css.KeyframeStop{Offset: "0%", Rules: []css.Rule{css.Hover(css.Opacity(0))}},
			css.KeyframeStop{Offset: "50%", Rules: nil},
			css.KeyframeStop{Offset: "100%", Rules: []css.Rule{css.Transform("rotate(360deg)")}},
		),
	})
	if kf != "@keyframes spin{100%{transform:rotate(360deg)}}" {
		t.Fatalf("Keyframes: got %q", kf)
	}

	// FontFace src validation edge cases.
	validSrcs := []string{
		`url("data:font/woff2,RAWDATA")`,
		`url("data:font/woff2;BASE64,d09GMgAB")`,
		`url("/fonts/a.woff2") tech(color-COLRv1)`,
		`local("Inter")`,
		// Protocol-relative URLs match the "/" prefix rule (consistent with sanitize.URL).
		`url("//cdn.example.com/f.woff2")`,
	}
	for _, src := range validSrcs {
		got := css.RenderGlobalCSS([]css.GlobalRule{css.FontFace(css.FontFaceDef{Family: "F", Src: src})})
		if !strings.Contains(got, src) {
			t.Fatalf("valid FontFace src %q missing in %q", src, got)
		}
	}
	badSrcs := []string{
		`url("/a.woff2"), `,
		`, url("/a.woff2")`,
		`local()`,
		`local("url(x)")`,
		`local("a;b")`,
		`local("Inter") extra`,
		`local("Inter"`,
		`bad("/a.woff2")`,
		`url("/a.woff2"`,
		`url("/a.woff2") format()`,
		`url("/a.woff2") format("a;b")`,
		`url("/a.woff2") format("url(x)")`,
		`url("/a.woff2") tech(`,
		`url("/a.woff2") unknown("x")`,
		`url("data:font/,abc")`,
		`url("data:font/;base64,abc")`,
		`url("data:font/woff2;notbase64,abc")`,
		`url("data:font/woff2")`,
		`url("ftp://evil.test/f.woff2")`,
		`url("/a.woff2"))`,
		`url("/a.woff2") image-set(x)`,
		"url(\"/a.woff2\x00\")",
		`url("")`,
		`url("https://a.test/f;x.woff2")`,
		`url("https://a.test/f woff2")`,
	}
	for _, src := range badSrcs {
		t.Run("badFontSrc/"+strconv.Quote(src), func(t *testing.T) {
			assertErrCodePanic(t, src, errcode.SecRawCSSEscape, func() {
				_ = css.FontFace(css.FontFaceDef{Family: "F", Src: src})
			})
		})
	}
}

func TestWhenAndBindReactiveTracking(t *testing.T) {
	ctx, owner := rx.NewRootContext(t.Context())
	t.Cleanup(owner.Dispose)

	cond := rx.New(false)
	width := rx.New(10.0)
	pct := rx.New(25.0)
	col := rx.New("#112233")

	whenItem := css.When(cond.Get, css.Bg("#000")).(view.DynamicStyleItem)
	bPx := css.BindPx("--w", width.Get).(view.DynamicCSSVarItem)
	bPct := css.BindPercent("--p", pct.Get).(view.DynamicCSSVarItem)
	bProp := css.BindProp("--c", col.Get).(view.DynamicCSSVarItem)

	var seenCond bool
	var seenPx, seenPct, seenProp string
	var runs int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		runs++
		seenCond = whenItem.When(tr)
		seenPx = bPx.Eval(tr)
		seenPct = bPct.Eval(tr)
		seenProp = bProp.Eval(tr)
	})
	if runs != 1 || seenCond || seenPx != "10px" || seenPct != "25%" || seenProp != "#112233" {
		t.Fatalf("initial watch: runs=%d cond=%v px=%q pct=%q prop=%q", runs, seenCond, seenPx, seenPct, seenProp)
	}

	cond.Set(true)
	if !seenCond || runs != 2 {
		t.Fatalf("after cond.Set(true): runs=%d cond=%v", runs, seenCond)
	}
	width.Set(math.NaN())
	if seenPx != "0px" {
		t.Fatalf("BindPx NaN: got %q, want 0px", seenPx)
	}
	pct.Set(math.Inf(-1))
	if seenPct != "0%" {
		t.Fatalf("BindPercent -Inf: got %q, want 0%%", seenPct)
	}
	width.Set(math.Copysign(0, -1))
	if seenPx != "0px" {
		t.Fatalf("BindPx -0: got %q, want 0px", seenPx)
	}
	col.Set("</script>")
	// BindProp returns the raw validated value; escaping happens once in the sink.
	if seenProp != "</script>" {
		t.Fatalf("BindProp raw value: got %q, want %q", seenProp, "</script>")
	}
	s := css.NewSink()
	s.AddVarRule("scope", "--fw-x", seenProp)
	out := s.Render()
	if !strings.Contains(out, `<\/script>`) {
		t.Fatalf("sink render: got %q, want it to contain %q", out, `<\/script>`)
	}
	if strings.Contains(out, "</script") {
		t.Fatalf("sink render: got %q, must not contain raw </script", out)
	}
}

func TestHostileValueValidationMatrix(t *testing.T) {
	hostileValues := []struct {
		name string
		val  string
	}{
		{"empty", ""},
		{"semicolon", "red; color: blue"},
		{"openBrace", "red { color: blue"},
		{"closeBrace", "red } body { display: none"},
		{"closeStyleLower", "</style><script>alert(1)</script>"},
		{"closeStyleUpper", "</STYLE>"},
		{"closeStyleMixed", "1px </StYlE foo"},
		{"urlLower", "url(javascript:alert(1))"},
		{"urlUpper", "URL(https://evil.test/x)"},
		{"urlMixed", "uRl(data:text/html,x)"},
		{"imageSetLower", "image-set(url(x) 1x)"},
		{"imageSetUpper", "IMAGE-SET(x)"},
		{"expressionLower", "expression(alert(1))"},
		{"expressionUpper", "EXPRESSION(1+1)"},
		{"commentOpen", "red/*comment*/"},
		{"backslash", `a\b`},
		{"backslashURL", `\75rl(https://evil.test)`},
		{"nul", "red\x00blue"},
		{"unclosedDouble", `"unclosed`},
		{"unclosedSingle", `'unclosed`},
		{"newlineInDouble", "\"a\nb\""},
		{"crInSingle", "'a\rb'"},
		{"ffInDouble", "\"a\fb\""},
		{"unbalancedOpenParen", "calc(10px"},
		{"unbalancedCloseParen", "10px)"},
		{"unbalancedOpenBracket", "[main"},
		{"unbalancedCloseBracket", "main]"},
		{"mismatchedOrder", "([)]"},
		{"afterU2028", "ok\u2028;evil"},
		{"afterU2029", "ok\u2029</style>"},
		{"afterInvalidUTF8", "ok\xff\xfeurl(x)"},
		{"afterOverlongUTF8", "ok\xc0\xaf}"},
		{"offset15", strings.Repeat("a", 15) + ";"},
		{"offset16", strings.Repeat("a", 16) + ";"},
		{"offset17", strings.Repeat("a", 17) + ";"},
		{"offset31", strings.Repeat("a", 31) + "}"},
		{"offset32", strings.Repeat("a", 32) + "}"},
		{"offset33", strings.Repeat("a", 33) + "}"},
		{"offset64", strings.Repeat("a", 64) + "</style>"},
		{"huge16KB", strings.Repeat("a", 16384) + "url(javascript:alert(1))"},
	}

	entryPoints := []struct {
		name string
		fn   func(val string)
	}{
		{"RawDecl", func(v string) { _ = css.RawDecl("color", v) }},
		{"BindProp", func(v string) {
			it := css.BindProp("--x", func(_ *rx.Track) string { return v }).(view.DynamicCSSVarItem)
			_ = it.Eval(rx.Untracked())
		}},
		{"Calc", func(v string) { _ = css.Calc(v) }},
		{"TokenWithFallback", func(v string) { _ = css.NewTokens("t").Token("a").WithFallback(v) }},
		{"NewTokens", func(v string) { _ = css.NewTokens("t", css.VarDecl{Name: "a", Value: v}) }},
		{"RootVars", func(v string) { _ = css.RootVars(css.VarDecl{Name: "--a", Value: v}) }},
		{"Theme", func(v string) { _ = css.Theme(":root", css.VarDecl{Name: "--a", Value: v}) }},
		{"FontFaceFamily", func(v string) { _ = css.FontFace(css.FontFaceDef{Family: v}) }},
		{"Bg", func(v string) { _ = css.Bg(v) }},
		{"Background", func(v string) { _ = css.Background(v) }},
		{"Color", func(v string) { _ = css.Color(v) }},
		{"FontFamily", func(v string) { _ = css.FontFamily(v) }},
		{"Border", func(v string) { _ = css.Border(v) }},
		{"BorderColor", func(v string) { _ = css.BorderColor(v) }},
		{"Shadow", func(v string) { _ = css.Shadow(v) }},
		{"Padding", func(v string) { _ = css.Padding(css.Length(v)) }},
		{"PaddingX", func(v string) { _ = css.PaddingX(css.Length(v)) }},
		{"PaddingY", func(v string) { _ = css.PaddingY(css.Length(v)) }},
		{"MarginX", func(v string) { _ = css.MarginX(css.Length(v)) }},
		{"MarginY", func(v string) { _ = css.MarginY(css.Length(v)) }},
		{"LineHeight", func(v string) { _ = css.LineHeight(v) }},
		{"TextAlign", func(v string) { _ = css.TextAlign(v) }},
		{"TextDecoration", func(v string) { _ = css.TextDecoration(v) }},
		{"Position", func(v string) { _ = css.Position(v) }},
		{"Overflow", func(v string) { _ = css.Overflow(v) }},
		{"Transition", func(v string) { _ = css.Transition(v) }},
		{"Transform", func(v string) { _ = css.Transform(v) }},
		{"ViewTransitionName", func(v string) { _ = css.ViewTransitionName(v) }},
		{"PointerEvents", func(v string) { _ = css.PointerEvents(v) }},
		{"UserSelect", func(v string) { _ = css.UserSelect(v) }},
		{"BoxSizing", func(v string) { _ = css.BoxSizing(v) }},
		{"ListStyle", func(v string) { _ = css.ListStyle(v) }},
		{"Outline", func(v string) { _ = css.Outline(v) }},
		{"WhiteSpace", func(v string) { _ = css.WhiteSpace(v) }},
	}

	for _, hv := range hostileValues {
		t.Run("ValidateCSSValue/"+hv.name, func(t *testing.T) {
			assertErrCode(t, hv.name, css.ValidateCSSValue(hv.val), errcode.SecRawCSSEscape)
		})
	}

	for _, ep := range entryPoints {
		t.Run("Entry/"+ep.name, func(t *testing.T) {
			for _, hv := range hostileValues {
				if ep.name == "FontFaceFamily" && hv.val == "" {
					// FontFace omits empty descriptor fields by design.
					continue
				}
				assertErrCodePanic(t, ep.name+"/"+hv.name, errcode.SecRawCSSEscape, func() {
					ep.fn(hv.val)
				})
			}
		})
	}

	// Non-value inputs with U+2028/U+2029/invalid UTF-8 without forbidden syntax do not panic,
	// and </script> is always escaped to <\/script> when emitted.
	for _, s := range []string{"foo\u2028bar", "foo\u2029bar", "foo\xff\xfebar", "foo\xc0\xafbar", `"</script>"`} {
		if err := css.ValidateCSSValue(s); err != nil {
			t.Fatalf("ValidateCSSValue(%q): got %v, want nil", s, err)
		}
		rendered := css.Style(css.RawDecl("content", s)).StyleEntries()[0].CSS
		if strings.Contains(rendered, "</script") {
			t.Fatalf("rendered CSS contained unescaped </script: %q", rendered)
		}
	}
}
