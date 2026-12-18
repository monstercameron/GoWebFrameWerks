package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestTokensPaletteAndEmission(t *testing.T) {
	palette := css.NewTokens("win",
		css.VarDecl{Name: "navy", Value: "#000080"},
		css.VarDecl{Name: "face", Value: "#c0c0c0"},
		css.VarDecl{Name: "--win-border", Value: "#808080"},
		css.VarDecl{Name: "font", Value: `"MS Sans Serif", Tahoma, sans-serif`},
		css.VarDecl{Name: "shadow", Value: "inset 1px 1px #fff, inset -1px -1px #000"},
		css.VarDecl{Name: "gap", Value: "8px"},
		// Duplicate short name overrides previous value in place.
		css.VarDecl{Name: "face", Value: "#d4d0c8"},
	)

	decls := palette.Decls()
	if len(decls) != 6 {
		t.Fatalf("Decls len = %d, want 6", len(decls))
	}
	if decls[0].Name != "--win-navy" || decls[0].Value != "#000080" {
		t.Fatalf("decls[0] = %#v, want --win-navy:#000080", decls[0])
	}
	if decls[1].Name != "--win-face" || decls[1].Value != "#d4d0c8" {
		t.Fatalf("decls[1] = %#v, want --win-face:#d4d0c8", decls[1])
	}
	// Mutating returned Decls copy must not affect TokenSet.
	decls[0].Value = "mutated"
	if got := palette.Decls()[0].Value; got != "#000080" {
		t.Fatalf("Decls copy mutation leaked: got %q, want #000080", got)
	}

	globalCSS := css.RenderGlobalCSS([]css.GlobalRule{palette.Global()})
	wantSnippets := []string{
		"@layer fw-tokens{:root{",
		"--win-navy:#000080",
		"--win-face:#d4d0c8",
		"--win-border:#808080",
		`--win-font:"MS Sans Serif", Tahoma, sans-serif`,
		"--win-shadow:inset 1px 1px #fff, inset -1px -1px #000",
		"--win-gap:8px",
	}
	for _, snippet := range wantSnippets {
		if !strings.Contains(globalCSS, snippet) {
			t.Errorf("Global() CSS missing %q:\n%s", snippet, globalCSS)
		}
	}

	// Lookup by short name and full --prefix-name.
	navy := palette.Token("navy")
	if navy.Name() != "--win-navy" {
		t.Fatalf("navy.Name() = %q, want --win-navy", navy.Name())
	}
	if navy.Ref() != "var(--win-navy)" {
		t.Fatalf("navy.Ref() = %q, want var(--win-navy)", navy.Ref())
	}
	if same := palette.Token("--win-navy"); same.Ref() != navy.Ref() {
		t.Fatalf("Token(--win-navy) = %q, want %q", same.Ref(), navy.Ref())
	}

	// Fallback reference.
	navyFallback := navy.WithFallback("#000080")
	if navyFallback.Ref() != "var(--win-navy, #000080)" {
		t.Fatalf("WithFallback Ref() = %q, want var(--win-navy, #000080)", navyFallback.Ref())
	}

	// Rule helpers emit valid declarations inside css.Style.
	sheet := css.Style(
		palette.Token("navy").Color(),
		palette.Token("face").Bg(),
		palette.Token("border").BorderColor(),
		palette.Token("font").FontFamily(),
		palette.Token("shadow").Shadow(),
		css.Gap(palette.Token("gap").Length()),
	)
	entries := sheet.StyleEntries()
	if len(entries) != 1 {
		t.Fatalf("StyleEntries len = %d, want 1", len(entries))
	}
	ruleCSS := entries[0].CSS
	for _, want := range []string{
		"color:var(--win-navy)",
		"background-color:var(--win-face)",
		"border-color:var(--win-border)",
		"font-family:var(--win-font)",
		"box-shadow:var(--win-shadow)",
		"gap:var(--win-gap)",
	} {
		if !strings.Contains(ruleCSS, want) {
			t.Errorf("compiled style missing %q:\n%s", want, ruleCSS)
		}
	}
}

func TestTokensThemeOverrides(t *testing.T) {
	palette := css.NewTokens("--app-",
		css.VarDecl{Name: "bg", Value: "#ffffff"},
		css.VarDecl{Name: "fg", Value: "#111111"},
	)

	dark := palette.Theme("data-theme", "dark",
		css.VarDecl{Name: "bg", Value: "#0f172a"},
		css.VarDecl{Name: "--app-fg", Value: "#f8fafc"},
	)
	hc := palette.Theme("data-high-contrast", "",
		css.VarDecl{Name: "bg", Value: "#000000"},
	)

	got := css.RenderGlobalCSS([]css.GlobalRule{palette.Global(), dark, hc})
	for _, want := range []string{
		`@layer fw-tokens{:root{--app-bg:#ffffff;--app-fg:#111111}}`,
		`@layer fw-tokens{[data-theme="dark"]{--app-bg:#0f172a;--app-fg:#f8fafc}}`,
		`@layer fw-tokens{[data-high-contrast]{--app-bg:#000000}}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("theme CSS missing %q:\n%s", want, got)
		}
	}
}

func TestTokensRejectsCSSInjection(t *testing.T) {
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		css.NewTokens("win; } body{color:red}", css.VarDecl{Name: "a", Value: "#000"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		css.NewTokens("--", css.VarDecl{Name: "a", Value: "#000"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		css.NewTokens("win", css.VarDecl{Name: "bad;name", Value: "#000"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		css.NewTokens("win", css.VarDecl{Name: "", Value: "#000"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		css.NewTokens("win", css.VarDecl{Name: "bg", Value: "red; } body{display:none}"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		css.NewTokens("win", css.VarDecl{Name: "bg", Value: "url(https://evil.example/a.png)"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		css.NewTokens("win", css.VarDecl{Name: "bg", Value: "</style><script>alert(1)</script>"})
	})

	palette := css.NewTokens("win", css.VarDecl{Name: "navy", Value: "#000080"})

	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		_ = palette.Token("")
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		_ = palette.Token("navy;color:red")
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		_ = palette.Token("navy").WithFallback("#000; } body{display:none}")
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		_ = palette.Theme("data-theme] { }", "dark", css.VarDecl{Name: "navy", Value: "#000"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		_ = palette.Theme("data-theme", `dark"]{body:1}`, css.VarDecl{Name: "navy", Value: "#000"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		_ = palette.Theme("data-theme", "dark", css.VarDecl{Name: "navy", Value: "expression(alert(1))"})
	})
	assertPanicsCode(t, errcode.SecRawCSSEscape, func() {
		var zero css.Token
		_ = zero.Bg()
	})
}
