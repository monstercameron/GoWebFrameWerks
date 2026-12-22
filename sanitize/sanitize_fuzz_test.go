//go:build !js || !wasm

package sanitize

import (
	"strings"
	"testing"
)

func FuzzURL(f *testing.F) {
	seeds := []string{
		"",
		"https://example.com/a?b=1#c",
		"/relative/path",
		"./local",
		"#frag",
		"?q=1",
		"//evil.com",
		"javascript:alert(1)",
		"java\tscript:alert(1)",
		"java\nscript:alert(1)",
		"java\rscript:alert(1)",
		"\tJaVa\nScRiPt:alert(1)",
		"ht\x00tp://example.com",
		"vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
		"mailto:user@example.com",
		"tel:+1234567890",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		safe, ok := URL(raw)
		if !ok && safe != "about:blank" {
			t.Fatalf("URL(%q) returned ok=false with safe=%q, want about:blank", raw, safe)
		}
		if ok {
			low := strings.ToLower(stripASCIIControls(trimASCIIControlAndSpace(safe)))
			if strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "vbscript:") || strings.HasPrefix(low, "data:") {
				t.Fatalf("URL(%q) allowed dangerous scheme %q", raw, safe)
			}
		}
	})
}

func FuzzIsBlockedAttr(f *testing.F) {
	seeds := []string{
		"",
		"onclick",
		"ONLOAD",
		"  onpointerenter\t",
		"\x00onclick",
		"srcdoc",
		"SRCDOC",
		"href",
		"class",
		"data-on",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, attr string) {
		blocked := IsBlockedAttr(attr)
		norm := strings.ToLower(stripASCIIControls(strings.TrimSpace(attr)))
		if (norm == "" || norm == "srcdoc" || strings.HasPrefix(norm, "on")) && !blocked {
			t.Fatalf("IsBlockedAttr(%q) = false, want true", attr)
		}
	})
}

func FuzzHTML(f *testing.F) {
	seeds := []string{
		"",
		"<p>hello</p>",
		"<script>alert(1)</script>",
		"<svg onload=alert(1)>",
		`<a href="javascript:alert(1)">x</a>`,
		`<a href="javascript&colon;alert(1)">x</a>`,
		`<p/onclick=alert(1)>x</p>`,
		`<!-- comment --><p title="a>b">ok</p>`,
		`<iframe srcdoc="<script>alert(1)</script>"></iframe>`,
		`<p><b><i>unclosed`,
		`<img src="/a.png" srcset="ok.png 1x, javascript:alert(1) 2x">`,
		`<img src="/a.png" srcset="https://ok.com/a.png,data:image/svg+xml,<svg> 2x">`,
		`<img src="/a.png" srcset="https://ok.com/a.png,javascript:alert(1) 2x">`,
		`<svg><animate attributeName=href values=javascript:alert(1)></svg>`,
		`<base href="https://evil.example/"><meta http-equiv="refresh" content="0;url=javascript:alert(1)">`,
		`<p style="color:red;background:url(javascript:alert(1))">hi</p>`,
		`<A href="0000000000000000&co on0">`,
		`<a title='a style=1 srcdoc=2 on0=3' href="ok">x</a>`,
		`<h2 id="a&quot; onclick=&quot;x">h</h2><sup id="fnref:1"><a href="#fn:1" class="footnote-ref">1</a></sup>`,
		`<pre><code class="language-c++ evil onclick=x">x</code></pre><details open><summary>s</summary></details>`,
		`<picture><source srcset="javascript:x 1x, /a.webp 2x" type="image/webp"><img src="/a.jpg" loading="lazy"></picture>`,
		`<blockquote cite="javascript:alert(1)">q</blockquote><del datetime="x">d</del><figure><figcaption>c</figcaption></figure>`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		assertHTMLFuzzInvariants(t, raw, HTML(raw, DefaultPolicy()).String())
		assertProseFuzzInvariants(t, raw, HTML(raw, ProsePolicy()).String())
	})
}

