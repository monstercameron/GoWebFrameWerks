package css_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func assertBugfixPanicsCode(t *testing.T, label string, want errcode.Code, fn func()) {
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

func TestBugfixSinkAddVarRuleScopeIDBreakout(t *testing.T) {
	hostileScopeIDs := []struct {
		name    string
		scopeID string
	}{
		{name: "quote_bracket_rule_comment_breakout", scopeID: `1"]{body{display:none}}/*`},
		{name: "double_quote_only", scopeID: `1"2`},
		{name: "single_quote", scopeID: `1'2`},
		{name: "closing_bracket", scopeID: `1]2`},
		{name: "opening_bracket", scopeID: `1[2`},
		{name: "open_brace", scopeID: `1{2`},
		{name: "close_brace", scopeID: `1}2`},
		{name: "semicolon", scopeID: `1;2`},
		{name: "comment_open", scopeID: `1/*x`},
		{name: "comment_close", scopeID: `1*/x`},
		{name: "style_close_tag", scopeID: `1</style><script>alert(1)</script>`},
		{name: "backslash_escape_quote", scopeID: `1\"`},
		{name: "backslash_hex_escape_bracket", scopeID: `1\5d`},
		{name: "backslash_hex_escape_brace", scopeID: `1\7d`},
		{name: "newline_lf", scopeID: "1\n]"},
		{name: "newline_cr", scopeID: "1\r]"},
		{name: "newline_ff", scopeID: "1\f]"},
		{name: "nul_byte", scopeID: "1\x002"},
		{name: "space_descendant", scopeID: "1 2"},
		{name: "pipe_key_collision", scopeID: "1|--y"},
		{name: "comma_selector_list", scopeID: "1,*"},
		{name: "non_ascii", scopeID: "1\u20282"},
	}

	for _, tc := range hostileScopeIDs {
		t.Run(tc.name, func(t *testing.T) {
			sink := css.NewSink()
			assertBugfixPanicsCode(t, tc.name, errcode.SecRawCSSEscape, func() {
				sink.AddVarRule(tc.scopeID, "--x", "1px")
			})
		})
	}

	// Valid scopeIDs and nil/empty receiver edge cases continue to work cleanly.
	var nilSink *css.Sink
	nilSink.AddVarRule(`1"]{evil}`, "--x", "1px") // nil receiver is a no-op
	if got := nilSink.Render(); got != css.LayerPrelude {
		t.Fatalf("nil Sink.Render() = %q, want %q", got, css.LayerPrelude)
	}

	sink := css.NewSink()
	sink.AddVarRule("", "--x", "1px") // empty scopeID is skipped
	for _, validID := range []string{"1", "scope-1", "fw_2", "island:3", "s.4", "0.2:K:with+space%2F~x"} {
		sink.AddVarRule(validID, "--x", "10px")
	}
	sink.AddVarRule("scope-1", "--x", "20px") // overwrite existing key
	rendered := sink.Render()
	for _, want := range []string{
		`[data-fw="1"]{--x:10px}`,
		`[data-fw="scope-1"]{--x:20px}`,
		`[data-fw="fw_2"]{--x:10px}`,
		`[data-fw="island:3"]{--x:10px}`,
		`[data-fw="s.4"]{--x:10px}`,
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("Sink.Render() missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, `[data-fw=""]`) {
		t.Errorf("Sink.Render() emitted empty scopeID rule:\n%s", rendered)
	}
}

func TestBugfixAttrSelBreakout(t *testing.T) {
	hostileExprs := []struct {
		name string
		expr string
	}{
		{name: "unbalanced_close_bracket_descendant", expr: `data-x="1"] span`},
		{name: "balanced_brackets_descendant_breakout", expr: `[data-x="1"] span`},
		{name: "balanced_brackets_child_combinator", expr: `[data-x="1"] > body`},
		{name: "balanced_brackets_adjacent_sibling", expr: `[data-x="1"] + *`},
		{name: "balanced_after_wrap_middle_breakout", expr: `data-x="1"] body [data-y="2`},
		{name: "wrapped_middle_breakout", expr: `[data-x="1"] body [data-y="2"]`},
		{name: "compound_two_attr_blocks", expr: `[data-x="1"][data-y="2"]`},
		{name: "unclosed_open_bracket", expr: `[data-x="1"`},
		{name: "stray_open_bracket", expr: `data-x=[1`},
		{name: "stray_close_bracket", expr: `data-x=1]`},
		{name: "nested_open_brackets", expr: `[[data-x="1"]]`},
		{name: "empty", expr: ``},
		{name: "whitespace_only", expr: `   `},
		{name: "empty_brackets", expr: `[]`},
		{name: "whitespace_inside_brackets", expr: `[   ]`},
		{name: "unquoted_comma_list", expr: `data-x="1", body`},
		{name: "wrapped_comma_list", expr: `[data-x="1"], [data-y="2"]`},
		{name: "semicolon_rule_break", expr: `data-x="1"; color:red`},
		{name: "open_brace_rule_break", expr: `data-x="1"{color:red}`},
		{name: "close_brace_rule_break", expr: `data-x="1"}body{display:none}`},
		{name: "comment_open", expr: `data-x="1" /*`},
		{name: "comment_close", expr: `data-x="1" */`},
		{name: "comment_wrapped", expr: `[/*x*/data-x="1"]`},
		{name: "style_close_lower", expr: `data-x="</style>"`},
		{name: "style_close_mixed", expr: `data-x="</StYlE>"`},
		{name: "backslash_hex_bracket", expr: `data-x="1"\5d span`},
		{name: "backslash_hex_brace", expr: `data-x="1"\7d`},
		{name: "backslash_hex_semi", expr: `data-x="1"\3b`},
		{name: "backslash_escaped_quote", expr: `data-x="a\"b"`},
		{name: "lf_inside_double_quote_breakout", expr: "data-x=\"a\n] span\""},
		{name: "cr_inside_single_quote_breakout", expr: "data-x='a\r] span'"},
		{name: "ff_inside_double_quote_breakout", expr: "data-x=\"a\f] span\""},
		{name: "unclosed_double_quote", expr: `data-x="1`},
		{name: "unclosed_single_quote", expr: `data-x='1`},
		{name: "unbalanced_open_paren", expr: `data-x="1" (`},
		{name: "unbalanced_close_paren", expr: `data-x="1")`},
		{name: "mismatched_paren_bracket", expr: `([)]`},
		{name: "nul_byte", expr: "data-x\x00"},
	}

	for _, tc := range hostileExprs {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			assertBugfixPanicsCode(t, tc.name, errcode.SecRawCSSEscape, func() {
				_ = css.AttrSel(tc.expr, css.DisplayBlock())
			})
		})
	}

	validExprs := []struct {
		name       string
		expr       string
		wantSuffix string
	}{
		{name: "presence_unwrapped", expr: `data-open`, wantSuffix: `[data-open]`},
		{name: "presence_wrapped", expr: `[data-open]`, wantSuffix: `[data-open]`},
		{name: "double_quoted", expr: `data-state="open"`, wantSuffix: `[data-state="open"]`},
		{name: "single_quoted", expr: `data-state='open'`, wantSuffix: `[data-state='open']`},
		{name: "wrapped_trimmed", expr: ` [aria-expanded="true"] `, wantSuffix: `[aria-expanded="true"]`},
		{name: "quoted_comma_allowed", expr: `data-list="a,b"`, wantSuffix: `[data-list="a,b"]`},
		{name: "quoted_brackets_allowed", expr: `data-arr="[1,2]"`, wantSuffix: `[data-arr="[1,2]"]`},
		{name: "single_quoted_brackets_allowed", expr: `[data-arr='[1,2]']`, wantSuffix: `[data-arr='[1,2]']`},
		{name: "word_matcher", expr: `class~="fw-scale-canvas"`, wantSuffix: `[class~="fw-scale-canvas"]`},
		{name: "case_insensitive_flag", expr: `[data-mode="dark" i]`, wantSuffix: `[data-mode="dark" i]`},
	}

	for _, tc := range validExprs {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			s := css.Style(css.AttrSel(tc.expr, css.DisplayBlock()))
			entries := s.StyleEntries()
			if len(entries) != 1 {
				t.Fatalf("got %d entries, want 1", len(entries))
			}
			wantCSS := "." + s.ClassName() + tc.wantSuffix + "{display:block}"
			if got := entries[0].CSS; got != wantCSS {
				t.Errorf("CSS = %q, want %q", got, wantCSS)
			}
		})
	}
}

