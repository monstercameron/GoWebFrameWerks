package h_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestDefineFontCSSRuleStackAndPreload(t *testing.T) {
	f := h.DefineFont(
		"Inter",
		"/fonts/inter-var.woff2",
		h.FontWeight("100 900"),
		h.FontStyle("normal"),
		h.FontDisplay("optional"),
		h.FontSizeAdjust("105%"),
		h.FontUnicodeRange("U+0000-00FF"),
		h.FontFallback("Helvetica Neue", "Arial", "sans-serif"),
	)

	if f.Family != "Inter" || f.Src != "/fonts/inter-var.woff2" || f.Format != "woff2" {
		t.Fatalf("unexpected FontSpec: %+v", f)
	}
	if f.Display != "optional" {
		t.Fatalf("Display = %q, want optional", f.Display)
	}

	css := f.CSSRule()
	wants := []string{
		"@font-face {",
		"font-family: 'Inter';",
		"src: url('/fonts/inter-var.woff2') format('woff2');",
		"font-display: optional;",
		"font-weight: 100 900;",
		"font-style: normal;",
		"size-adjust: 105%;",
		"unicode-range: U+0000-00FF;",
	}
	for _, w := range wants {
		if !strings.Contains(css, w) {
			t.Errorf("CSSRule() missing %q\ngot:\n%s", w, css)
		}
	}

	if got, want := f.Stack(), "'Inter', Helvetica Neue, Arial, sans-serif"; got != want {
		t.Fatalf("Stack() = %q, want %q", got, want)
	}

	linkNode := f.PreloadLink()
	el, ok := linkNode.(*view.ElementNode)
	if !ok || el.Tag != "link" {
		t.Fatalf("expected <link> node, got %T", linkNode)
	}
	attrs := elemAttrs(el)
	if attrs["rel"] != "preload" || attrs["as"] != "font" || attrs["type"] != "font/woff2" || attrs["href"] != "/fonts/inter-var.woff2" || attrs["crossorigin"] != "anonymous" {
		t.Fatalf("unexpected preload link attrs: %+v", attrs)
	}
}

func TestDefineFontDefaults(t *testing.T) {
	f := h.DefineFont("Geist", "/fonts/geist.woff")
	if f.Display != "swap" {
		t.Fatalf("default Display = %q, want swap", f.Display)
	}
	if f.Format != "woff" {
		t.Fatalf("detected Format = %q, want woff", f.Format)
	}
	if got, want := f.Stack(), "'Geist', system-ui, sans-serif"; got != want {
		t.Fatalf("default Stack() = %q, want %q", got, want)
	}
	el := f.PreloadLink().(*view.ElementNode)
	if got := elemAttrs(el)["type"]; got != "font/woff" {
		t.Fatalf("preload type = %q, want font/woff", got)
	}
}

func TestDefineFontRejectsInjectionAndUnsafeURLs(t *testing.T) {
	injected := h.DefineFont(
		"Inter; } body { display: none; }",
		"/fonts/inter.woff2",
		h.FontDisplay("swap; background: url(evil)"),
		h.FontWeight(`"400"`),
		h.FontStyle("italic\n}"),
		h.FontSizeAdjust("100%; color:red"),
		h.FontUnicodeRange("U+0000{bad}"),
		h.FontFallback("Arial; }", "Georgia"),
	)
	if injected.Family != "" {
		t.Fatalf("expected injected family to be rejected, got %q", injected.Family)
	}
	if injected.Display != "swap" {
		t.Fatalf("expected injected display to fall back to swap, got %q", injected.Display)
	}
	if injected.Weight != "" || injected.Style != "" || injected.SizeAdjust != "" || injected.UnicodeRange != "" {
		t.Fatalf("expected injected descriptors to be rejected: %+v", injected)
	}
	if injected.CSSRule() != "" {
		t.Fatalf("expected empty CSSRule for rejected family, got %q", injected.CSSRule())
	}
	if got := injected.Stack(); got != "Georgia" {
		t.Fatalf("Stack() = %q, want Georgia (only valid fallback)", got)
	}

	unsafeSrc := h.DefineFont("SafeFont", "javascript:alert(1)")
	if unsafeSrc.Src != "" {
		t.Fatalf("expected unsafe src rejected, got %q", unsafeSrc.Src)
	}
	if unsafeSrc.CSSRule() != "" {
		t.Fatalf("expected empty CSSRule for unsafe src, got %q", unsafeSrc.CSSRule())
	}
	if _, isNone := unsafeSrc.PreloadLink().(view.NoneNode); !isNone {
		t.Fatalf("expected None() preload link for unsafe src, got %T", unsafeSrc.PreloadLink())
	}
}