// assertProseFuzzInvariants checks ProsePolicy output: the generic HTML
// invariants, id and class values inside their rules, and idempotence.
func assertProseFuzzInvariants(t *testing.T, raw, out string) {
	t.Helper()
	assertHTMLFuzzInvariants(t, raw, out)

	if again := HTML(out, ProsePolicy()).String(); again != out {
		t.Fatalf("ProsePolicy not idempotent:\n  raw:    %q\n  first:  %q\n  second: %q", raw, out, again)
	}
	for _, v := range attrValuesIn(out, ` id="`) {
		if !isValidID(v) {
			t.Fatalf("ProsePolicy(%q) emitted id %q outside the allowed charset in %q", raw, v, out)
		}
	}
	for _, v := range attrValuesIn(out, ` class="`) {
		if v == "" {
			t.Fatalf("ProsePolicy(%q) emitted an empty class in %q", raw, out)
		}
		if got := keepClassTokens(v, []string{"language-", "lang-", "footnote"}); got != v {
			t.Fatalf("ProsePolicy(%q) emitted class %q that its own rules reject, in %q", raw, v, out)
		}
	}
}

// attrValuesIn returns the values of every attribute introduced by marker
// (for example ` id="`). Output values are escaped, so the next quote ends
// the value.
func attrValuesIn(out, marker string) []string {
	var vals []string
	for rest := out; ; {
		i := strings.Index(rest, marker)
		if i < 0 {
			return vals
		}
		rest = rest[i+len(marker):]
		end := strings.IndexByte(rest, '"')
		if end < 0 {
			return vals
		}
		vals = append(vals, rest[:end])
		rest = rest[end+1:]
	}
}

// assertHTMLFuzzInvariants checks the policy-independent guarantees of an HTML
// sanitizer output: no dangerous tags, no unsafe URL schemes, and no on*,
// srcdoc or style attributes.
func assertHTMLFuzzInvariants(t *testing.T, raw, out string) {
	t.Helper()
	low := strings.ToLower(out)

	// No disallowed dangerous tags may survive in output.
	for _, badTag := range []string{
		"<script", "<iframe", "<svg", "<style", "<object", "<embed",
		"<applet", "<base", "<meta", "<frame", "<frameset", "<math",
		"<template", "<textarea", "<title", "<noscript",
	} {
		if strings.Contains(low, badTag) {
			t.Fatalf("HTML(%q) leaked %s in %q", raw, badTag, out)
		}
	}
	// No sanitized URL attribute may retain javascript: or vbscript:.
	for _, badAttrURL := range []string{`href="javascript:`, `src="javascript:`, `href="vbscript:`, `src="vbscript:`, `srcset="javascript:`} {
		if strings.Contains(low, badAttrURL) {
			t.Fatalf("HTML(%q) leaked %s in %q", raw, badAttrURL, out)
		}
	}
	// No emitted tag may contain an on*, srcdoc, or style attribute name
	// (ignoring quoted attribute values such as href="... on0").
	for i := 0; i < len(low); i++ {
		if low[i] != '<' || (i+1 < len(low) && low[i+1] == '/') {
			continue
		}
		end := findTagEnd(low, i+1)
		if end < 0 {
			break
		}
		tag := low[i : end+1]
		for _, attrName := range extractTagAttrNames(tag) {
			if strings.HasPrefix(attrName, "on") || attrName == "srcdoc" || attrName == "style" {
				t.Fatalf("HTML(%q) leaked blocked attr %q in tag %q", raw, attrName, tag)
			}
		}
		i = end
	}
}

