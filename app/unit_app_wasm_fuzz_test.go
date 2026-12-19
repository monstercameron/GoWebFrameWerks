//go:build !js || !wasm

package app

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func FuzzUnitHydrateUnescapeInnerHTMLText(f *testing.F) {
	seeds := []string{
		"",
		"plain ascii",
		"&amp;&lt;&gt;&quot;&apos;&#39;&#x27;&#X27;&nbsp;",
		"&#65;&#x42;&#0;&#x110000;&#xD800;&#xDFFF;",
		"&amp;amp;",
		"unterminated &amp &lt & &; &1234567890123;",
		"utf8 café 😀 \u2028\u2029 \xff\xfe",
		strings.Repeat("&lt;", 200),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := unescapeInnerHTMLText(s)
		// Fast path: input without '&' must return identically.
		if !strings.ContainsRune(s, '&') && got != s {
			t.Fatalf("unescapeInnerHTMLText(%q) got %q, want unchanged", s, got)
		}
		// Never panics and output cannot grow unboundedly beyond input length.
		if len(got) > len(s)+len(s)*2 {
			t.Fatalf("unescapeInnerHTMLText(%q) grew unexpectedly: len=%d", s, len(got))
		}
	})
}

func FuzzUnitHydrateEscapeQueryKey(f *testing.F) {
	seeds := []string{
		"",
		"simple-key_1.2~3",
		"hello world",
		"a&b=c/d?e#f+g%h",
		"日本語/key 😀",
		"\x00\x01\x7f\x80\xff",
		"</script><img src=x onerror=1>",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := escapeQueryKey(s)
		want := url.QueryEscape(s)
		if got != want {
			t.Fatalf("escapeQueryKey(%q) got %q, want %q", s, got, want)
		}
	})
}

func FuzzUnitHydrateHTMLScanners(f *testing.F) {
	f.Add(`<tr data-fw="0:K:1.2" title='data-fw="9:K:9.9"'><td>x</td></tr>`, "tr", "0", "1", int32(2))
	f.Add(`<div><!--</div>--><br><div>in</div></div>tail`, "div", "0", "k", int32(0))
	f.Add(`<!--$0:K:a+b.12-->val<!--/0:K:a+b.12-->`, "span", "0", "a+b", int32(12))
	f.Add(`<unclosed attr=">`, "div", "", "", int32(-1))
	f.Add(`<!-- unterminated comment`, "div", "0", "k", int32(1))
	f.Add(`</div   >`, "div", "0", "k", int32(0))

	f.Fuzz(func(t *testing.T, html, tag, scope, key string, idx int32) {
		endPos := len(html)
		if aS, aE, after, ok := matchOpenTag(html, 0, endPos, tag); ok {
			if aS < 0 || aE < aS || after < aE || after > endPos {
				t.Fatalf("matchOpenTag returned out-of-bounds indices (%d,%d,%d) for len=%d", aS, aE, after, endPos)
			}
			span := html[aS:aE]
			_, _ = findAttrValue(span, "data-fw")
			_ = attrSpanHasDataFWParts(span, scope, key, idx)
			_ = skipToClosingTag(html, after, endPos, tag)
		}
		if after, ok := matchCloseTag(html, 0, endPos, tag); ok {
			if after < 0 || after > endPos {
				t.Fatalf("matchCloseTag returned out-of-bounds %d for len=%d", after, endPos)
			}
		}
		if after, ok := matchScopeComment(html, 0, endPos, '$', scope, key, idx); ok {
			if after < 0 || after > endPos {
				t.Fatalf("matchScopeComment returned out-of-bounds %d for len=%d", after, endPos)
			}
		}
		// Spoofed data-fw strictly inside another quoted attribute must never match.
		spoof := `<div title='data-fw="` + scope + `:K:` + key + `.` + strconv.Itoa(int(idx)) + `"'></div>`
		if aS, aE, _, ok := matchOpenTag(spoof, 0, len(spoof), "div"); ok {
			if !strings.ContainsAny(scope+key, "'") && attrSpanHasDataFWParts(spoof[aS:aE], scope, key, idx) {
				t.Fatalf("spoofed data-fw inside quoted title matched for scope=%q key=%q idx=%d", scope, key, idx)
			}
		}
	})
}

func FuzzUnitHydrateIntMatchesASCII(f *testing.F) {
	f.Add(0, "0")
	f.Add(-12345, "-12345")
	f.Add(0, "00")
	f.Add(42, " 42")
	f.Add(1, "+1")
	f.Add(9, "")

	f.Fuzz(func(t *testing.T, v int, s string) {
		roundTrip := strconv.Itoa(v)
		if !intMatchesASCII(v, roundTrip) {
			t.Fatalf("intMatchesASCII(%d, %q) got false, want true", v, roundTrip)
		}
		if intMatchesASCII(v, s) && s != roundTrip {
			t.Fatalf("intMatchesASCII(%d, %q) got true, want false (canonical=%q)", v, s, roundTrip)
		}
	})
}

func FuzzUnitDomFastEscapeAndSVGAnim(f *testing.F) {
	seeds := []string{
		"",
		"plain",
		`<script>alert(1)</script>`,
		`a&b<c>d"e'f`,
		strings.Repeat("x", 24) + `<&>"'` + strings.Repeat("y", 24),
		"javascript:alert(1)",
		"java\tscript:alert(1); https://ok.example/x",
		"  \x01VbScRiPt:msgbox(1)",
		"data:text/html,<script>1</script>",
		"values",
		"onclick",
		"srcdoc",
		"style",
		"\u2028\u2029\xff",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var bt strings.Builder
		writeFastEscapedText(&bt, s)
		textOut := bt.String()
		if strings.ContainsAny(textOut, "<>") {
			t.Fatalf("writeFastEscapedText(%q) leaked raw angle bracket in %q", s, textOut)
		}

		var ba strings.Builder
		writeFastEscapedAttr(&ba, s)
		attrOut := ba.String()
		if strings.ContainsAny(attrOut, "<>\"'") {
			t.Fatalf("writeFastEscapedAttr(%q) leaked raw delimiter in %q", s, attrOut)
		}

		// SVG animation sanitizer must neutralize unsafe schemes in values/to/from/by.
		got := sanitizeFastSVGAnimValue("values", s)
		for _, part := range strings.Split(got, ";") {
			if hasUnsafeFastAnimScheme(part) {
				t.Fatalf("sanitizeFastSVGAnimValue(%q) leaked unsafe scheme part %q in %q", s, part, got)
			}
		}

		// Blocked attributes must never pass isValidFastAttr.
		if isValidFastAttr(s) {
			low := strings.ToLower(s)
			if low == "style" || low == "srcdoc" || strings.HasPrefix(low, "on") {
				t.Fatalf("isValidFastAttr(%q) got true, want false", s)
			}
		}
	})
}
