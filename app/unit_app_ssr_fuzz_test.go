//go:build !js || !wasm

package app

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzUnitAppSSRWriteSafeRAWTEXT(f *testing.F) {
	f.Add("", "script")
	f.Add("</script>", "script")
	f.Add("</ScRiPt></SCRIPT></script", "script")
	f.Add("</style></STYLE><style>", "style")
	f.Add("<script>const x = `</script>`;</script>", "script")
	f.Add("\xff\xfe</script>\u2028\u2029", "script")

	f.Fuzz(func(t *testing.T, s string, tag string) {
		if tag != "script" && tag != "style" {
			tag = "script"
		}
		var b strings.Builder
		writeSafeRAWTEXT(&b, s, tag)
		out := b.String()

		// Property 1: output must never contain an unescaped closing </tag (ASCII case-insensitive).
		needle := "</" + tag
		low := strings.ToLower(out)
		if idx := strings.Index(low, needle); idx >= 0 {
			// Verify equalFoldASCII didn't miss an ASCII match (strings.ToLower can expand Unicode,
			// so confirm the raw slice at the original string actually matches ASCII).
			for i := 0; i+len(needle) <= len(out); i++ {
				if out[i] == '<' && out[i+1] == '/' && equalFoldASCII(out[i+2:i+len(needle)], tag) {
					t.Fatalf("writeSafeRAWTEXT(%q, %q) leaked raw %q at %d in %q", s, tag, out[i:i+len(needle)], i, out)
				}
			}
		}

		// Property 2: idempotence (running again on already-escaped output changes nothing).
		var b2 strings.Builder
		writeSafeRAWTEXT(&b2, out, tag)
		if got2 := b2.String(); got2 != out {
			t.Fatalf("writeSafeRAWTEXT not idempotent for %q (%s): %q != %q", s, tag, got2, out)
		}

		// Property 3: output only inserts '\' bytes, so len(out) >= len(s).
		if len(out) < len(s) {
			t.Fatalf("writeSafeRAWTEXT shrunk input: len(%q)=%d < len(%q)=%d", out, len(out), s, len(s))
		}
	})
}

func FuzzUnitAppSSREscapeCSSAttrValue(f *testing.F) {
	f.Add("")
	f.Add(`scope-1`)
	f.Add(`a"b\c` + "\n\r\x00")
	f.Add(`"][onclick="alert(1)`)
	f.Add("\u2028\u2029\xff\xfe")

	f.Fuzz(func(t *testing.T, s string) {
		out := escapeCSSAttrValue(s)
		if strings.ContainsAny(out, "\n\r\x00") {
			t.Fatalf("escapeCSSAttrValue(%q) left control char in %q", s, out)
		}
		// Every '"' in output must be preceded by an odd number of backslashes.
		for i := 0; i < len(out); i++ {
			if out[i] == '"' {
				bs := 0
				for j := i - 1; j >= 0 && out[j] == '\\'; j-- {
					bs++
				}
				if bs%2 == 0 {
					t.Fatalf("escapeCSSAttrValue(%q) left unescaped quote at %d in %q", s, i, out)
				}
			}
		}
	})
}

func FuzzUnitAppSSRHydrateUnescapeAndQuery(f *testing.F) {
	f.Add("")
	f.Add("plain-key_1.2~")
	f.Add("a b&c=d>e<f%g")
	f.Add("&amp;&lt;&gt;&quot;&apos;&#39;&#x27;&nbsp;&#65;&#x1F600;")
	f.Add("&#0;&#x110000;&#xZZZZ;&;&amp;;&&lt;;")
	f.Add("café\u2028\u2029\xff\xfe")

	f.Fuzz(func(t *testing.T, s string) {
		// Property 1: escapeQueryKey must exactly match net/url.QueryEscape.
		gotQ := escapeQueryKey(s)
		wantQ := url.QueryEscape(s)
		if gotQ != wantQ {
			t.Fatalf("escapeQueryKey(%q) got %q, want %q", s, gotQ, wantQ)
		}

		// Property 2: unescapeInnerHTMLText never panics and preserves UTF-8 validity.
		out := unescapeInnerHTMLText(s)
		if utf8.ValidString(s) && !utf8.ValidString(out) {
			t.Fatalf("unescapeInnerHTMLText(%q) produced invalid UTF-8: %q", s, out)
		}
	})
}

func FuzzUnitAppSSRHydrateTagScanners(f *testing.F) {
	f.Add(`<div id="a" data-fw="0.1"><span>hi</span></div>`, "div")
	f.Add(`<!-- </div> --><div title="</div>"><br></div>`, "div")
	f.Add(`<DIV a='b>c' data-fw=0>`, "div")
	f.Add(`<div`, "div")
	f.Add(`</div`, "div")
	f.Add(`<!--`, "div")
	f.Add(`""''<>/>`, "a")

	f.Fuzz(func(t *testing.T, htmlStr, tag string) {
		if len(tag) == 0 || len(htmlStr) > 4096 {
			return
		}
		aStart, aEnd, after, ok := matchOpenTag(htmlStr, 0, len(htmlStr), tag)
		if ok {
			if aStart < 0 || aEnd < aStart || aEnd > len(htmlStr) || after <= aEnd || after > len(htmlStr) {
				t.Fatalf("matchOpenTag returned invalid bounds (%d,%d,%d) for len=%d", aStart, aEnd, after, len(htmlStr))
			}
			_, _ = findAttrValue(htmlStr[aStart:aEnd], "data-fw")
			_ = attrSpanHasDataFWPrefix(htmlStr[aStart:aEnd], "0.", 1)
			_ = attrSpanHasDataFWParts(htmlStr[aStart:aEnd], "0", "k", 1)
		}
		if cAfter, cOK := matchCloseTag(htmlStr, 0, len(htmlStr), tag); cOK {
			if cAfter <= 0 || cAfter > len(htmlStr) {
				t.Fatalf("matchCloseTag returned invalid bound %d for len=%d", cAfter, len(htmlStr))
			}
		}
		end := skipToClosingTag(htmlStr, 0, len(htmlStr), tag)
		if end != -1 && (end <= 0 || end > len(htmlStr)) {
			t.Fatalf("skipToClosingTag returned invalid bound %d for len=%d", end, len(htmlStr))
		}
	})
}

func FuzzUnitAppSSRLastIndexFoldASCII(f *testing.F) {
	f.Add("<html><body>hi</body></html>", "</body>")
	f.Add("İstanbul 300K </BODY></HTML>", "</body>")
	f.Add("</body></body>", "</body>")
	f.Add("", "")
	f.Add("a", "ab")

	f.Fuzz(func(t *testing.T, s, needle string) {
		lowerNeedle := ""
		var nb strings.Builder
		for i := 0; i < len(needle); i++ {
			c := needle[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			nb.WriteByte(c)
		}
		lowerNeedle = nb.String()

		got := lastIndexFoldASCII(s, lowerNeedle)
		// Brute-force oracle matching ASCII fold byte-for-byte.
		want := -1
		if len(lowerNeedle) == 0 {
			want = len(s)
		} else if len(s) >= len(lowerNeedle) {
			for i := len(s) - len(lowerNeedle); i >= 0; i-- {
				match := true
				for j := 0; j < len(lowerNeedle); j++ {
					c := s[i+j]
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					}
					if c != lowerNeedle[j] {
						match = false
						break
					}
				}
				if match {
					want = i
					break
				}
			}
		}
		if got != want {
			t.Fatalf("lastIndexFoldASCII(%q, %q) got %d, want %d", s, lowerNeedle, got, want)
		}
	})
}
