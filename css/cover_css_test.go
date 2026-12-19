package css

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func coverAssertPanicsCode(t *testing.T, want errcode.Code, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("got no panic, want panic with code %s", want)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("got non-error panic %T: %v", r, r)
		}
		got, ok := errcode.CodeOf(err)
		if !ok || got != want {
			t.Fatalf("got code (%s, %v), want %s (err=%v)", got, ok, want, err)
		}
	}()
	fn()
}

func TestCoverValidateCSSValueRejections(t *testing.T) {
	tests := []struct {
		name    string
		val     string
		wantErr bool
	}{
		{"valid simple", "1rem", false},
		{"rejects semicolon inside quotes", `'a;b'`, true},
		{"valid calc nested", "calc((100% - 2rem) / 2)", false},
		{"valid quoted paren", `"("`, false},
		{"valid single inside double", `"it's"`, false},
		{"valid double inside single", `'say "hi"'`, false},
		{"valid brackets", "var(--a, [1, 2])", false},
		{"empty", "", true},
		{"semicolon", "red; color: blue", true},
		{"open brace", "red { color: blue", true},
		{"close brace", "red } .x", true},
		{"backslash", `red\00`, true},
		{"nul byte", "red\x00blue", true},
		{"comment sequence", "red /* comment */", true},
		{"closing style lower", "</style><script>", true},
		{"closing style mixed", "</StYlE>", true},
		{"url lower", "url(https://evil.example/x)", true},
		{"url upper", "URL(https://evil.example/x)", true},
		{"image-set mixed", "Image-Set(foo 1x)", true},
		{"expression mixed", "ExPrEsSiOn(alert(1))", true},
		{"newline in single quote", "'line1\nline2'", true},
		{"cr in double quote", "\"line1\rline2\"", true},
		{"ff in single quote", "'line1\fline2'", true},
		{"unbalanced single quote", "'abc", true},
		{"unbalanced double quote", `"abc`, true},
		{"unbalanced open paren", "calc(1 + 2", true},
		{"unbalanced close paren", "1 + 2)", true},
		{"mismatched bracket", "calc(1 + 2]", true},
		{"unclosed bracket", "[1 + 2", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCSSValue(tc.val)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ValidateCSSValue(%q): got nil, want error", tc.val)
				}
				code, ok := errcode.CodeOf(err)
				if !ok || code != errcode.SecRawCSSEscape {
					t.Fatalf("ValidateCSSValue(%q): got code (%s, %v), want %s", tc.val, code, ok, errcode.SecRawCSSEscape)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateCSSValue(%q): got unexpected error %v", tc.val, err)
			}
		})
	}
}

