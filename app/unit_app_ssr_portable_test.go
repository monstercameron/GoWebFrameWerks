package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestUnitAppSSRDomEscapeValidatorsAndBoundaries(t *testing.T) {
	t.Run("isBlockedFastTag_lengths_and_cases", func(t *testing.T) {
		cases := []struct {
			tag  string
			want bool
		}{
			{"", false},
			{"a", false},
			{"div", false},
			{"form", false},
			{"meta", true},
			{"META", true},
			{"base", true},
			{"style", true},
			{"StYlE", true},
			{"embed", true},
			{"frame", true},
			{"script", true},
			{"iframe", true},
			{"object", true},
			{"applet", true},
			{"frameset", true},
			{"FRAMESET", true},
			{"textarea", false},
			{"framesets", false},
		}
		for _, tc := range cases {
			if got := isBlockedFastTag(tc.tag); got != tc.want {
				t.Errorf("isBlockedFastTag(%q) got %v, want %v", tc.tag, got, tc.want)
			}
		}
	})

	t.Run("isVoidFastTag_all_void_elements_and_nonvoid", func(t *testing.T) {
		voidTags := []string{
			"area", "base", "br", "col", "embed", "hr", "img", "input",
			"link", "meta", "param", "source", "track", "wbr",
			"BR", "Img", "INPUT", "Source",
		}
		for _, tag := range voidTags {
			if !isVoidFastTag(tag) {
				t.Errorf("isVoidFastTag(%q) got false, want true", tag)
			}
		}
		nonVoid := []string{"", "a", "p", "div", "span", "script", "section", "textarea", "brs"}
		for _, tag := range nonVoid {
			if isVoidFastTag(tag) {
				t.Errorf("isVoidFastTag(%q) got true, want false", tag)
			}
		}
	})

	t.Run("writeFastEscapedText_scalar_and_simd_paths", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			want string
		}{
			{"empty", "", ""},
			{"short_plain", "hello world", "hello world"},
			{"short_all_specials", `<a&b>"'`, `&lt;a&amp;b&gt;"'`},
			{"short_lead_and_trail", `<mid>`, `&lt;mid&gt;`},
			{"len_15_plain", "abcdefghijklmno", "abcdefghijklmno"},
			{"len_16_plain", "abcdefghijklmnop", "abcdefghijklmnop"},
			{"len_16_first_char", "&abcdefghijklmno", "&amp;abcdefghijklmno"},
			{"len_16_last_char", "abcdefghijklmno>", "abcdefghijklmno&gt;"},
			{"long_multiple_adjacent", "0123456789abcdef<>&<>&ghijklmnop", "0123456789abcdef&lt;&gt;&amp;&lt;&gt;&amp;ghijklmnop"},
			{"long_quotes_unchanged", `0123456789abcdef"single'quote`, `0123456789abcdef"single'quote`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var b strings.Builder
				writeFastEscapedText(&b, tc.in)
				if got := b.String(); got != tc.want {
					t.Errorf("writeFastEscapedText(%q) got %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("writeFastEscapedAttr_scalar_and_simd_paths", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			want string
		}{
			{"empty", "", ""},
			{"short_plain", "plain-123", "plain-123"},
			{"short_all_five", `<>&"'`, "&lt;&gt;&amp;&#34;&#39;"},
			{"len_15_with_quote", `abcdefghijklm'n`, "abcdefghijklm&#39;n"},
			{"len_16_plain", "abcdefghijklmnop", "abcdefghijklmnop"},
			{"len_16_first_quote", `"abcdefghijklmno`, "&#34;abcdefghijklmno"},
			{"len_16_last_apos", "abcdefghijklmno'", "abcdefghijklmno&#39;"},
			{"long_all_five_repeated", `0123456789abcdef<>&"'<>&"'xyz`, "0123456789abcdef&lt;&gt;&amp;&#34;&#39;&lt;&gt;&amp;&#34;&#39;xyz"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var b strings.Builder
				writeFastEscapedAttr(&b, tc.in)
				if got := b.String(); got != tc.want {
					t.Errorf("writeFastEscapedAttr(%q) got %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("hasUnsafeFastAnimScheme_and_sanitizeFastSVGAnimValue", func(t *testing.T) {
		unsafe := []string{
			"javascript:alert(1)",
			"  \t\n\x01JaVaScRiPt:alert(1)",
			"vbscript:msgbox(1)",
			"data:text/html,<script>",
			"\x7fdata:image/svg+xml,x",
		}
		for _, s := range unsafe {
			if !hasUnsafeFastAnimScheme(s) {
				t.Errorf("hasUnsafeFastAnimScheme(%q) got false, want true", s)
			}
			if got := sanitizeFastSVGAnimValue("to", s); got != "about:blank" {
				t.Errorf("sanitizeFastSVGAnimValue(to, %q) got %q, want %q", s, got, "about:blank")
			}
		}

		safe := []string{"", "   ", "0", "100px", "https://example.com/a", "http://example.com", "javascrip"}
		for _, s := range safe {
			if hasUnsafeFastAnimScheme(s) {
				t.Errorf("hasUnsafeFastAnimScheme(%q) got true, want false", s)
			}
			if got := sanitizeFastSVGAnimValue("from", s); got != s {
				t.Errorf("sanitizeFastSVGAnimValue(from, %q) got %q, want %q", s, got, s)
			}
		}

		if got := sanitizeFastSVGAnimValue("values", "0; 50; 100"); got != "0; 50; 100" {
			t.Errorf("safe values got %q, want %q", got, "0; 50; 100")
		}
		if got := sanitizeFastSVGAnimValue("values", "0; javascript:alert(1); 100"); got != "0; about:blank; 100" {
			t.Errorf("mixed unsafe values got %q, want %q", got, "0; about:blank; 100")
		}
		if got := sanitizeFastSVGAnimValue("VALUES", " https://a.test ; vbscript:x "); got != "https://a.test; about:blank" {
			t.Errorf("uppercase VALUES mixed unsafe got %q, want %q", got, "https://a.test; about:blank")
		}
		if got := sanitizeFastSVGAnimValue("by", "a;javascript:x"); got != "a;javascript:x" {
			t.Errorf("non-values attr with semicolon got %q, want unchanged", got)
		}
	})

	t.Run("sanitizeFastAttrValue_modes", func(t *testing.T) {
		if val, ok := sanitizeFastAttrValue("srcset", "javascript:alert(1) 1x", false); ok || val != "" {
			t.Errorf("all-unsafe srcset got (%q, %v), want (\"\", false)", val, ok)
		}
		if val, ok := sanitizeFastAttrValue("href", "data:image/png;base64,AA", true); !ok || val != "data:image/png;base64,AA" {
			t.Errorf("bypassURL href got (%q, %v), want preserved", val, ok)
		}
		if val, ok := sanitizeFastAttrValue("to", "javascript:alert(1)", false); !ok || val != "about:blank" {
			t.Errorf("SVG anim attr got (%q, %v), want (\"about:blank\", true)", val, ok)
		}
	})

	t.Run("serializeFastElementHTML_classes_attrs_and_all_children", func(t *testing.T) {
		if got := serializeFastElementHTML(nil); got != "" {
			t.Errorf("serializeFastElementHTML(nil) got %q, want empty", got)
		}
		var b strings.Builder
		writeFastElement(&b, nil)
		if b.Len() != 0 {
			t.Errorf("writeFastElement(nil) wrote %q, want empty", b.String())
		}

		styled := css.Style(css.Color("red"))
		el := &view.ElementNode{
			Tag: "div",
			Items: []view.Item{
				nil,
				view.Attr{Name: "class", Value: "c1", Set: true},
				view.Attr{Name: "class", Value: "", Set: true},
				view.DynamicAttr{Name: "class", Eval: func(view.TrackToken) string { return "c2" }},
				view.DynamicAttr{Name: "CLASS", Eval: nil},
				styled,
				view.ExternalClassItem{ClassName: "ext"},
				view.ExternalClassItem{ClassName: ""},
				view.Attr{Name: "hidden", Bool: true, Set: true},
				view.Attr{Name: "data-skip", Value: "nope", Set: false},
				view.Attr{Name: "srcset", Value: "javascript:alert(1) 1x", Set: true},
				view.DynamicAttr{Name: "data-dyn", Eval: func(view.TrackToken) string { return "v<1>" }},
				view.DynamicAttr{Name: "data-empty", Eval: func(view.TrackToken) string { return "" }},
				view.DynamicAttr{Name: "onclick", Eval: func(view.TrackToken) string { return "bad()" }},
				view.DynamicBoolAttr{Name: "disabled", Eval: func(view.TrackToken) bool { return true }},
				view.DynamicBoolAttr{Name: "readonly", Eval: func(view.TrackToken) bool { return false }},
				view.DynamicBoolAttr{Name: "onload", Eval: func(view.TrackToken) bool { return true }},
				view.DynamicBoolAttr{Name: "checked", Eval: nil},
				view.NoneNode{},
				(*view.NoneNode)(nil),
				(*view.TextNode)(nil),
				&view.TextNode{Content: "ptr<txt>"},
				&view.BindTextNode{Eval: func(view.TrackToken) string { return "bind&txt" }},
				&view.BindTextNode{Eval: nil},
				&view.BindIntNode{Eval: func(view.TrackToken) int { return -42 }},
				&view.BindIntNode{Eval: nil},
				(*view.FragmentNode)(nil),
				&view.FragmentNode{Items: []view.Item{nil, view.TextNode{Content: "frag"}}},
				&view.ElementNode{Tag: "br", Items: []view.Item{view.TextNode{Content: "ignored"}}},
				view.RawHTMLNode{HTML: "<b>raw</b>"},
				&view.CondNode{},
				&view.SwitchNode{},
				&view.ForNode{},
				&view.AwaitNode{},
				&view.SuspenseNode{},
				&view.ErrorBoundaryNode{},
				&view.PortalNode{},
			},
		}
		got := serializeFastElementHTML(el)
		for _, want := range []string{
			`class="c1 c2 ` + styled.StyleClassName() + ` ext"`,
			` hidden`,
			` data-dyn="v&lt;1&gt;"`,
			` disabled`,
			`ptr&lt;txt&gt;`,
			`bind&amp;txt`,
			`-42`,
			`frag`,
			`<br>`,
			strings.Repeat("<!--$-->", 8),
		} {
			if !strings.Contains(got, want) {
				t.Errorf("serializeFastElementHTML missing %q in %q", want, got)
			}
		}
		for _, forbidden := range []string{"data-skip", "data-empty", "onclick", "onload", "readonly", "checked", "ignored", "<b>raw</b>", "</br>"} {
			if strings.Contains(got, forbidden) {
				t.Errorf("serializeFastElementHTML unexpectedly contained %q in %q", forbidden, got)
			}
		}

		// Nil child node passed directly to writeFastChildNode must not panic or write.
		b.Reset()
		writeFastChildNode(&b, nil)
		if b.Len() != 0 {
			t.Errorf("writeFastChildNode(nil) wrote %q, want empty", b.String())
		}
	})

	t.Run("appendFastSpaceToken", func(t *testing.T) {
		if got := appendFastSpaceToken("", "a"); got != "a" {
			t.Errorf("got %q, want %q", got, "a")
		}
		if got := appendFastSpaceToken("a", "b"); got != "a b" {
			t.Errorf("got %q, want %q", got, "a b")
		}
	})
}

func TestUnitAppSSRHydrateScanHelpers(t *testing.T) {
	t.Run("tag_and_attr_classifiers", func(t *testing.T) {
		if !hydrateIsValidHTMLTag("custom-el1") || hydrateIsValidHTMLTag("") || hydrateIsValidHTMLTag("1div") || hydrateIsValidHTMLTag("div ") {
			t.Errorf("unexpected hydrateIsValidHTMLTag results")
		}
		if !isValidAttrASCII(":xlink_1.a-b") || isValidAttrASCII("") || isValidAttrASCII("9a") || isValidAttrASCII("a=b") {
			t.Errorf("unexpected isValidAttrASCII results")
		}
		if !isBlockedAttrFast("onclick") || !isBlockedAttrFast("ON") || !isBlockedAttrFast("srcdoc") || !isBlockedAttrFast("SRCDOC") {
			t.Errorf("expected blocked attrs to return true")
		}
		if isBlockedAttrFast("o") || isBlockedAttrFast("order") || isBlockedAttrFast("src") || isBlockedAttrFast("id") {
			t.Errorf("expected safe attrs not to be blocked")
		}
		if !isClassAttrFast("class") || !isClassAttrFast("CLASS") || isClassAttrFast("clas") || isClassAttrFast("classes") {
			t.Errorf("unexpected isClassAttrFast results")
		}
		if !isStyleAttrFast("style") || !isStyleAttrFast("Style") || isStyleAttrFast("styl") || isStyleAttrFast("styles") {
			t.Errorf("unexpected isStyleAttrFast results")
		}
		if !eqFoldASCII("AbC", "abc") || eqFoldASCII("ab", "abc") || eqFoldASCII("abd", "abc") {
			t.Errorf("unexpected eqFoldASCII results")
		}
		if !hydrateEqualFoldASCII("AbC", "aBc") || hydrateEqualFoldASCII("ab", "abc") || hydrateEqualFoldASCII("abx", "aby") {
			t.Errorf("unexpected hydrateEqualFoldASCII results")
		}
		if !isURLAttrFast("href") || !isURLAttrFast("XLINK:HREF") || isURLAttrFast("title") || isURLAttrFast("verylongattrname") {
			t.Errorf("unexpected isURLAttrFast results")
		}
		if !hydrateIsVoidTag("IMG") || !hydrateIsVoidTag("br") || hydrateIsVoidTag("div") || hydrateIsVoidTag("section") {
			t.Errorf("unexpected hydrateIsVoidTag results")
		}
		for _, tag := range []string{"title", "TITLE", "style", "Style", "option", "script", "textarea", "TEXTAREA"} {
			if !hydrateIsRCDATAOrRAWTEXTTag(tag) {
				t.Errorf("hydrateIsRCDATAOrRAWTEXTTag(%q) got false, want true", tag)
			}
		}
		for _, tag := range []string{"div", "p", "span", "section123"} {
			if hydrateIsRCDATAOrRAWTEXTTag(tag) {
				t.Errorf("hydrateIsRCDATAOrRAWTEXTTag(%q) got true, want false", tag)
			}
		}
	})

	t.Run("isStaticSubtree_all_branches_and_depth_limit", func(t *testing.T) {
		if !isStaticSubtree(nil, 0) {
			t.Errorf("nil node should be static")
		}
		if isStaticSubtree(view.TextNode{Content: "deep"}, 17) {
			t.Errorf("depth > 16 must return false")
		}
		if !isStaticSubtree(&view.FragmentNode{Items: []view.Item{nil, view.TextNode{Content: "ok"}, &view.PortalSlotNode{ID: "p"}}}, 0) {
			t.Errorf("static fragment should be static")
		}
		if !isStaticSubtree((*view.FragmentNode)(nil), 0) {
			t.Errorf("nil FragmentNode should be static")
		}
		if isStaticSubtree(&view.FragmentNode{Items: []view.Item{head.Title("t")}}, 0) {
			t.Errorf("fragment with HeadDirective must not be static")
		}
		if isStaticSubtree(&view.FragmentNode{Items: []view.Item{view.GlobalEventHandler{}}}, 0) {
			t.Errorf("fragment with GlobalEventHandler must not be static")
		}
		if !isStaticSubtree(&view.ElementNode{Tag: ""}, 0) {
			t.Errorf("empty tag ElementNode should be static")
		}
		if !isStaticSubtree(&view.ElementNode{Tag: "div", Items: []view.Item{nil, view.Attr{Name: "id", Value: "x", Set: true}, view.ExternalClassItem{ClassName: "c"}, view.TextNode{Content: "hi"}}}, 0) {
			t.Errorf("static element should be static")
		}
		if isStaticSubtree(&view.ElementNode{Tag: "div", Items: []view.Item{view.EventHandler{}}}, 0) {
			t.Errorf("element with EventHandler must not be static")
		}
		if isStaticSubtree(&view.ElementNode{Tag: "div", Items: []view.Item{&view.BindTextNode{}}}, 0) {
			t.Errorf("element with BindTextNode must not be static")
		}
		if isStaticSubtree(&view.CondNode{}, 0) {
			t.Errorf("CondNode must not be static")
		}
	})

	t.Run("scope_and_digit_matchers", func(t *testing.T) {
		if !intMatchesASCII(0, "0") || !intMatchesASCII(9, "9") || !intMatchesASCII(123, "123") || !intMatchesASCII(-7, "-7") {
			t.Errorf("expected intMatchesASCII to match valid ints")
		}
		if intMatchesASCII(5, "") || intMatchesASCII(5, "05") || intMatchesASCII(12, "13") || intMatchesASCII(12, "123") {
			t.Errorf("expected intMatchesASCII to reject mismatches")
		}

		prefix := string(appendScopePrefix(make([]byte, 0, 16), "0.1", "k%201"))
		if prefix != "0.1:K:k%201." {
			t.Fatalf("appendScopePrefix got %q, want %q", prefix, "0.1:K:k%201.")
		}

		if end, ok := matchScopeCommentPrefix("<!--$0.1:K:k%201.42-->", 0, 22, '$', prefix, 42); !ok || end != 22 {
			t.Errorf("matchScopeCommentPrefix(42) got (%d, %v), want (22, true)", end, ok)
		}
		if _, ok := matchScopeCommentPrefix("<!--$0.1:K:k%201.42-->", 0, 22, '/', prefix, 42); ok {
			t.Errorf("matchScopeCommentPrefix wrong lead byte should fail")
		}
		if _, ok := matchScopeCommentPrefix("<!--$0.1:K:k%201.42->", 0, 21, '$', prefix, 42); ok {
			t.Errorf("matchScopeCommentPrefix truncated close should fail")
		}
		if _, ok := matchScopeCommentPrefix("short", 0, 5, '$', prefix, 42); ok {
			t.Errorf("matchScopeCommentPrefix short input should fail")
		}
		if !equalsScopePrefix("0.1:K:k%201.42", prefix, 42) || equalsScopePrefix("0.1:K:k%201.42x", prefix, 42) || equalsScopePrefix("0.1:K:", prefix, 0) {
			t.Errorf("unexpected equalsScopePrefix results")
		}
		if end, ok := matchScopeComment("<!--$0.1:K:k%201.3-->x", 0, 22, '$', "0.1", "k%201", 3); !ok || end != 21 {
			t.Errorf("matchScopeComment got (%d, %v), want (21, true)", end, ok)
		}
		if _, ok := matchScopeComment("<!--$0.1:X:k%201.3-->", 0, 21, '$', "0.1", "k%201", 3); ok {
			t.Errorf("matchScopeComment malformed :K: should fail")
		}
		if !equalsScopeParts("0.1:K:k%201.12", "0.1", "k%201", 12) || equalsScopeParts("0.1:K:k%201.13", "0.1", "k%201", 12) {
			t.Errorf("unexpected equalsScopeParts results")
		}
		if !attrSpanHasDataFWPrefix(` id="a" data-fw="0.1:K:k%201.7" title='data-fw="fake"'`, prefix, 7) {
			t.Errorf("expected attrSpanHasDataFWPrefix to match real attr")
		}
		if attrSpanHasDataFWPrefix(` title='data-fw="0.1:K:k%201.7"'`, prefix, 7) {
			t.Errorf("attrSpanHasDataFWPrefix must ignore data-fw inside quoted value")
		}
		if !attrSpanHasDataFWParts(` data-fw='0.1:K:k%201.15'`, "0.1", "k%201", 15) {
			t.Errorf("expected attrSpanHasDataFWParts to match single-quoted attr")
		}
	})

	t.Run("open_close_attr_and_skip_scanners", func(t *testing.T) {
		aStart, aEnd, after, ok := matchOpenTag(`<DIV title="a>b" data-fw=0.1>`, 0, 29, "div")
		if !ok || after != 29 {
			t.Fatalf("matchOpenTag got (%d, %d, %d, %v), want ok with after=29", aStart, aEnd, after, ok)
		}
		if v, found := findAttrValue(`<DIV title="a>b" data-fw=0.1>`[aStart:aEnd], "data-fw"); !found || v != "0.1" {
			t.Errorf("findAttrValue unquoted got (%q, %v), want (\"0.1\", true)", v, found)
		}
		if v, found := findAttrValue(` bool / id = 'hi' `, "id"); !found || v != "hi" {
			t.Errorf("findAttrValue spaced single-quoted got (%q, %v), want (\"hi\", true)", v, found)
		}
		if _, _, _, ok := matchOpenTag(`<division>`, 0, 10, "div"); ok {
			t.Errorf("matchOpenTag must not match prefix tag name")
		}
		if _, _, _, ok := matchOpenTag(`<div title="unclosed>`, 0, 21, "div"); ok {
			t.Errorf("matchOpenTag must fail on unclosed quote")
		}
		if _, _, after, ok := matchOpenTag(`<span>`, 0, 6, "span"); !ok || after != 6 {
			t.Errorf("matchOpenTag bare tag got ok=%v after=%d, want true, 6", ok, after)
		}

		if after, ok := matchCloseTag(`</DIV  >`, 0, 8, "div"); !ok || after != 8 {
			t.Errorf("matchCloseTag with spaces got (%d, %v), want (8, true)", after, ok)
		}
		if _, ok := matchCloseTag(`</div`, 0, 5, "div"); ok {
			t.Errorf("matchCloseTag truncated should fail")
		}
		if _, ok := matchCloseTag(`</span>`, 0, 7, "div"); ok {
			t.Errorf("matchCloseTag wrong tag should fail")
		}

		doc := `<div><!-- </div> --><span title="</div>"><br></span></div>after`
		if end := skipToClosingTag(doc, 5, len(doc), "div"); end != len(doc)-len("after") {
			t.Errorf("skipToClosingTag got %d, want %d", end, len(doc)-len("after"))
		}
		if end := skipToClosingTag(`<div>unclosed`, 5, 13, "div"); end != -1 {
			t.Errorf("skipToClosingTag unclosed tag got %d, want -1", end)
		}
		if end := skipToClosingTag(`<!-- unclosed`, 0, 13, "div"); end != -1 {
			t.Errorf("skipToClosingTag unclosed comment got %d, want -1", end)
		}
		if end := skipToClosingTag(`<div`, 0, 4, "div"); end != -1 {
			t.Errorf("skipToClosingTag truncated open got %d, want -1", end)
		}
		if end := skipToClosingTag(`</div`, 0, 5, "div"); end != -1 {
			t.Errorf("skipToClosingTag truncated close got %d, want -1", end)
		}
	})

	t.Run("unescapeInnerHTMLText", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"plain", "plain"},
			{"&amp;&lt;&gt;&quot;&apos;&#39;&#x27;&#X27;", "&<>\"''''"},
			{"a&nbsp;b", "a\u00a0b"},
			{"&#65;&#x42;&#X1F600;", "AB\U0001F600"},
			{"&#0;&#x110000;&#xZZ;&unknown;&verylongentityname;&", "&#0;&#x110000;&#xZZ;&unknown;&verylongentityname;&"},
			{"&&lt;;", "&<;"},
		}
		for _, tc := range cases {
			if got := unescapeInnerHTMLText(tc.in); got != tc.want {
				t.Errorf("unescapeInnerHTMLText(%q) got %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("escapeQueryKey", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"", ""},
			{"abcXYZ019-_.~", "abcXYZ019-_.~"},
			{"a b", "a+b"},
			{"a>b&c=d/e%f", "a%3Eb%26c%3Dd%2Fe%25f"},
			{"café", "caf%C3%A9"},
		}
		for _, tc := range cases {
			if got := escapeQueryKey(tc.in); got != tc.want {
				t.Errorf("escapeQueryKey(%q) got %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("matchDigitsAt_multidigit_and_bounds", func(t *testing.T) {
		for _, idx := range []int32{0, 9, 10, 42, 123456} {
			s := strconv.Itoa(int(idx)) + "x"
			if end, ok := matchDigitsAt(s, 0, idx); !ok || end != len(s)-1 {
				t.Errorf("matchDigitsAt(%q, 0, %d) got (%d, %v), want (%d, true)", s, idx, end, ok, len(s)-1)
			}
			if _, ok := matchDigitsAt(s[:len(s)-2], 0, idx); ok {
				t.Errorf("matchDigitsAt truncated for %d should fail", idx)
			}
		}
	})
}

func TestUnitAppSSRBootReplayPortableAndNormalizePath(t *testing.T) {
	t.Run("isToggle_and_isSubmitControlTagType", func(t *testing.T) {
		if !isToggleControlTagType("INPUT", "checkbox") || !isToggleControlTagType("INPUT", "radio") {
			t.Errorf("expected checkbox/radio INPUT to be toggle controls")
		}
		if isToggleControlTagType("INPUT", "text") || isToggleControlTagType("BUTTON", "checkbox") {
			t.Errorf("unexpected toggle control match")
		}
		if !isSubmitControlTagType("BUTTON", "") || !isSubmitControlTagType("BUTTON", "submit") ||
			!isSubmitControlTagType("INPUT", "submit") || !isSubmitControlTagType("INPUT", "image") {
			t.Errorf("expected submit controls to return true")
		}
		if isSubmitControlTagType("BUTTON", "button") || isSubmitControlTagType("BUTTON", "reset") ||
			isSubmitControlTagType("INPUT", "text") || isSubmitControlTagType("DIV", "submit") {
			t.Errorf("expected non-submit controls to return false")
		}
	})

	t.Run("shouldSkipBootReplayItem_edges", func(t *testing.T) {
		plan := []bootReplayPlanItem{
			{Type: "submit", TargetTag: "FORM", FormGroupID: 1},
			{Type: "click", TargetTag: "BUTTON", InputType: "", IsSubmitCtrl: true, SubmitFormID: 1},
			{Type: "click", TargetTag: "INPUT", InputType: "image", IsSubmitCtrl: true, SubmitFormID: 0},
			{Type: "click", TargetTag: "LABEL", LabelCtrlTag: "INPUT", LabelCtrlType: "radio"},
			{Type: "click", TargetTag: "LABEL", LabelCtrlTag: "BUTTON", LabelCtrlType: "button"},
			{Type: "keydown", TargetTag: "INPUT", InputType: "checkbox"},
		}
		if shouldSkipBootReplayItem(plan, -1) || shouldSkipBootReplayItem(plan, len(plan)) {
			t.Errorf("out-of-bounds idx must return false")
		}
		if shouldSkipBootReplayItem(plan, 1) {
			t.Errorf("submit click preceded by submit (not followed) must not be skipped")
		}
		if shouldSkipBootReplayItem(plan, 2) {
			t.Errorf("submit ctrl with SubmitFormID==0 must not be skipped")
		}
		if !shouldSkipBootReplayItem(plan, 3) {
			t.Errorf("label for radio must be skipped")
		}
		if shouldSkipBootReplayItem(plan, 4) || shouldSkipBootReplayItem(plan, 5) {
			t.Errorf("label for button and keydown on checkbox must not be skipped")
		}
	})

	t.Run("escapeCSSAttrValue_edges", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"", ""},
			{"plain-scope-1", "plain-scope-1"},
			{`\"` + "\n\r\x00", `\\\"\a \d \fffd `},
			{"utf8-日本語", "utf8-日本語"},
		}
		for _, tc := range cases {
			if got := escapeCSSAttrValue(tc.in); got != tc.want {
				t.Errorf("escapeCSSAttrValue(%q) got %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("normalizeIndexPath_edges", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"", "/"},
			{"/", "/"},
			{"/index.html", "/"},
			{"index.html", "index.html"},
			{"/index.html/sub", "/index.html/sub"},
			{"/docs/index.html", "/docs"},
			{"/a/index.html/index.html", "/a/index.html"},
		}
		for _, tc := range cases {
			if got := normalizeIndexPath(tc.in); got != tc.want {
				t.Errorf("normalizeIndexPath(%q) got %q, want %q", tc.in, got, tc.want)
			}
		}
	})
}