// extractTagAttrNames parses attribute names from an HTML start tag (e.g.
// `<a href="x on0" title='style=1'>`) while skipping quoted and unquoted
// attribute values so text inside values cannot trigger false positives.
func extractTagAttrNames(tag string) []string {
	if len(tag) < 2 || tag[0] != '<' {
		return nil
	}
	inner := tag[1:]
	if len(inner) > 0 && inner[len(inner)-1] == '>' {
		inner = inner[:len(inner)-1]
	}
	n := len(inner)
	i := 0
	for i < n && isSpace(inner[i]) {
		i++
	}
	// Skip tag name.
	for i < n && !isSpace(inner[i]) && inner[i] != '/' {
		i++
	}

	var attrs []string
	for i < n {
		for i < n && (isSpace(inner[i]) || inner[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && !isSpace(inner[i]) && inner[i] != '=' && inner[i] != '/' {
			i++
		}
		name := strings.ToLower(stripASCIIControls(inner[nameStart:i]))
		if name != "" {
			attrs = append(attrs, name)
		}
		for i < n && isSpace(inner[i]) {
			i++
		}
		if i < n && inner[i] == '=' {
			i++
			for i < n && isSpace(inner[i]) {
				i++
			}
			if i < n && (inner[i] == '"' || inner[i] == '\'') {
				q := inner[i]
				i++
				for i < n && inner[i] != q {
					i++
				}
				if i < n {
					i++
				}
			} else {
				for i < n && !isSpace(inner[i]) {
					i++
				}
			}
		}
	}
	return attrs
}

func TestFuzzHTMLAttrScanner(t *testing.T) {
	// Regression for CI FuzzHTML false positive: " on0" inside quoted href value.
	raw := `<A href="0000000000000000&co on0">`
	out := HTML(raw, DefaultPolicy()).String()
	end := findTagEnd(out, 1)
	if end < 0 {
		t.Fatalf("expected sanitized <a> tag in %q", out)
	}
	attrs := extractTagAttrNames(strings.ToLower(out[:end+1]))
	if len(attrs) != 1 || attrs[0] != "href" {
		t.Fatalf("extractTagAttrNames(%q) = %v, want [href]", out[:end+1], attrs)
	}

	// Single- and double-quoted values containing blocked-looking words must not trigger.
	safeTag := `<a href="https://example.com/?a=1 on0=2" title='foo style=1 srcdoc=2'>`
	gotSafe := extractTagAttrNames(safeTag)
	if len(gotSafe) != 2 || gotSafe[0] != "href" || gotSafe[1] != "title" {
		t.Fatalf("extractTagAttrNames(%q) = %v, want [href title]", safeTag, gotSafe)
	}

	// Real unquoted or quoted blocked attributes MUST still be detected.
	for _, tc := range []struct {
		tag  string
		want string
	}{
		{`<a href="ok" onclick=alert(1)>`, "onclick"},
		{`<a/onmouseover="alert(1)">`, "onmouseover"},
		{`<a href="ok" srcdoc="x">`, "srcdoc"},
		{`<a href="ok" style="color:red">`, "style"},
		{`<a on0>`, "on0"},
	} {
		found := false
		for _, a := range extractTagAttrNames(strings.ToLower(tc.tag)) {
			if a == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("extractTagAttrNames(%q) missed blocked attr %q", tc.tag, tc.want)
		}
	}
}

func FuzzSrcset(f *testing.F) {
	seeds := []string{
		"",
		"ok.png 1x, javascript:alert(1) 2x",
		"https://ok.com/a.png,data:image/svg+xml,<svg> 2x",
		"https://ok.com/a.png,javascript:alert(1) 2x",
		"https://ok.com/a.png,javascript:alert(1),https://ok.com/b.png 2x",
		"data:text/html,<script>alert(1)</script> 1x, ok.png 2x",
		"data:image/png;base64,iVBORw0KGgo=, ok.png 2x",
		"java\tscript:alert(1) 1x, ok.png 2x",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		out := Srcset(raw)
		if out == "" {
			return
		}
		for _, cand := range strings.Split(out, ", ") {
			candURL := cand
			if sp := strings.IndexByte(cand, ' '); sp >= 0 {
				candURL = cand[:sp]
			}
			if strings.ContainsRune(candURL, ',') {
				t.Fatalf("Srcset(%q) emitted candidate URL with literal comma: %q", raw, candURL)
			}
			safe, ok := URL(candURL)
			if !ok || safe == "" || safe == "about:blank" {
				t.Fatalf("Srcset(%q) emitted unsafe candidate URL %q", raw, candURL)
			}
			low := strings.ToLower(stripASCIIControls(candURL))
			if strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "vbscript:") || strings.HasPrefix(low, "data:") {
				t.Fatalf("Srcset(%q) leaked dangerous scheme in candidate %q", raw, cand)
			}
		}
	})
}
