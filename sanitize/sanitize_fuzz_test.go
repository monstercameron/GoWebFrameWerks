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
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		out := HTML(raw, DefaultPolicy()).String()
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
		// No emitted tag may contain an on*, srcdoc, or style attribute.
		for i := 0; i < len(low); i++ {
			if low[i] != '<' || (i+1 < len(low) && low[i+1] == '/') {
				continue
			}
			end := findTagEnd(low, i+1)
			if end < 0 {
				break
			}
			tag := low[i : end+1]
			if strings.Contains(tag, " on") || strings.Contains(tag, " srcdoc") || strings.Contains(tag, " style") {
				t.Fatalf("HTML(%q) leaked blocked attr in tag %q", raw, tag)
			}
			i = end
		}
	})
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