func TestCoverValidateSelectorFontAndHelpers(t *testing.T) {
	selTests := []struct {
		name    string
		sel     string
		wantErr bool
	}{
		{"valid attr", `[data-open="true"]`, false},
		{"valid quoted single", `[data-label='a"b']`, false},
		{"valid quoted double", `[data-label="a'b"]`, false},
		{"empty", "", true},
		{"nul", ".a\x00.b", true},
		{"backslash", `.a\.b`, true},
		{"semicolon", ".a;.b", true},
		{"brace open", ".a{.b", true},
		{"brace close", ".a}.b", true},
		{"closing style", ".a</STYLE>", true},
		{"unbalanced quote", `[data-a="x]`, true},
	}
	for _, tc := range selTests {
		t.Run("selector/"+tc.name, func(t *testing.T) {
			err := validateSelectorOrQuery(tc.sel)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateSelectorOrQuery(%q): got err=%v, wantErr=%v", tc.sel, err, tc.wantErr)
			}
		})
	}

	fontTests := []struct {
		name    string
		src     string
		wantErr bool
	}{
		{"valid local and url", `local("Inter"), url("https://cdn.example/inter.woff2") format("woff2") tech(variations)`, false},
		{"valid data font base64", `url("data:font/woff2;base64,AAAA")`, false},
		{"valid data font plain", `url("data:font/woff2,AAAA")`, false},
		{"valid relative url", `url(./fonts/a.woff2)`, false},
		{"valid parent relative url", `url(../fonts/a.woff2)`, false},
		{"valid root relative url", `url(/fonts/a.woff2)`, false},
		{"empty", "", true},
		{"nul", "url(/a.woff2)\x00", true},
		{"backslash", `url(/a\b.woff2)`, true},
		{"brace", `url(/a.woff2){}`, true},
		{"unbalanced close paren", `url(/a.woff2))`, true},
		{"unbalanced open paren", `url(/a.woff2`, true},
		{"unbalanced quote", `url("/a.woff2)`, true},
		{"closing style", `url("/a.woff2")</style>`, true},
		{"image-set", `image-set("/a.woff2" 1x)`, true},
		{"expression", `expression(1)`, true},
		{"empty item trailing comma", `url(/a.woff2),`, true},
		{"local trailing junk", `local("Inter") extra`, true},
		{"local empty arg", `local(  )`, true},
		{"local semicolon", `local("a;b")`, true},
		{"local url inside", `local("url(x)")`, true},
		{"not local or url", `format("woff2")`, true},
		{"unsafe scheme javascript", `url("javascript:alert(1)")`, true},
		{"unsafe data non font", `url("data:text/html,hi")`, true},
		{"data font empty subtype", `url("data:font/,AAA")`, true},
		{"data font bad param", `url("data:font/woff2;charset=utf-8,AAA")`, true},
		{"data font empty subtype with base64", `url("data:font/;base64,AAA")`, true},
		{"data font semicolon in payload", `url("data:font/woff2;base64,AA;BB")`, true},
		{"http url with semicolon", `url("https://a.example/f.woff2;x")`, true},
		{"url with space", `url("https://a.example/my font.woff2")`, true},
		{"unexpected modifier", `url("/a.woff2") bogus("x")`, true},
		{"empty modifier arg", `url("/a.woff2") format( )`, true},
		{"modifier semicolon", `url("/a.woff2") format("a;b")`, true},
		{"modifier url inside", `url("/a.woff2") tech("url(x)")`, true},
	}
	for _, tc := range fontTests {
		t.Run("font/"+tc.name, func(t *testing.T) {
			err := validateFontSrc(tc.src)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateFontSrc(%q): got err=%v, wantErr=%v", tc.src, err, tc.wantErr)
			}
		})
	}

	t.Run("font src item direct edge cases", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			item    string
			wantErr bool
		}{
			{"unclosed url", `url("/a.woff2"`, true},
			{"unclosed format", `url("/a.woff2") format("woff2"`, true},
			{"empty item", "", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := validateFontSrcItem(tc.item)
				if (err != nil) != tc.wantErr {
					t.Fatalf("validateFontSrcItem(%q): got err=%v, wantErr=%v", tc.item, err, tc.wantErr)
				}
			})
		}
		if isSafeFontURL("") {
			t.Error("isSafeFontURL empty: got true, want false")
		}
		if !containsFoldASCII("abc", "") {
			t.Error("containsFoldASCII empty substr: got false, want true")
		}
		if got := trimASCIIWS("\t\n hello \r\f"); got != "hello" {
			t.Fatalf("trimASCIIWS: got %q, want %q", got, "hello")
		}
		if hasPrefixFoldASCII("ab", "abcd") {
			t.Error("hasPrefixFoldASCII shorter string: got true, want false")
		}
	})
}

