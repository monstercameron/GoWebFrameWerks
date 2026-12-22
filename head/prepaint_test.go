package head

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func prePaintDirective(t *testing.T, attr string, opts ...PrePaintOption) view.HeadDirective {
	t.Helper()
	d, ok := PrePaint(attr, opts...).(view.HeadDirective)
	if !ok {
		t.Fatalf("PrePaint returned %T, want view.HeadDirective", PrePaint(attr, opts...))
	}
	return d
}

func TestPrePaintDropsUnsafeAttrsAndValues(t *testing.T) {
	cases := []struct {
		name string
		attr string
		opts []PrePaintOption
		want bool // whether the directive is kept
	}{
		{"data attr kept", "data-theme", []PrePaintOption{WithPrePaintValues("light", "dark")}, true},
		{"class kept", "class", []PrePaintOption{WithPrePaintValues("dark")}, true},
		{"color-scheme kept", "color-scheme", []PrePaintOption{WithPrePaintValues("light dark")}, true},
		{"style rejected", "style", []PrePaintOption{WithPrePaintValues("x")}, false},
		{"event attr rejected", "onclick", []PrePaintOption{WithPrePaintValues("x")}, false},
		{"bare data- rejected", "data-", []PrePaintOption{WithPrePaintValues("x")}, false},
		{"upper-case data attr rejected", "data-Theme", []PrePaintOption{WithPrePaintValues("x")}, false},
		{"no values rejected", "data-theme", nil, false},
		{"value with quote dropped, rest kept", "data-theme", []PrePaintOption{WithPrePaintValues(`"x`, "dark")}, true},
		{"only bad values rejected", "data-theme", []PrePaintOption{WithPrePaintValues(`a"b`, "</script>")}, false},
		{"space rejected for class", "class", []PrePaintOption{WithPrePaintValues("a b")}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := prePaintDirective(t, tc.attr, tc.opts...)
			if got := d.Kind == "prePaint"; got != tc.want {
				t.Fatalf("kept = %v, want %v (directive %+v)", got, tc.want, d)
			}
		})
	}
}

func TestPrePaintFallbackMustBeListed(t *testing.T) {
	c := NewCollector()
	c.Add(prePaintDirective(t, "data-theme",
		WithPrePaintValues("light", "dark"),
		WithPrePaintFallback("evil")))
	if html := c.RenderPrePaint("n"); !strings.Contains(html, `"f":""`) {
		t.Fatalf("unlisted fallback reached the script: %s", html)
	}
}

func TestRenderPrePaintScriptShape(t *testing.T) {
	c := NewCollector()
	c.Add(prePaintDirective(t, "data-theme",
		WithPrePaintStorage("theme"),
		WithPrePaintColorScheme("light", "dark"),
		WithPrePaintValues("light", "dark"),
		WithPrePaintFallback("light")))
	c.Add(prePaintDirective(t, "class",
		WithPrePaintCookie("mode"),
		WithPrePaintValues("dark", "light")))
	out := c.RenderPrePaint("abc_-XYZ")
	if strings.Count(out, "<script") != 1 || strings.Count(out, "</script>") != 1 {
		t.Fatalf("want exactly one script element, got %s", out)
	}
	if !strings.HasPrefix(out, `<script nonce="abc_-XYZ">`) {
		t.Fatalf("script is not nonced: %s", out[:min(len(out), 60)])
	}
	for _, want := range []string{`"a":"data-theme"`, `"s":"theme"`, `"p":true`, `"l":"light"`, `"d":"dark"`, `"f":"light"`, `"a":"class"`, `"c":"mode"`, `"p":false`} {
		if !strings.Contains(out, want) {
			t.Fatalf("script data missing %s: %s", want, out)
		}
	}
	if strings.Contains(out, "eval") || strings.Contains(out, "new Function") {
		t.Fatal("pre-paint script uses eval or new Function")
	}
}

func TestRenderPrePaintEscapesDataAndKeepsOneScript(t *testing.T) {
	c := NewCollector()
	c.Add(prePaintDirective(t, "data-theme",
		WithPrePaintStorage("</script><script>alert(1)</script>\u2028\"\\"),
		WithPrePaintValues("dark")))
	out := c.RenderPrePaint("n")
	if strings.Count(out, "</script>") != 1 {
		t.Fatalf("storage key broke out of the script: %s", out)
	}
	if strings.ContainsAny(out, "\u2028\u2029") || strings.Contains(out, "<\\/") {
		t.Fatalf("data not escaped: %q", out)
	}
	if !strings.Contains(out, `\u003c/script\u003e`) || !strings.Contains(out, `\"\\`) {
		t.Fatalf("storage key not JSON and script escaped: %s", out)
	}
}

func TestRenderPrePaintNoDirectiveNoScript(t *testing.T) {
	c := NewCollector()
	c.Add(view.HeadDirective{Kind: "title", Value: "x"})
	if got := c.RenderPrePaint("n"); got != "" {
		t.Fatalf("RenderPrePaint with no directive = %q, want empty", got)
	}
	var nilC *Collector
	if got := nilC.RenderPrePaint("n"); got != "" {
		t.Fatalf("nil collector = %q, want empty", got)
	}
}

func TestPrePaintDeepestWinsPerAttr(t *testing.T) {
	c := NewCollector()
	c.Add(prePaintDirective(t, "data-theme", WithPrePaintValues("light"), WithPrePaintFallback("light")))
	c.Add(prePaintDirective(t, "data-theme", WithPrePaintValues("dark"), WithPrePaintFallback("dark")))
	out := c.RenderPrePaint("n")
	if strings.Count(out, `"a":"data-theme"`) != 1 || !strings.Contains(out, `"f":"dark"`) {
		t.Fatalf("deeper directive did not replace the outer one: %s", out)
	}
}
