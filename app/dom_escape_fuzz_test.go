//go:build !js || !wasm

package app

import (
	stdhtml "html"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestFastMountSerializeSecurity(t *testing.T) {
	t.Run("tag_and_attr_validators", func(t *testing.T) {
		validTags := []string{"div", "span", "custom-card", "H1", "svg", "linearGradient", "textarea", "a", "img"}
		for _, tag := range validTags {
			if !isValidFastTag(tag) {
				t.Errorf("isValidFastTag(%q) = false, want true", tag)
			}
		}

		invalidTags := []string{
			"", "1div", "-div", "div onclick=alert(1)", "div><script>", "div/onclick=1",
			"script", "SCRIPT", "style", "Style", "iframe", "iFrame", "object", "embed",
			"base", "meta", "applet", "frame", "frameset", "div\x00", "div\n",
		}
		for _, tag := range invalidTags {
			if isValidFastTag(tag) {
				t.Errorf("isValidFastTag(%q) = true, want false", tag)
			}
		}

		validAttrs := []string{"id", "class", "data-test_1", "aria-label", "xlink:href", "viewBox", ":custom"}
		for _, attr := range validAttrs {
			if !isValidFastAttr(attr) {
				t.Errorf("isValidFastAttr(%q) = false, want true", attr)
			}
		}

		invalidAttrs := []string{
			"", "1id", `id="x" onclick="1"`, "style", "STYLE", "srcdoc", "SRCDOC",
			"onmouseover", "OnClick", "on", "\x00onclick", " onclick", "a=b", "a>b", "a/b",
		}
		for _, attr := range invalidAttrs {
			if isValidFastAttr(attr) {
				t.Errorf("isValidFastAttr(%q) = true, want false", attr)
			}
		}
	})

	cases := []struct {
		name      string
		node      *view.ElementNode
		wantExact string
		notSubstr []string
		wantSub   []string
	}{
		{
			name: "tag_injection_attr_space",
			node: &view.ElementNode{
				Tag:   "div onclick=alert(1)",
				Items: []view.Item{view.TextNode{Content: "hi"}},
			},
			wantExact: "",
		},
		{
			name: "tag_injection_close_script",
			node: &view.ElementNode{
				Tag:   "div><script>",
				Items: []view.Item{view.TextNode{Content: "alert(1)"}},
			},
			wantExact: "",
		},
		{
			name: "blocked_script_tag",
			node: &view.ElementNode{
				Tag:   "script",
				Items: []view.Item{view.TextNode{Content: "alert(1)"}},
			},
			wantExact: "",
		},
		{
			name: "blocked_iframe_and_style_tags",
			node: &view.ElementNode{
				Tag: "div",
				Items: []view.Item{
					&view.ElementNode{Tag: "iframe", Items: []view.Item{view.Attr{Name: "src", Value: "https://evil.example", Set: true}}},
					&view.ElementNode{Tag: "style", Items: []view.Item{view.TextNode{Content: "body{display:none}"}}},
					&view.ElementNode{Tag: "object"},
					&view.ElementNode{Tag: "embed"},
					&view.ElementNode{Tag: "base", Items: []view.Item{view.Attr{Name: "href", Value: "https://evil.example", Set: true}}},
					&view.ElementNode{Tag: "meta"},
					view.TextNode{Content: "safe"},
				},
			},
			wantExact: "<div>safe</div>",
		},
		{
			name: "attr_name_breakout_and_blocked_attrs",
			node: &view.ElementNode{
				Tag: "div",
				Items: []view.Item{
					view.Attr{Name: `id="x" onclick="1"`, Value: "v", Set: true},
					view.Attr{Name: "style", Value: "background:url(javascript:alert(1))", Set: true},
					view.Attr{Name: "srcdoc", Value: "<script>alert(1)</script>", Set: true},
					view.Attr{Name: "onmouseover", Value: "alert(1)", Set: true},
					view.Attr{Name: "\x00onclick", Value: "alert(1)", Set: true},
					view.Attr{Name: "title", Value: `x" onclick="alert(1)'<>&`, Set: true},
				},
			},
			wantExact: `<div title="x&#34; onclick=&#34;alert(1)&#39;&lt;&gt;&amp;"></div>`,
		},
		{
			name: "url_javascript_and_tab_evasion",
			node: &view.ElementNode{
				Tag: "a",
				Items: []view.Item{
					view.Attr{Name: "href", Value: "javascript:alert(1)", Set: true},
					view.Attr{Name: "data-alt", Value: "ok", Set: true},
				},
			},
			wantExact: `<a href="about:blank" data-alt="ok"></a>`,
		},
		{
			name: "url_control_char_evasion",
			node: &view.ElementNode{
				Tag: "a",
				Items: []view.Item{
					view.Attr{Name: "href", Value: "java\tscript:alert(1)", Set: true},
				},
			},
			wantExact: `<a href="about:blank"></a>`,
		},
		{
			name: "srcset_mixed_safe_and_javascript",
			node: &view.ElementNode{
				Tag: "img",
				Items: []view.Item{
					view.Attr{Name: "srcset", Value: "a.png,javascript:alert(1) 2x", Set: true},
				},
			},
			wantExact: `<img srcset="a.png">`,
		},
		{
			name: "textarea_rcdata_breakout",
			node: &view.ElementNode{
				Tag:   "textarea",
				Items: []view.Item{view.TextNode{Content: "</textarea><script>alert(1)</script>"}},
			},
			wantExact: `<textarea>&lt;/textarea&gt;&lt;script&gt;alert(1)&lt;/script&gt;</textarea>`,
		},
		{
			name: "html_comment_script_breakout",
			node: &view.ElementNode{
				Tag:   "div",
				Items: []view.Item{view.TextNode{Content: "<!-- <script>alert(1)</script> -->"}},
			},
			wantExact: `<div>&lt;!-- &lt;script&gt;alert(1)&lt;/script&gt; --&gt;</div>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := serializeFastElementHTML(tc.node)
			if tc.wantExact != "" || tc.name == "tag_injection_attr_space" || tc.name == "tag_injection_close_script" || tc.name == "blocked_script_tag" {
				if got != tc.wantExact {
					t.Fatalf("serializeFastElementHTML() = %q, want %q", got, tc.wantExact)
				}
			}
			for _, sub := range tc.notSubstr {
				if strings.Contains(strings.ToLower(got), strings.ToLower(sub)) {
					t.Fatalf("output %q unexpectedly contained %q", got, sub)
				}
			}
			for _, sub := range tc.wantSub {
				if !strings.Contains(got, sub) {
					t.Fatalf("output %q missing expected %q", got, sub)
				}
			}
			assertFastHTMLInvariants(t, got)
		})
	}
}

func FuzzFastMountSerializeHTML(f *testing.F) {
	f.Add("div", "id", "row-1", "hello", "https://example.com/a", "a.png 1x")
	f.Add("div onclick=alert(1)", `id="x" onclick="1"`, `x" onmouseover="1`, "</textarea><script>alert(1)</script>", "javascript:alert(1)", "a.png,javascript:alert(1) 2x")
	f.Add("div><script>", "style", "color:red", "<!-- <script> -->", "java\tscript:alert(1)", "java\nscript:alert(1) 2x, https://ok.test/b.png 1x")
	f.Add("textarea", "srcdoc", "<script>1</script>", "</textarea><img src=x onerror=1>", "vbscript:msgbox(1)", "data:text/html,<script>1</script> 1x")
	f.Add("a", "onmouseover", "alert(1)", "A & B < C > D", "data:image/svg+xml,<svg onload=1>", ", , ")
	f.Add("script", "values", "javascript:alert(1);https://ok.test", "body", "http://example.com", "https://cdn.test/1.png 100w")
	f.Add("A", "vAlues", "0jAvAsCript:", "0", "0", "0")
	f.Add("a", "to", "x/javascript:", "0", "/?q=javascript:", "a.png?javascript: 1x")

	f.Fuzz(func(t *testing.T, tag, attrName, attrVal, text, urlVal, srcsetVal string) {
		root := &view.ElementNode{
			Tag: tag,
			Items: []view.Item{
				view.Attr{Name: attrName, Value: attrVal, Set: true},
				view.Attr{Name: "href", Value: urlVal, Set: true},
				view.Attr{Name: "srcset", Value: srcsetVal, Set: true},
				view.TextNode{Content: text},
				&view.ElementNode{
					Tag: "textarea",
					Items: []view.Item{
						view.Attr{Name: attrName, Value: attrVal, Set: true},
						view.TextNode{Content: text},
					},
				},
				&view.ElementNode{
					Tag: "img",
					Items: []view.Item{
						view.Attr{Name: "src", Value: urlVal, Set: true},
						view.Attr{Name: "srcset", Value: srcsetVal, Set: true},
					},
				},
			},
		}

		htmlOut := serializeFastElementHTML(root)
		assertFastHTMLInvariants(t, htmlOut)

		// Also guarantee a valid container wrapper exercises inner nodes even if
		// the fuzzed root tag itself was rejected.
		wrapped := serializeFastElementHTML(&view.ElementNode{
			Tag:   "div",
			Items: []view.Item{root},
		})
		assertFastHTMLInvariants(t, wrapped)
	})
}

func assertFastHTMLInvariants(t *testing.T, htmlOut string) {
	t.Helper()
	if htmlOut == "" {
		return
	}

	i := 0
	n := len(htmlOut)
	for i < n {
		if htmlOut[i] != '<' {
			// Escaped text must never introduce raw '<' or '>' outside tags.
			for i < n && htmlOut[i] != '<' {
				if htmlOut[i] == '>' {
					t.Fatalf("raw '>' found in text outside element tag in %q", htmlOut)
				}
				i++
			}
			continue
		}

		// Must have a matching closing '>' and no nested '<' inside tag.
		closeIdx := -1
		for j := i + 1; j < n; j++ {
			if htmlOut[j] == '<' {
				t.Fatalf("nested '<' before '>' inside tag in %q", htmlOut)
			}
			if htmlOut[j] == '>' {
				closeIdx = j
				break
			}
		}
		if closeIdx < 0 {
			t.Fatalf("unclosed '<' tag in %q", htmlOut)
		}

		inner := htmlOut[i+1 : closeIdx]
		i = closeIdx + 1

		if strings.HasPrefix(inner, "/") {
			closeTag := inner[1:]
			if !isValidFastTag(closeTag) {
				t.Fatalf("invalid or blocked closing tag </%s> in %q", closeTag, htmlOut)
			}
			continue
		}

		// Opening tag: split tag name from attributes.
		sp := 0
		for sp < len(inner) && inner[sp] != ' ' {
			sp++
		}
		tagName := inner[:sp]
		if !isValidFastTag(tagName) {
			t.Fatalf("invalid or blocked opening tag <%s> in %q", tagName, htmlOut)
		}

		attrPart := inner[sp:]
		p := 0
		for p < len(attrPart) {
			if attrPart[p] != ' ' {
				t.Fatalf("malformed attribute separator in tag <%s> of %q", inner, htmlOut)
			}
			p++
			if p >= len(attrPart) {
				t.Fatalf("trailing space in opening tag <%s> of %q", inner, htmlOut)
			}
			nameStart := p
			for p < len(attrPart) && attrPart[p] != '=' && attrPart[p] != ' ' {
				p++
			}
			attrName := attrPart[nameStart:p]
			if !isValidFastAttr(attrName) {
				t.Fatalf("unsafe or invalid attribute %q in opening tag of %q", attrName, htmlOut)
			}
			if p < len(attrPart) && attrPart[p] == '=' {
				p++
				if p >= len(attrPart) || attrPart[p] != '"' {
					t.Fatalf("unquoted attribute breakout for %q in %q", attrName, htmlOut)
				}
				p++
				valStart := p
				for p < len(attrPart) && attrPart[p] != '"' {
					c := attrPart[p]
					if c == '<' || c == '>' || c == '\'' {
						t.Fatalf("unescaped %q inside attribute %q value in %q", c, attrName, htmlOut)
					}
					p++
				}
				if p >= len(attrPart) || attrPart[p] != '"' {
					t.Fatalf("unterminated quoted attribute %q in %q", attrName, htmlOut)
				}
				rawVal := attrPart[valStart:p]
				p++
				if p < len(attrPart) && attrPart[p] != ' ' {
					t.Fatalf("missing space after quoted attribute %q in %q", attrName, htmlOut)
				}

				if isSensitiveFastURLAttr(attrName) {
					if hasScriptScheme(attrName, stdhtml.UnescapeString(rawVal)) {
						t.Fatalf("executable script scheme survived in %q=%q (%q)", attrName, rawVal, htmlOut)
					}
				}
			}
		}
	}
}

// hasScriptScheme reports whether a browser would run one of the addresses in
// val as a script. A scheme counts only at the start of an address:
// "0javascript:" and "/?q=javascript:" are relative addresses.
func hasScriptScheme(attrName, val string) bool {
	urls := []string{val}
	switch strings.ToLower(attrName) {
	case "values":
		urls = strings.Split(val, ";")
	case "srcset":
		urls = strings.Split(val, ",")
	}
	for _, u := range urls {
		norm := stripControlsAndSpaces(strings.ToLower(u))
		if strings.HasPrefix(norm, "javascript:") || strings.HasPrefix(norm, "vbscript:") {
			return true
		}
	}
	return false
}

func TestHasScriptScheme(t *testing.T) {
	for _, tc := range []struct {
		attr, val string
		want      bool
	}{
		{"href", "javascript:alert(1)", true},
		{"href", " \x01Java\tScript:alert(1)", true},
		{"src", "vbscript:x", true},
		{"values", "0; javascript:alert(1)", true},
		{"srcset", "a.png 1x, javascript:alert(1) 2x", true},
		{"vAlues", "0jAvAsCript:", false},
		{"href", "/?q=javascript:", false},
		{"to", "https://example.com/#vbscript:", false},
	} {
		if got := hasScriptScheme(tc.attr, tc.val); got != tc.want {
			t.Errorf("hasScriptScheme(%q, %q) = %v, want %v", tc.attr, tc.val, got, tc.want)
		}
	}
}

func isSensitiveFastURLAttr(name string) bool {
	low := strings.ToLower(name)
	switch low {
	case "href", "xlink:href", "src", "action", "formaction", "poster", "cite", "srcset", "values", "to", "from", "by":
		return true
	default:
		return false
	}
}

func stripControlsAndSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}
