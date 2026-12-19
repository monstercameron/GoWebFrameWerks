//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func stripASCIICtrlAndSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func recoverCodedPanic(fn func()) (code errcode.Code, panicked bool) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		panicked = true
		if err, ok := r.(error); ok {
			if c, ok := errcode.CodeOf(err); ok {
				code = c
				return
			}
		}
		// Leave code empty so callers fail on unexpected uncoded panic.
	}()
	fn()
	return "", false
}

func FuzzUnitAttrAndSSR(f *testing.F) {
	seeds := []struct {
		name string
		val  string
	}{
		{"href", "https://example.com/a?b=1&c=2"},
		{"href", "javascript:alert(1)"},
		{"href", "  \x01java\t\r\nscript:alert(1)"},
		{"src", "data:text/html,<script>alert(1)</script>"},
		{"srcset", "a.png 1x, javascript:alert(1) 2x, data:text/html,x 3x"},
		{"values", "0; vbscript:msgbox(1); 10"},
		{"xlink:href", "JAVASCRIPT:void(0)"},
		{"onclick", "alert(1)"},
		{"\x00on\x01load", "alert(1)"},
		{"style", "background:url(javascript:alert(1))"},
		{"srcdoc", "<script>alert(1)</script>"},
		{"data-note", `"</script><script>alert(1)</script>\u2028\u2029` + "\xff\xfe"},
		{"aria-label", `x" onclick="y`},
		{"", "empty"},
		{"1bad", "digit-start"},
		{"title", strings.Repeat("<>&\"'", 32)},
	}
	for _, s := range seeds {
		f.Add(s.name, s.val)
	}

	f.Fuzz(func(t *testing.T, name, val string) {
		// Property 1: h.T never panics and never emits raw '<' or '>' in SSR output.
		textOut := app.RenderNodeSSR(context.Background(), h.T(val), nil, nil, nil)
		if strings.ContainsAny(textOut, "<>") {
			t.Fatalf("h.T(%q) emitted unescaped angle bracket: %q", val, textOut)
		}

		// Property 2: h.Href never emits javascript:/vbscript:/data: scheme prefix.
		hrefOut := app.RenderNodeSSR(context.Background(), h.A(h.Href(val)), nil, nil, nil)
		const prefix = `<a href="`
		const suffix = `"></a>`
		if !strings.HasPrefix(hrefOut, prefix) || !strings.HasSuffix(hrefOut, suffix) {
			t.Fatalf("unexpected Href SSR wrapper for %q: %q", val, hrefOut)
		}
		normHref := stripASCIICtrlAndSpace(hrefOut[len(prefix) : len(hrefOut)-len(suffix)])
		for _, bad := range []string{"javascript:", "vbscript:", "data:"} {
			if strings.HasPrefix(normHref, bad) {
				t.Fatalf("h.Href(%q) leaked dangerous scheme %q in %q", val, bad, hrefOut)
			}
		}

		// Property 3: h.Attr either panics with canonical FW-SEC-UNSAFE-ATTR or emits safe attribute.
		var item h.Item
		code, panicked := recoverCodedPanic(func() {
			item = h.Attr(name, val)
		})
		if panicked {
			if code != errcode.SecUnsafeAttr {
				t.Fatalf("h.Attr(%q, %q) panicked with %q, want %q", name, val, code, errcode.SecUnsafeAttr)
			}
		} else if item != nil {
			out := app.RenderNodeSSR(context.Background(), h.Div(item), nil, nil, nil)
			if strings.HasPrefix(out, "<div ") {
				rest := out[len("<div "):]
				if eq := strings.IndexByte(rest, '='); eq > 0 {
					emittedName := strings.ToLower(rest[:eq])
					if strings.HasPrefix(emittedName, "on") || emittedName == "srcdoc" || emittedName == "style" {
						t.Fatalf("h.Attr(%q, %q) emitted blocked attr %q: %q", name, val, emittedName, out)
					}
				}
			}
		}

		// Property 4: h.RawHTML(sanitize.HTML(val, sanitize.DefaultPolicy())) is idempotent and never contains <script.
		pol := sanitize.DefaultPolicy()
		safe1 := sanitize.HTML(val, pol)
		safe2 := sanitize.HTML(safe1.String(), pol)
		if safe1.String() != safe2.String() {
			t.Fatalf("sanitize.HTML not idempotent for %q:\n1=%q\n2=%q", val, safe1.String(), safe2.String())
		}
		rawOut := app.RenderNodeSSR(context.Background(), h.RawHTML(safe1), nil, nil, nil)
		if strings.Contains(strings.ToLower(rawOut), "<script") {
			t.Fatalf("RawHTML(sanitize.HTML(%q)) leaked <script: %q", val, rawOut)
		}
	})
}

