package app

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestCoverFastTagAndAttrValidation(t *testing.T) {
	tagCases := []struct {
		name string
		tag  string
		want bool
	}{
		{name: "empty", tag: "", want: false},
		{name: "starts_digit", tag: "1div", want: false},
		{name: "invalid_char", tag: "div!", want: false},
		{name: "valid_custom", tag: "my-widget2", want: true},
		{name: "blocked_script", tag: "script", want: false},
		{name: "blocked_SCRIPT_upper", tag: "SCRIPT", want: false},
		{name: "blocked_iframe", tag: "iframe", want: false},
		{name: "blocked_style", tag: "style", want: false},
		{name: "blocked_object", tag: "object", want: false},
		{name: "blocked_frameset", tag: "frameset", want: false},
	}
	for _, tc := range tagCases {
		t.Run("tag_"+tc.name, func(t *testing.T) {
			if got := isValidFastTag(tc.tag); got != tc.want {
				t.Fatalf("isValidFastTag(%q) = %v, want %v", tc.tag, got, tc.want)
			}
			if got := isValidTagASCII(tc.tag); tc.want && !got {
				t.Fatalf("isValidTagASCII(%q) = false, want true", tc.tag)
			}
		})
	}

	attrCases := []struct {
		name string
		attr string
		want bool
	}{
		{name: "empty", attr: "", want: false},
		{name: "starts_digit", attr: "9x", want: false},
		{name: "invalid_space", attr: "a b", want: false},
		{name: "valid_data", attr: "data-foo_1.2:x", want: true},
		{name: "blocked_style", attr: "STYLE", want: false},
		{name: "blocked_onclick", attr: "onclick", want: false},
		{name: "blocked_srcdoc", attr: "srcdoc", want: false},
	}
	for _, tc := range attrCases {
		t.Run("attr_"+tc.name, func(t *testing.T) {
			if got := isValidFastAttr(tc.attr); got != tc.want {
				t.Fatalf("isValidFastAttr(%q) = %v, want %v", tc.attr, got, tc.want)
			}
		})
	}

	if !isVoidFastTag("BR") || !isVoidFastTag("input") || isVoidFastTag("div") || isVoidFastTag("x") {
		t.Fatal("isVoidFastTag returned unexpected classification")
	}
}