func TestBugfixSelectorQueryAndFontSrcSiblingHardening(t *testing.T) {
	// Sibling hardening in validateSelectorOrQuery (Theme, Keyframes, Media, Container),
	// ValidateCSSValue, and validateFontSrc.
	hostileSelectors := []struct {
		name string
		s    string
	}{
		{name: "whitespace_only", s: "   "},
		{name: "comment_open", s: ":root /*"},
		{name: "comment_close", s: ":root */"},
		{name: "unbalanced_open_paren", s: "(min-width: 640px"},
		{name: "unbalanced_close_paren", s: "min-width: 640px)"},
		{name: "unbalanced_open_bracket", s: `[data-theme="dark"`},
		{name: "unbalanced_close_bracket", s: `data-theme="dark"]`},
		{name: "mismatched_paren_bracket", s: `([)]`},
		{name: "lf_in_double_quote", s: "[data-t=\"a\n]\"]"},
		{name: "cr_in_single_quote", s: "[data-t='a\r]']"},
		{name: "ff_in_double_quote", s: "[data-t=\"a\f]\"]"},
	}

	for _, tc := range hostileSelectors {
		t.Run("Theme/"+tc.name, func(t *testing.T) {
			assertBugfixPanicsCode(t, "Theme/"+tc.name, errcode.SecRawCSSEscape, func() {
				_ = css.Theme(tc.s, css.VarDecl{Name: "--a", Value: "1"})
			})
		})
		t.Run("Media/"+tc.name, func(t *testing.T) {
			assertBugfixPanicsCode(t, "Media/"+tc.name, errcode.SecRawCSSEscape, func() {
				_ = css.Media(tc.s, css.DisplayBlock())
			})
		})
		t.Run("Container/"+tc.name, func(t *testing.T) {
			assertBugfixPanicsCode(t, "Container/"+tc.name, errcode.SecRawCSSEscape, func() {
				_ = css.Container(tc.s, css.DisplayBlock())
			})
		})
		t.Run("Keyframes/"+tc.name, func(t *testing.T) {
			assertBugfixPanicsCode(t, "Keyframes/"+tc.name, errcode.SecRawCSSEscape, func() {
				_ = css.Keyframes("spin", css.KeyframeStop{Offset: tc.s, Rules: []css.Rule{css.Opacity(1)}})
			})
		})
	}

	// ValidateCSSValue rejects closing comment sequence */ as well as /*.
	if err := css.ValidateCSSValue("red*/blue"); err == nil {
		t.Fatalf("ValidateCSSValue(\"red*/blue\") = nil, want error")
	}

	// FontFace src rejects comments, newlines inside quotes, and unbalanced brackets/parens.
	hostileFontSrcs := []struct {
		name string
		src  string
	}{
		{name: "comment_open", src: `url("/a.woff2") /*`},
		{name: "comment_close", src: `url("/a.woff2") */`},
		{name: "lf_in_quote", src: "url(\"/a\n.woff2\")"},
		{name: "cr_in_single_quote", src: "url('/a\r.woff2')"},
		{name: "unbalanced_bracket_open", src: `url("/a.woff2") [x`},
		{name: "unbalanced_bracket_close", src: `url("/a.woff2") ]`},
		{name: "mismatched_paren_bracket", src: `url("/a.woff2") ([)]`},
		{name: "empty_src_item", src: `url("/a.woff2"), `},
		{name: "bad_local_trailing", src: `local("Inter") extra`},
		{name: "bad_local_url", src: `local("url(x)")`},
		{name: "bad_modifier", src: `url("/a.woff2") unknown("x")`},
		{name: "bad_modifier_arg", src: `url("/a.woff2") format("url(x)")`},
		{name: "bad_data_font_empty_subtype", src: `url("data:font/,abc")`},
		{name: "bad_data_font_param", src: `url("data:font/woff2;utf8,abc")`},
		{name: "bad_data_font_semi_in_data", src: `url("data:font/woff2;base64,abc;def")`},
		{name: "bad_data_font_empty_subtype_semi", src: `url("data:font/;base64,abc")`},
		{name: "bad_url_semicolon", src: `url("/a;b.woff2")`},
		{name: "bad_url_ctrl", src: "url(\"/a\x01.woff2\")"},
	}
	for _, tc := range hostileFontSrcs {
		t.Run("FontFace/"+tc.name, func(t *testing.T) {
			assertBugfixPanicsCode(t, "FontFace/"+tc.name, errcode.SecRawCSSEscape, func() {
				_ = css.FontFace(css.FontFaceDef{Family: "Inter", Src: tc.src})
			})
		})
	}

	// Valid FontFace with tech() and data:font/woff2 without base64 param.
	goodFF := css.RenderGlobalCSS([]css.GlobalRule{
		css.FontFace(css.FontFaceDef{
			Family: "Inter",
			Src:    `local("Inter"), url("data:font/woff2,RAW"), url("/a.woff2") format("woff2") tech(color-COLRv1)`,
		}),
	})
	if !strings.Contains(goodFF, `tech(color-COLRv1)`) {
		t.Errorf("FontFace valid output = %q, want tech(color-COLRv1)", goodFF)
	}
}