func FuzzUnitElemTag(f *testing.F) {
	for _, seed := range []string{
		"div", "custom-card", "x", "My-El-1",
		"script", "SCRIPT", "style", "iframe", "object", "embed", "base", "meta", "applet", "frame", "frameset",
		"div onclick=alert(1)", "div><script>", "", "1div", "-div", "\x00script", "div\n",
	} {
		f.Add(seed)
	}

	blocked := map[string]bool{
		"script": true, "style": true, "iframe": true, "object": true,
		"embed": true, "base": true, "meta": true, "applet": true,
		"frame": true, "frameset": true,
	}

	f.Fuzz(func(t *testing.T, tag string) {
		var node h.Node
		code, panicked := recoverCodedPanic(func() {
			node = h.Elem(tag, h.T("x"))
		})
		if panicked {
			if code != errcode.SecUnsafeAttr {
				t.Fatalf("h.Elem(%q) panicked with %q, want %q", tag, code, errcode.SecUnsafeAttr)
			}
			return
		}
		if _, isNone := node.(view.NoneNode); isNone && isProdBuild() {
			// Production builds drop invalid/blocked tags to None().
			return
		}
		el, ok := node.(*view.ElementNode)
		if !ok {
			t.Fatalf("h.Elem(%q) returned %T, want *view.ElementNode or view.NoneNode", tag, node)
		}
		if blocked[strings.ToLower(el.Tag)] {
			t.Fatalf("h.Elem(%q) allowed blocked tag %q", tag, el.Tag)
		}
		if len(el.Tag) == 0 {
			t.Fatalf("h.Elem(%q) produced empty tag", tag)
		}
		c0 := el.Tag[0]
		if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
			t.Fatalf("h.Elem(%q) produced invalid start char %q", tag, c0)
		}
		for i := 1; i < len(el.Tag); i++ {
			c := el.Tag[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
				t.Fatalf("h.Elem(%q) produced invalid tag byte %q at %d", tag, c, i)
			}
		}
	})
}

func FuzzUnitShortcutCombo(f *testing.F) {
	for _, seed := range []string{
		"", "   ", "+", "++", "Ctrl++", "Mod+S", "Ctrl+Shift+K", "Alt+Return",
		"Option+Opt+Command+Control+Spacebar", "Shift+?", "€", "\xff", "Ctrl+ +S",
		"Bogus+X", "Meta+/", "Mod+Plus", "Esc", "Ctrl+Alt+Meta",
	} {
		f.Add(seed)
	}

	noop := func(h.Event) {}
	f.Fuzz(func(t *testing.T, combo string) {
		a := h.Shortcut(combo, noop)
		b := h.Shortcut(combo, noop)
		if (a == nil) != (b == nil) {
			t.Fatalf("h.Shortcut(%q) non-deterministic: a=%T b=%T", combo, a, b)
		}
		if gh, ok := a.(view.GlobalEventHandler); ok {
			// Invoking with zero EventData must never panic.
			gh.Handler.Fn(view.EventData{})
		}
	})
}