func TestCoverHashStabilityAndLayerOrdering(t *testing.T) {
	t.Run("hash stability across repeated compilations", func(t *testing.T) {
		s1 := Style(Padding(Px(8)), Color("#112233"), Hover(Color("#ffffff")))
		s2 := Style(Padding(Px(8)), Color("#112233"), Hover(Color("#ffffff")))
		s3 := Style(Padding(Px(12)), Color("#112233"), Hover(Color("#ffffff")))

		if s1.ClassName() != s2.ClassName() {
			t.Fatalf("identical sheets differed: %s vs %s", s1.ClassName(), s2.ClassName())
		}
		if s1.ClassName() == s3.ClassName() {
			t.Fatalf("distinct sheets collided on %s", s1.ClassName())
		}
		if len(s1.ClassName()) != 19 || !strings.HasPrefix(s1.ClassName(), "fw-") {
			t.Fatalf("unexpected hash format: %q", s1.ClassName())
		}
		if len(s1.StyleEntries()) != len(s2.StyleEntries()) {
			t.Fatalf("entry count mismatch: got %d, want %d", len(s1.StyleEntries()), len(s2.StyleEntries()))
		}
		for i := range s1.StyleEntries() {
			if s1.StyleEntries()[i] != s2.StyleEntries()[i] {
				t.Errorf("entry[%d] mismatch: got %+v, want %+v", i, s1.StyleEntries()[i], s2.StyleEntries()[i])
			}
		}
	})

	t.Run("Sink layer ordering and nil/edge handling", func(t *testing.T) {
		var nilSink *Sink
		nilSink.AddGlobal(RootVars())
		nilSink.AddEntries([]view.StyleRuleEntry{{Hash: "h", Layer: "fw-base", CSS: ".h{color:red}"}})
		nilSink.AddVarRule("s1", "--a", "1px")
		if got := nilSink.Hashes(); got != nil {
			t.Fatalf("nilSink.Hashes: got %v, want nil", got)
		}
		if got := nilSink.Render(); got != LayerPrelude {
			t.Fatalf("nilSink.Render: got %q, want LayerPrelude", got)
		}

		sink := NewSink()
		sink.AddGlobal(nil, RootVars(VarDecl{Name: "--x", Value: "1px"}))
		sink.AddEntries([]view.StyleRuleEntry{
			{Hash: "", Layer: "fw-base", CSS: ".skip{}"},
			{Hash: "h-empty", Layer: "fw-base", CSS: ""},
			{Hash: "h-custom", Layer: "custom-layer", CSS: ".c{color:tan}"},
			{Hash: "h-dis", Layer: "fw-disabled", CSS: ".d{opacity:0.5}"},
			{Hash: "h-ws-bad", Layer: "fw-when-state.px", CSS: ".wsb{color:pink}"},
			{Hash: "h-ws-2", Layer: "fw-when-state.p2", CSS: ".ws2{color:cyan}"},
			{Hash: "h-ws-0", Layer: "fw-when-state.p0", CSS: ".ws0{color:navy}"},
			{Hash: "h-ws", Layer: "fw-when-state", CSS: ".ws{color:teal}"},
			{Hash: "h-w-bad", Layer: "fw-when.p999999999999", CSS: ".wb{color:gray}"},
			{Hash: "h-w-1", Layer: "fw-when.p1", CSS: ".w1{color:gold}"},
			{Hash: "h-w", Layer: "fw-when", CSS: ".w{color:lime}"},
			{Hash: "h-bs", Layer: "fw-base-state", CSS: ".bs:hover{color:red}"},
			{Hash: "h-default-layer", Layer: "", CSS: ".b{color:blue}"},
			{Hash: "h-default-layer", Layer: "", CSS: ".b{color:blue}"}, // identical duplicate hash is deduped silently
			{Hash: "h-tok", Layer: "fw-tokens", CSS: ":root{--t:1}"},
			{Hash: "h-rst", Layer: "fw-reset", CSS: "*{margin:0}"},
		})
		sink.AddVarRule("", "--ignored", "1px")
		sink.AddVarRule("sc1", "--v", "10px")
		sink.AddVarRule("sc1", "--v", "20px") // overwrite

		rendered := sink.Render()
		order := []string{
			"@layer fw-reset{*{margin:0}",
			"@layer fw-tokens{:root{--t:1}",
			"@layer fw-base{.b{color:blue}",
			"@layer fw-base-state{.bs:hover{color:red}",
			"@layer fw-when{.w{color:lime}",
			"@layer fw-when.p1{.w1{color:gold}",
			"@layer fw-when-state{.ws{color:teal}",
			"@layer fw-when-state.p0{.ws0{color:navy}",
			"@layer fw-when-state.p2{.ws2{color:cyan}",
			"@layer fw-disabled{.d{opacity:0.5}",
			"@layer custom-layer{.c{color:tan}",
		}
		last := -1
		for _, marker := range order {
			idx := strings.Index(rendered, marker)
			if idx < 0 {
				t.Fatalf("missing layer marker %q in rendered CSS:\n%s", marker, rendered)
			}
			if idx <= last {
				t.Fatalf("layer marker %q appeared at %d <= previous %d", marker, idx, last)
			}
			last = idx
		}
		if n := strings.Count(rendered, ".b{color:blue}"); n != 1 {
			t.Errorf("identical duplicate hash rule emitted %d times, want 1", n)
		}
		if !strings.Contains(rendered, `[data-fw="sc1"]{--v:20px}`) || strings.Contains(rendered, "10px") {
			t.Errorf("AddVarRule overwrite failed: %s", rendered)
		}

		// Direct parseNonNegIntASCII boundary checks.
		if _, ok := parseNonNegIntASCII(""); ok {
			t.Error("empty string should fail parseNonNegIntASCII")
		}
		if _, ok := parseNonNegIntASCII("12a"); ok {
			t.Error("non-digit should fail parseNonNegIntASCII")
		}
		if _, ok := parseNonNegIntASCII("99999999999"); ok {
			t.Error("overflow should fail parseNonNegIntASCII")
		}
	})
}

