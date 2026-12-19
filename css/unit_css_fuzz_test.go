//go:build !js || !wasm

package css_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func FuzzValidateCSSValueAndEscapeCSS(f *testing.F) {
	seeds := []string{
		"",
		"0",
		"16px",
		"rgb(255 0 0 / 50%)",
		"linear-gradient(90deg, #000080, #1084d0)",
		"[main-start] 1fr [main-end]",
		"var(--gap_1, 8px)",
		"red; color: blue",
		"red { } blue",
		"</style><script>alert(1)</script>",
		"</STYLE>",
		"url(javascript:alert(1))",
		"URL(https://evil.test/x)",
		"image-set(url(x) 1x)",
		"expression(alert(1))",
		"red/*comment*/",
		`a\b`,
		"nul\x00byte",
		"\"a\nb\"",
		"'a\rb'",
		"\"a\fb\"",
		"([)]",
		"ok\u2028\u2029",
		"bad\xff\xfe\xc0\xaf",
		strings.Repeat("a", 65),
		strings.Repeat("a", 32) + ";",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, val string) {
		escaped := css.EscapeCSS(val)
		if strings.Contains(escaped, "</") {
			t.Fatalf("EscapeCSS(%q) still contains </: %q", val, escaped)
		}
		if got := css.EscapeCSS(escaped); got != escaped {
			t.Fatalf("EscapeCSS not idempotent: %q -> %q", escaped, got)
		}

		err := css.ValidateCSSValue(val)
		if err != nil {
			var fwErr *errcode.Error
			if !errors.As(err, &fwErr) || fwErr.Code != errcode.SecRawCSSEscape {
				t.Fatalf("ValidateCSSValue(%q): got %T (%v), want SecRawCSSEscape", val, err, err)
			}
			return
		}

		if val == "" {
			t.Fatalf("ValidateCSSValue accepted empty string")
		}
		lower := strings.ToLower(val)
		for _, forbidden := range []string{";", "{", "}", "\\", "\x00", "/*", "</style", "url(", "image-set(", "expression("} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("ValidateCSSValue(%q) accepted forbidden %q", val, forbidden)
			}
		}
	})
}

func FuzzValidateVarName(f *testing.F) {
	for _, s := range []string{"", "-", "--", "--a", "--foo_bar-1", "-foo", "--a b", "--a;b", "--\xff", "--\u2028"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		err := css.ValidateVarName(name)
		if err != nil {
			var fwErr *errcode.Error
			if !errors.As(err, &fwErr) || fwErr.Code != errcode.SecRawCSSEscape {
				t.Fatalf("ValidateVarName(%q): got %v, want SecRawCSSEscape", name, err)
			}
			return
		}
		if len(name) < 3 || !strings.HasPrefix(name, "--") {
			t.Fatalf("ValidateVarName(%q) accepted invalid prefix/length", name)
		}
		for i := 2; i < len(name); i++ {
			b := name[i]
			ok := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
			if !ok {
				t.Fatalf("ValidateVarName(%q) accepted byte %q at %d", name, b, i)
			}
		}
	})
}

func FuzzFontFaceAndImportLayered(f *testing.F) {
	f.Add("Inter", `url("/fonts/inter.woff2") format("woff2")`, "https://cdn.example.com/a.css")
	f.Add("F", `url("data:font/woff2;base64,AAA")`, "/local.css")
	f.Add("F</style>", `url("javascript:alert(1)")`, "javascript:alert(1)")
	f.Add("F", `local("Inter"), url("https://x.test/f.woff2")`, "./a.css")
	f.Add("F", "bad\x00src", "https://a.test/a.css\n")

	f.Fuzz(func(t *testing.T, family, src, importURL string) {
		checkGlobal := func(fn func() css.GlobalRule) {
			t.Helper()
			defer func() {
				r := recover()
				if r == nil {
					return
				}
				err, ok := r.(error)
				if !ok {
					t.Fatalf("non-error panic: %T %v", r, r)
				}
				var fwErr *errcode.Error
				if !errors.As(err, &fwErr) || fwErr.Code != errcode.SecRawCSSEscape {
					t.Fatalf("unexpected panic error: %v", err)
				}
			}()
			out := css.RenderGlobalCSS([]css.GlobalRule{fn()})
			if strings.Contains(out, "</") {
				t.Fatalf("rendered global CSS contained unescaped </: %q", out)
			}
		}

		checkGlobal(func() css.GlobalRule {
			return css.FontFace(css.FontFaceDef{Family: family, Src: src})
		})
		checkGlobal(func() css.GlobalRule {
			return css.ImportLayered(importURL, css.LayerReset)
		})
	})
}

func FuzzAttrSelMediaContainer(f *testing.F) {
	for _, s := range []string{
		"",
		`data-open="true"`,
		`[aria-selected="true"]`,
		`(min-width: 640px)`,
		`screen and (max-width: 1024px)`,
		`[a="1,2"]`,
		`[a="1"], [b="2"]`,
		"</style>",
		`a;b`,
		`a{b}`,
		"a\x00b",
		`a\b`,
		`"unclosed`,
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, expr string) {
		check := func(fn func() css.Rule) {
			t.Helper()
			defer func() {
				r := recover()
				if r == nil {
					return
				}
				err, ok := r.(error)
				if !ok {
					t.Fatalf("non-error panic: %T %v", r, r)
				}
				var fwErr *errcode.Error
				if !errors.As(err, &fwErr) || fwErr.Code != errcode.SecRawCSSEscape {
					t.Fatalf("unexpected panic error: %v", err)
				}
			}()
			s := css.Style(fn())
			for _, e := range s.StyleEntries() {
				if strings.Contains(e.CSS, "</") {
					t.Fatalf("rendered variant CSS contained unescaped </: %q", e.CSS)
				}
			}
		}

		check(func() css.Rule { return css.AttrSel(expr, css.DisplayBlock()) })
		check(func() css.Rule { return css.Media(expr, css.DisplayBlock()) })
		check(func() css.Rule { return css.Container(expr, css.DisplayBlock()) })
	})
}

func FuzzMergeSheetsExternalEntries(f *testing.F) {
	f.Add("fw-ext", "fw-base", ".fw-ext{color:red}")
	f.Add("fw-ext", "fw-base-state", "@media (min-width: 640px){.fw-ext:hover{color:blue}}")
	f.Add("fw-ext", "fw-disabled", `.fw-ext{content:"a;b{c}";opacity:0.5}`)
	f.Add("", "", "@media {.x{a:b}}")
	f.Add("cls", "fw-base", ".other{a:b;c:d}")
	f.Add("cls", "fw-base", "div{{bad}}")

	base := css.Style(css.DisplayFlex())
	f.Fuzz(func(t *testing.T, cls, layer, cssText string) {
		ext := view.StaticStyle{
			ClassName: cls,
			Entries:   []view.StyleRuleEntry{{Hash: "h1", Layer: layer, CSS: cssText}},
		}
		_, entries := css.MergeSheets(base, ext)
		for _, e := range entries {
			if strings.Contains(e.CSS, "</") {
				t.Fatalf("merged CSS contained unescaped </: %q", e.CSS)
			}
		}
	})
}
