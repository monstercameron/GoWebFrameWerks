//go:build !js || !wasm

package sanitize

import (
	"strings"
	"testing"
)

func FuzzUnitSecurityURLInvariants(f *testing.F) {
	seeds := []string{
		"",
		"http://example.com",
		"https://example.com/path?q=1#h",
		"mailto:a@b.example",
		"tel:+15551234567",
		"//evil.example/path",
		"/\\evil.example",
		"javascript:alert(1)",
		"java\x00script:alert(1)",
		"java\vscript:alert(1)",
		"%6aavascript:alert(1)",
		"&#106;avascript:alert(1)",
		"data:image/svg+xml,<svg onload=alert(1)>",
		"data:text/html;base64,PHNjcmlwdD4=",
		"vbscript:msgbox(1)",
		"blob:https://example.com/id",
		"\u00a0javascript:alert(1)",
		"\u2028https://example.com",
		"\xff\xfe:alert(1)",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		safe, ok := URL(raw)
		if !ok {
			if safe != "about:blank" {
				t.Errorf("URL(%q) rejected with safe=%q, want %q", raw, safe, "about:blank")
			}
			return
		}
		// Property: idempotence on accepted URLs.
		safe2, ok2 := URL(safe)
		if !ok2 || safe2 != safe {
			t.Errorf("URL not idempotent: URL(%q)=(%q,%v), URL(%q)=(%q,%v)", raw, safe, ok, safe, safe2, ok2)
		}
		// Property: accepted URL never starts with dangerous scheme even after stripping controls/tabs/newlines.
		norm := strings.ToLower(stripASCIIControls(stripURLTabsAndNewlines(trimASCIIControlAndSpace(safe))))
		for _, bad := range []string{"javascript:", "vbscript:", "data:", "file:", "blob:"} {
			if strings.HasPrefix(norm, bad) {
				t.Errorf("URL(%q) accepted dangerous scheme %q in %q", raw, bad, safe)
			}
		}
	})
}

func FuzzUnitSecurityHTMLHostilePolicy(f *testing.F) {
	seeds := []string{
		"",
		`<svg><math><style><noscript><template></template></noscript></style></math></svg><p>ok</p>`,
		`<script>alert(1)</script><p>ok</p>`,
		`<style><!--</style><img src=x onerror=alert(1)>`,
		`<noscript><p title="</noscript><img src=x onerror=alert(1)>"></noscript>`,
		`<a href="java&#x09;script:alert(1)" xlink:href="vbscript:x">click</a>`,
		`<form action="javascript:alert(1)"><button formaction="data:text/html,hi">go</button></form>`,
		`<video poster="javascript:alert(1)"></video><blockquote cite="javascript:alert(1)">q</blockquote>`,
		`<p on` + "\x00" + `click=alert(1) sr` + "\x01" + `cdoc="x" st` + "\x7f" + `yle="color:red">hi</p>`,
		"<p>a\u2028b\u2029c\xff\xfe</p>",
		`<a hr` + "\x00" + `ef="javascript:alert(1)">x</a>`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	hostilePolicy := Policy{
		AllowedTags: map[string]bool{
			"p": true, "a": true, "img": true, "form": true, "button": true, "video": true, "blockquote": true,
			"script": true, "style": true, "svg": true, "math": true, "noscript": true, "template": true,
			"iframe": true, "object": true, "embed": true, "textarea": true, "title": true,
		},
		AllowedAttrs: map[string]bool{
			"href": true, "xlink:href": true, "src": true, "srcset": true,
			"action": true, "formaction": true, "poster": true, "cite": true,
			"onclick": true, "onerror": true, "onload": true, "srcdoc": true, "style": true,
		},
	}

	f.Fuzz(func(t *testing.T, raw string) {
		pass1 := HTML(raw, hostilePolicy).String()
		pass2 := HTML(pass1, hostilePolicy).String()
		if pass2 != pass1 {
			t.Errorf("HTML(hostilePolicy) not idempotent:\n  raw=%q\n  pass1=%q\n  pass2=%q", raw, pass1, pass2)
		}
		assertSanitizedHTMLInvariants(t, "FuzzUnitSecurityHTMLHostilePolicy", raw, pass1, false)
	})
}

func FuzzUnitSecuritySrcsetIdempotent(f *testing.F) {
	seeds := []string{
		"",
		"/a.png 1x, /b.png 2x",
		"/a.png 100w, /b.png 200h, /c.png 1.5x",
		"javascript:alert(1) 1x, /ok.png 2x",
		"data:text/html,<script>1</script> 1x, /ok.png 2x",
		"/a.png 1x (bad, comma), /ok.png 2x",
		"da\x00ta:image/svg+xml,<svg> 1x, /ok.png 2x",
		", , /a.png 1x, ,",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		pass1 := Srcset(raw)
		pass2 := Srcset(pass1)
		if pass2 != pass1 {
			t.Errorf("Srcset not idempotent: raw=%q pass1=%q pass2=%q", raw, pass1, pass2)
		}
	})
}