type coverFakeStyleItem struct {
	view.ExternalClassItem
	cls     string
	entries []view.StyleRuleEntry
}

func (f coverFakeStyleItem) StyleClassName() string              { return f.cls }
func (f coverFakeStyleItem) StyleEntries() []view.StyleRuleEntry { return f.entries }

func TestCoverStyleMergeParsingAndTokens(t *testing.T) {
	t.Run("MergeSheets with bare rules and custom StyleItem", func(t *testing.T) {
		cls, entries := MergeSheets(nil, Padding(Px(4)))
		if cls == "" || len(entries) != 1 {
			t.Fatalf("single declRule: cls=%q entries=%d", cls, len(entries))
		}
		cls, entries = MergeSheets(PaddingX(Px(4)))
		if cls == "" || len(entries) != 1 {
			t.Fatalf("single multiDeclRule: cls=%q entries=%d", cls, len(entries))
		}
		cls, entries = MergeSheets(Hover(Color("red")))
		if cls == "" || len(entries) != 1 {
			t.Fatalf("single variantRule: cls=%q entries=%d", cls, len(entries))
		}

		custom := coverFakeStyleItem{
			cls: "ext",
			entries: []view.StyleRuleEntry{
				{Hash: "1", Layer: "fw-base", CSS: `.ext{color:"a;b";padding:4px;badnoColon;:emptyprop;emptyval:}`},
				{Hash: "2", Layer: "fw-disabled", CSS: `.ext{opacity:0.4}`},
				{Hash: "3", Layer: "fw-base-state", CSS: `@media (min-width: 640px){.other:hover{color:blue}}`},
				{Hash: "4", Layer: "fw-base", CSS: `invalid-no-braces`},
			},
		}
		mergedCls, mergedEntries := MergeSheets(custom, declRule{prop: "margin", val: "0"})
		if mergedCls == "" || len(mergedEntries) != 3 {
			t.Fatalf("merged custom: cls=%q entries=%+v", mergedCls, mergedEntries)
		}
	})

	t.Run("parseStyleRuleEntry and helper edges", func(t *testing.T) {
		badEntries := []view.StyleRuleEntry{
			{Layer: "fw-base", CSS: "@media no-brace"},
			{Layer: "fw-base", CSS: "@media (min-width:1px){.a{color:red}"},
			{Layer: "fw-base", CSS: "@{color:red}"},
			{Layer: "fw-base", CSS: ".a{color:red} trailing"},
			{Layer: "fw-base", CSS: ".a{color:red;b{c:d}}"},
			{Layer: "fw-base", CSS: ".a{ }"},
			{Layer: "fw-base", CSS: ".a{}"},
		}
		for i, e := range badEntries {
			if _, _, _, _, ok := parseStyleRuleEntry("a", e); ok {
				t.Errorf("badEntries[%d] (%q): got ok=true, want false", i, e.CSS)
			}
		}
		if got := extractSelectorSuffix("", "a"); got != "" {
			t.Errorf("extractSelectorSuffix empty: got %q, want empty", got)
		}
		if got := extractSelectorSuffix("div", "a"); got != "" {
			t.Errorf("extractSelectorSuffix element: got %q, want empty", got)
		}
		if got := extractSelectorSuffix(".other:focus", "a"); got != ":focus" {
			t.Errorf("extractSelectorSuffix other class: got %q, want :focus", got)
		}
		if got := indexByteOutsideQuotes(`"a'{" 'b{' {`, '{'); got != 11 {
			t.Errorf("indexByteOutsideQuotes: got %d, want 11", got)
		}
		if got := findMatchingBrace(`{"a}" 'b}' }`, 0); got != 11 {
			t.Errorf("findMatchingBrace: got %d, want 11", got)
		}
		if !coverAttrSelPanics(`a='x,y',b`) {
			t.Error("AttrSel with unquoted comma: got no panic, want panic")
		}
		if coverAttrSelPanics(`a='x,y'`) {
			t.Error("AttrSel with quoted comma: got panic, want none")
		}
	})

	t.Run("parseMediaMinWidthPx edge cases", func(t *testing.T) {
		bad := []string{
			"screen",
			"@media screen",
			"@media (max-width: 600px)",
			"@media (min-width 600px)",
			"@media (min-width: 40rem)",
			"@media (min-width: px)",
			"@media (min-width: abcpx)",
			"@media (min-width: -10px)",
		}
		for _, q := range bad {
			if _, ok := parseMediaMinWidthPx(q); ok {
				t.Errorf("parseMediaMinWidthPx(%q): got ok=true, want false", q)
			}
		}
		px, ok := parseMediaMinWidthPx("  @MEDIA ( min-width : 768PX )  ")
		if !ok || px != 768 {
			t.Fatalf("parseMediaMinWidthPx valid: got (%v, %v), want (768, true)", px, ok)
		}
	})

	t.Run("TokenSet nil empty and invalid panics", func(t *testing.T) {
		var zero Token
		if got := zero.Ref(); got != "" {
			t.Fatalf("zero Token.Ref: got %q, want empty", got)
		}
		var nilTS *TokenSet
		if got := nilTS.Decls(); got != nil {
			t.Fatalf("nilTS.Decls: got %v, want nil", got)
		}
		if got := RenderGlobalCSS([]GlobalRule{nilTS.Global()}); got != "" {
			t.Fatalf("nilTS.Global rendered %q, want empty", got)
		}
		coverAssertPanicsCode(t, errcode.SecRawCSSEscape, func() {
			NewTokens("--")
		})
		ts := NewTokens("app", VarDecl{Name: "fg", Value: "#000"})
		coverAssertPanicsCode(t, errcode.SecRawCSSEscape, func() {
			ts.Theme("bad attr", "dark")
		})
		coverAssertPanicsCode(t, errcode.SecRawCSSEscape, func() {
			ts.Theme("data-theme", `bad"val`)
		})
		if got := RenderGlobalCSS([]GlobalRule{ts.Theme("data-theme", "")}); got != "" {
			t.Fatalf("empty Theme override rendered %q, want empty", got)
		}
	})
}

// coverAttrSelPanics reports whether css.AttrSel rejects expr.
func coverAttrSelPanics(expr string) (panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	_ = AttrSel(expr)
	return false
}