func TestCoverFastEscapingAndSVGSanitization(t *testing.T) {
	textCases := []struct {
		name string
		in   string
		want string
	}{
		{name: "short_plain", in: "hello", want: "hello"},
		{name: "short_escape", in: "a<b>&c", want: "a&lt;b&gt;&amp;c"},
		{name: "long_plain", in: strings.Repeat("a", 32), want: strings.Repeat("a", 32)},
		{name: "long_escape_multi", in: strings.Repeat("x", 20) + "<&>" + strings.Repeat("y", 20), want: strings.Repeat("x", 20) + "&lt;&amp;&gt;" + strings.Repeat("y", 20)},
		{name: "long_escape_end", in: strings.Repeat("z", 20) + "&", want: strings.Repeat("z", 20) + "&amp;"},
	}
	for _, tc := range textCases {
		t.Run("text_"+tc.name, func(t *testing.T) {
			var b strings.Builder
			writeFastEscapedText(&b, tc.in)
			if got := b.String(); got != tc.want {
				t.Fatalf("writeFastEscapedText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	attrCases := []struct {
		name string
		in   string
		want string
	}{
		{name: "short_plain", in: "abc", want: "abc"},
		{name: "short_quotes", in: `a"b'c<&>`, want: `a&#34;b&#39;c&lt;&amp;&gt;`},
		{name: "long_plain", in: strings.Repeat("k", 24), want: strings.Repeat("k", 24)},
		{name: "long_quotes_multi", in: strings.Repeat("k", 18) + `"&'<>` + strings.Repeat("m", 18), want: strings.Repeat("k", 18) + `&#34;&amp;&#39;&lt;&gt;` + strings.Repeat("m", 18)},
		{name: "long_quote_end", in: strings.Repeat("k", 18) + `"`, want: strings.Repeat("k", 18) + `&#34;`},
	}
	for _, tc := range attrCases {
		t.Run("attr_"+tc.name, func(t *testing.T) {
			var b strings.Builder
			writeFastEscapedAttr(&b, tc.in)
			if got := b.String(); got != tc.want {
				t.Fatalf("writeFastEscapedAttr(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	// SVG animation value & URL sanitization.
	if got := sanitizeFastSVGAnimValue("to", "  \x01JavaScript:alert(1)"); got != "about:blank" {
		t.Fatalf("sanitizeFastSVGAnimValue unsafe to = %q, want about:blank", got)
	}
	if got := sanitizeFastSVGAnimValue("values", "https://a.example; vbscript:x; data:text/html,1"); got != "https://a.example; about:blank; about:blank" {
		t.Fatalf("sanitizeFastSVGAnimValue values = %q, want sanitized list", got)
	}
	if got := sanitizeFastSVGAnimValue("values", "1;2;3"); got != "1;2;3" {
		t.Fatalf("sanitizeFastSVGAnimValue safe values = %q, want 1;2;3", got)
	}
	if got := sanitizeFastSVGAnimValue("from", "10"); got != "10" {
		t.Fatalf("sanitizeFastSVGAnimValue safe from = %q, want 10", got)
	}
	if got, ok := sanitizeFastAttrValue("srcset", "javascript:alert(1)", false); ok || got != "" {
		t.Fatalf("sanitizeFastAttrValue bad srcset = (%q, %v), want (\"\", false)", got, ok)
	}
	if got, ok := sanitizeFastAttrValue("srcset", "https://img.example/a.png 1x", false); !ok || got == "" {
		t.Fatalf("sanitizeFastAttrValue safe srcset = (%q, %v), want ok", got, ok)
	}
	if got, ok := sanitizeFastAttrValue("href", "javascript:alert(1)", false); !ok || strings.Contains(strings.ToLower(got), "javascript:") {
		t.Fatalf("sanitizeFastAttrValue unsafe href = (%q, %v), want safe URL", got, ok)
	}
	if got, ok := sanitizeFastAttrValue("to", "data:text/html,boom", false); !ok || got != "about:blank" {
		t.Fatalf("sanitizeFastAttrValue unsafe SVG to = (%q, %v), want (about:blank, true)", got, ok)
	}
}

func TestCoverSerializeFastElementHTMLAllNodeKinds(t *testing.T) {
	if got := serializeFastElementHTML(nil); got != "" {
		t.Fatalf("nil element HTML = %q, want empty", got)
	}
	if got := serializeFastElementHTML(&view.ElementNode{Tag: "script"}); got != "" {
		t.Fatalf("script element HTML = %q, want empty", got)
	}

	el := &view.ElementNode{
		Tag: "div",
		Items: []view.Item{
			nil,
			view.Attr{Name: "class", Value: "a", Set: true},
			view.DynamicAttr{Name: "class", Eval: func(view.TrackToken) string { return "b" }},
			view.ExternalClassItem{ClassName: "ext"},
			view.Attr{Name: "id", Value: `x"y`, Set: true},
			view.Attr{Name: "disabled", Bool: true, Set: true},
			view.Attr{Name: "onclick", Value: "alert(1)", Set: true},
			view.Attr{Name: "srcset", Value: "javascript:bad", Set: true},
			view.DynamicAttr{Name: "title", Eval: func(view.TrackToken) string { return "hi <world>" }},
			view.DynamicAttr{Name: "onclick", Eval: func(view.TrackToken) string { return "bad()" }},
			view.DynamicAttr{Name: "data-empty", Eval: func(view.TrackToken) string { return "" }},
			view.DynamicBoolAttr{Name: "hidden", Eval: func(view.TrackToken) bool { return true }},
			view.DynamicBoolAttr{Name: "onclick", Eval: func(view.TrackToken) bool { return true }},
			view.NoneNode{},
			view.TextNode{Content: "t<1>"},
			&view.TextNode{Content: "&2"},
			&view.BindTextNode{Eval: func(view.TrackToken) string { return "bt>" }},
			&view.BindIntNode{Eval: func(view.TrackToken) int { return 42 }},
			&view.FragmentNode{Items: []view.Item{view.TextNode{Content: "frag"}}},
			&view.ElementNode{Tag: "br"},
			&view.ElementNode{Tag: "script"},
			view.RawHTMLNode{HTML: "<b>ok</b>"},
			&view.CondNode{},
		},
	}

	got := serializeFastElementHTML(el)
	for _, want := range []string{
		`<div class="a b ext"`,
		`id="x&#34;y"`,
		` disabled`,
		`title="hi &lt;world&gt;"`,
		` hidden`,
		`t&lt;1&gt;`,
		`&amp;2`,
		`bt&gt;`,
		`42`,
		`frag`,
		`<br>`,
		`<!--$-->`,
		`</div>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("serializeFastElementHTML missing %q in:\n%s", want, got)
		}
	}
	for _, banned := range []string{"onclick", "<script", "javascript:", `data-empty=`} {
		if strings.Contains(got, banned) {
			t.Fatalf("serializeFastElementHTML leaked %q in:\n%s", banned, got)
		}
	}
}

func TestCoverHydrateScanASCIIHelpers(t *testing.T) {
	if !isValidTagASCII("div") || isValidTagASCII("") || isValidTagASCII("9div") || isValidTagASCII("a/b") {
		t.Fatal("isValidTagASCII mismatch")
	}
	if !isValidAttrASCII("data-x") || isValidAttrASCII("") || isValidAttrASCII("1x") || isValidAttrASCII("a=b") {
		t.Fatal("isValidAttrASCII mismatch")
	}
	if !eqFoldASCII("SRCDOC", "srcdoc") || eqFoldASCII("srcdo", "srcdoc") || eqFoldASCII("srcdox", "srcdoc") {
		t.Fatal("eqFoldASCII mismatch")
	}
	if !isBlockedAttrFast("onClick") || !isBlockedAttrFast("SRCDOC") || isBlockedAttrFast("title") || isBlockedAttrFast("ox") {
		t.Fatal("isBlockedAttrFast mismatch")
	}
	if !isClassAttrFast("CLASS") || !isClassAttrFast("class") || isClassAttrFast("id") {
		t.Fatal("isClassAttrFast mismatch")
	}
	if !isStyleAttrFast("STYLE") || !isStyleAttrFast("style") || isStyleAttrFast("title") {
		t.Fatal("isStyleAttrFast mismatch")
	}
	if !hydrateIsRCDATAOrRAWTEXTTag("script") || !hydrateIsRCDATAOrRAWTEXTTag("TEXTAREA") || hydrateIsRCDATAOrRAWTEXTTag("div") || hydrateIsRCDATAOrRAWTEXTTag("verylongtagname") {
		t.Fatal("hydrateIsRCDATAOrRAWTEXTTag mismatch")
	}
	if !hydrateIsVoidTag("img") || hydrateIsVoidTag("div") {
		t.Fatal("hydrateIsVoidTag mismatch")
	}
	if !hydrateIsValidHTMLTag("section") || hydrateIsValidHTMLTag("1bad") {
		t.Fatal("hydrateIsValidHTMLTag mismatch")
	}
	if next, ok := matchDigitsAt("abc123", 3, 123); !ok || next != 6 {
		t.Fatalf("matchDigitsAt(123) = (%d, %v), want (6, true)", next, ok)
	}
	if _, ok := matchDigitsAt("abc5", 3, 5); !ok {
		t.Fatal("matchDigitsAt(single digit) = false, want true")
	}
	if _, ok := matchDigitsAt("abc12", 3, 123); ok {
		t.Fatal("matchDigitsAt(truncated) = true, want false")
	}
	if _, ok := matchCloseTag("</DIV>", 0, 6, "div"); !ok {
		t.Fatal("matchCloseTag(</DIV>) = false, want true")
	}
	if _, ok := matchCloseTag("</div>", 0, 6, "span"); ok {
		t.Fatal("matchCloseTag(wrong tag) = true, want false")
	}
	if _, ok := matchCloseTag("<div", 0, 4, "div"); ok {
		t.Fatal("matchCloseTag(unclosed) = true, want false")
	}
}