func TestBugfixCSSCoverageEdgeCases(t *testing.T) {
	// Nil Sink methods, empty entries, all layer ranks, and custom layers.
	var nilSink *css.Sink
	nilSink.AddGlobal(css.Reset())
	nilSink.AddEntries([]view.StyleRuleEntry{{Hash: "h1", Layer: "fw-base", CSS: ".h1{color:red}"}})
	if got := nilSink.Hashes(); got != nil {
		t.Fatalf("nil Sink.Hashes() = %v, want nil", got)
	}

	sink := css.NewSink()
	sink.AddGlobal(nil)
	sink.AddEntries(nil)
	sink.AddEntries([]view.StyleRuleEntry{
		{Hash: "", Layer: "fw-base", CSS: ".skip{color:red}"},
		{Hash: "skip", Layer: "fw-base", CSS: ""},
		{Hash: "h-z", Layer: "zzz-custom", CSS: ".z{color:black}"},
		{Hash: "h-a", Layer: "aaa-custom", CSS: ".a{color:white}"},
		{Hash: "h-dis", Layer: "fw-disabled", CSS: ".d{opacity:0.5}"},
		{Hash: "h-ws-bad", Layer: "fw-when-state.pabc", CSS: ".wsb{color:pink}"},
		{Hash: "h-ws-1", Layer: "fw-when-state.p1", CSS: ".ws1{color:teal}"},
		{Hash: "h-ws", Layer: "fw-when-state", CSS: ".ws{color:cyan}"},
		{Hash: "h-w-bad", Layer: "fw-when.pabc", CSS: ".wb{color:orange}"},
		{Hash: "h-w-1", Layer: "fw-when.p1", CSS: ".w1{color:yellow}"},
		{Hash: "h-w", Layer: "fw-when", CSS: ".w{color:blue}"},
		{Hash: "h-bs", Layer: "fw-base-state", CSS: ".bs{color:purple}"},
		{Hash: "h-b", Layer: "", CSS: ".b{color:green}"},
		{Hash: "h-tok", Layer: "fw-tokens", CSS: ":root{--t:1}"},
		{Hash: "h-rst", Layer: "fw-reset", CSS: "*{margin:0}"},
	})
	out := sink.Render()
	if !strings.Contains(out, "@layer fw-reset{") || !strings.Contains(out, "@layer zzz-custom{") {
		t.Fatalf("Sink.Render() missing expected layers:\n%s", out)
	}

	// MergeSheets external malformed and valid entries (covers parseStyleRuleEntry,
	// extractSelectorSuffix, parseCSSDeclBody, indexByteOutsideQuotes, findMatchingBrace).
	ext := view.StaticStyle{
		ClassName: "ext-cls",
		Entries: []view.StyleRuleEntry{
			{Hash: "bad1", Layer: "fw-base", CSS: "no-braces"},
			{Hash: "bad2", Layer: "fw-base", CSS: "@media screen"},
			{Hash: "bad3", Layer: "fw-base", CSS: "@media screen{.a{color:red}"},
			{Hash: "bad4", Layer: "fw-base", CSS: "@media screen{.a{color:red}} tail"},
			{Hash: "bad5", Layer: "fw-base", CSS: ".a{color:red} tail"},
			{Hash: "bad6", Layer: "fw-base", CSS: ".a{{color:red}}"},
			{Hash: "bad7", Layer: "fw-base", CSS: ".a{}"},
			{Hash: "bad8", Layer: "fw-base", CSS: ".a{bad; :noval; empty:}"},
			{Hash: "bad9", Layer: "fw-base", CSS: "@{.a{color:red}}"},
			{Hash: "bad10", Layer: "fw-base", CSS: "@ {.a{color:red}}"},
			{Hash: "ok1", Layer: "fw-base", CSS: `.other-cls{content:'a;b';color:red}`},
			{Hash: "ok2", Layer: "fw-base", CSS: `div{font-weight:700}`},
			{Hash: "ok3", Layer: "fw-disabled", CSS: `.other-cls{opacity:0.2}`},
			{Hash: "ok4", Layer: "fw-base-state", CSS: `.other-cls:focus{outline:none}`},
			{Hash: "ok5", Layer: "fw-base-state", CSS: `@media (min-width: 640px){.other-cls{content:"a{b}"}}`},
		},
	}
	mCls, mEntries := css.MergeSheets(css.Style(css.DisplayBlock()), ext)
	if mCls == "" || len(mEntries) == 0 {
		t.Fatalf("MergeSheets returned empty result")
	}

	// TokenSet and Token edge cases.
	var zeroTok css.Token
	if zeroTok.Ref() != "" {
		t.Fatalf("zero Token.Ref() = %q, want empty", zeroTok.Ref())
	}
	var nilTS *css.TokenSet
	if got := css.RenderGlobalCSS([]css.GlobalRule{nilTS.Global()}); got != "" {
		t.Fatalf("nil TokenSet.Global() = %q, want empty", got)
	}
	if got := nilTS.Decls(); got != nil {
		t.Fatalf("nil TokenSet.Decls() = %v, want nil", got)
	}
	if got := css.NewTokens("").Token("accent").Name(); got != "--accent" {
		t.Fatalf("empty prefix Token = %q, want --accent", got)
	}
	if got := css.RenderGlobalCSS([]css.GlobalRule{css.NewTokens("a").Theme("data-x", "1")}); got != "" {
		t.Fatalf("empty Theme overrides = %q, want empty", got)
	}

	// Media query non-min-width / malformed min-width sorting edge cases.
	resp := css.Style(
		css.Media("(min-width)", css.DisplayBlock()),
		css.Media("(min-width: px)", css.DisplayFlex()),
		css.Media("(min-width: abcpx)", css.DisplayGrid()),
		css.Media("(min-width: 10rem)", css.Opacity(0.5)),
		css.Media("print", css.Opacity(0.8)),
	)
	if len(resp.StyleEntries()) != 5 {
		t.Fatalf("responsive entries len = %d, want 5", len(resp.StyleEntries()))
	}
}
