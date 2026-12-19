//go:build js && wasm

package sanitize

import (
	"strings"
	"testing"
)

func TestWasmURLParityHostileAndBoundaries(t *testing.T) {
	huge := "/" + strings.Repeat("a", 16*1024)
	cases := []struct {
		name     string
		in       string
		wantSafe string
		wantOK   bool
	}{
		{name: "empty", in: "", wantSafe: "", wantOK: true},
		{name: "controls only", in: "\x00\t\r\n \x7f", wantSafe: "", wantOK: true},
		{name: "tab in javascript", in: "java\tscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "newline in javascript", in: "java\n\rscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "nul in scheme", in: "ht\x00tp://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "vbscript", in: "VbScRiPt:msgbox(1)", wantSafe: "about:blank", wantOK: false},
		{name: "data html", in: "data:text/html,<script>alert(1)</script>", wantSafe: "about:blank", wantOK: false},
		{name: "mixed case https", in: "HTTPS://example.com/p", wantSafe: "HTTPS://example.com/p", wantOK: true},
		{name: "mailto", in: "mailto:a@b.example", wantSafe: "mailto:a@b.example", wantOK: true},
		{name: "tel", in: "tel:+15550100", wantSafe: "tel:+15550100", wantOK: true},
		{name: "relative with colon after slash", in: "docs/a:b", wantSafe: "docs/a:b", wantOK: true},
		{name: "overlong utf8 and separators", in: "/\xc0\xaf\u2028\u2029", wantSafe: "/\xc0\xaf\u2028\u2029", wantOK: true},
		{name: "huge relative url", in: huge, wantSafe: huge, wantOK: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := URL(tc.in)
			if got != tc.wantSafe || ok != tc.wantOK {
				t.Fatalf("URL(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.wantSafe, tc.wantOK)
			}
			// Idempotence: sanitizing the result again yields the same output and status
			// (note: "about:blank" intentionally returns ok=false on re-check).
			got2, ok2 := URL(got)
			if got2 != got || ok2 != ok {
				t.Fatalf("URL(URL(%q)) = (%q, %v), want (%q, %v)", tc.in, got2, ok2, got, ok)
			}
		})
	}
}

func TestWasmSrcsetAndAttrGuardsParity(t *testing.T) {
	srcCases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "data uri comma dropped cleanly", in: "data:image/svg+xml,<svg/onload=1> 1x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "data uri trailing comma", in: "data:text/html,hi, /safe.png 1x", want: "/safe.png 1x"},
		{name: "invalid descriptors dropped", in: "/a.png 0, /b.png 1.2.3x, /c.png w, /d.png 2x, /e.png 100w", want: "/d.png 2x, /e.png 100w"},
		{name: "javascript dropped", in: "javascript:alert(1) 1x, https://example.com/i.png 1.5x", want: "https://example.com/i.png 1.5x"},
	}
	for _, tc := range srcCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Srcset(tc.in); got != tc.want {
				t.Fatalf("Srcset(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	if !IsBlockedAttr("o\x00nclick") || !IsBlockedAttr("s\x7frcdoc") || !IsBlockedAttr("") {
		t.Fatal("IsBlockedAttr failed to block obfuscated/empty attr")
	}
	if IsBlockedAttr("href") || IsBlockedAttr("data-on") {
		t.Fatal("IsBlockedAttr falsely blocked safe attr")
	}
	if !IsURLAttr("h\tref") || !IsURLAttr("XLINK:HREF") || !IsURLAttr("formaction") {
		t.Fatal("IsURLAttr failed to detect URL attr")
	}
	if IsURLAttr("title") {
		t.Fatal("IsURLAttr falsely matched title")
	}
}

func TestWasmHTMLParityForbiddenNestedAndIdempotence(t *testing.T) {
	// Even if a caller explicitly allows forbidden tags or style, HTML must block them.
	permissive := Policy{
		AllowedTags: map[string]bool{
			"p": true, "script": true, "style": true, "iframe": true,
			"svg": true, "math": true, "template": true, "textarea": true, "title": true,
		},
		AllowedAttrs: map[string]bool{
			"style": true, "onclick": true, "srcdoc": true, "srcset": true, "href": true,
		},
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "forbidden tags overridden",
			raw:  `<script>evil()</script><style>body{}</style><svg><animate/></svg><math><mi>x</mi></math><p style="color:red" onclick="x()">ok</p>`,
			want: `<p>ok</p>`,
		},
		{
			name: "raw text closing tag prefix mismatch stays skipped",
			raw:  `<script>var x="</scriptx>";</SCRIPT ><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "unclosed comment stripped",
			raw:  `<p>before</p><!-- secret<script>alert(1)</script>`,
			want: `<p>before</p>`,
		},
		{
			name: "double encoded script stays escaped",
			raw:  `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`,
			want: `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`,
		},
		{
			name: "unsafe srcset fully removed",
			raw:  `<p srcset="javascript:alert(1) 1x">x</p>`,
			want: `<p>x</p>`,
		},
	}

	// Raw-text and RCDATA elements (HTML5 §13.2.5 script data, RAWTEXT, RCDATA)
	// end at their FIRST matching end tag and never nest. A browser therefore shows
	// "still hidden" as text and ignores the stray </tag>. The sanitizer must make
	// the same split, or the difference is a mutation-XSS vector.
	for _, tag := range []string{"script", "style", "iframe", "textarea", "title", "xmp", "noembed", "noframes"} {
		cases = append(cases, struct{ name, raw, want string }{
			name: "raw-text " + tag + " ends at first end tag",
			raw:  "<" + tag + "><" + tag + ">inner</" + tag + ">still hidden</" + tag + "><p>visible</p>",
			want: "still hidden<p>visible</p>",
		})
	}
	// Ordinary elements that nest: the sanitizer tracks depth and drops the body up
	// to the matching outer end tag, so the inner text is removed too.
	for _, tag := range []string{"object", "applet", "svg", "math", "template", "frameset"} {
		cases = append(cases, struct{ name, raw, want string }{
			name: "nesting " + tag + " drops body by depth",
			raw:  "<" + tag + "><" + tag + ">inner</" + tag + ">hidden</" + tag + "><p>visible</p>",
			want: "<p>visible</p>",
		})
	}
	// Void forbidden elements drop only the tag.
	for _, tag := range []string{"embed", "base", "meta", "frame"} {
		cases = append(cases, struct{ name, raw, want string }{
			name: "void " + tag + " drops only the tag",
			raw:  "<" + tag + "><p>visible</p>",
			want: "<p>visible</p>",
		})
	}
	// Over-removal (safe, not a leak): browsers with scripting enabled treat noscript
	// as RAWTEXT and would show "hidden"; the sanitizer drops it by depth. Encoded as
	// the current, safe contract.
	cases = append(cases, struct{ name, raw, want string }{
		name: "noscript nesting over-removes (safe)",
		raw:  "<noscript><noscript>inner</noscript>hidden</noscript><p>visible</p>",
		want: "<p>visible</p>",
	})
	// Over-removal (safe, not a leak): PLAINTEXT never closes, so a browser shows the
	// rest of the document as text; the sanitizer drops it all.
	cases = append(cases, struct{ name, raw, want string }{
		name: "plaintext drops the rest of input (safe)",
		raw:  "<plaintext><plaintext>x</plaintext>y<p>visible</p>",
		want: "",
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, permissive).String()
			if got != tc.want {
				t.Fatalf("HTML(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			// Every row's output is only <p> markup plus text: any other '<' is unescaped.
			if rest := strings.ReplaceAll(strings.ReplaceAll(got, "<p>", ""), "</p>", ""); strings.Contains(rest, "<") {
				t.Fatalf("HTML(%q) = %q contains an unescaped '<'", tc.raw, got)
			}
			// Idempotence check.
			got2 := HTML(got, permissive).String()
			if got2 != got {
				t.Fatalf("HTML not idempotent: first=%q second=%q", got, got2)
			}
		})
	}

	if got := TrustedHTML("<b>raw</b>").String(); got != "<b>raw</b>" {
		t.Fatalf("TrustedHTML.String() = %q, want %q", got, "<b>raw</b>")
	}
}
