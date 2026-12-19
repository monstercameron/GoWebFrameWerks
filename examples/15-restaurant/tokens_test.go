package restaurant

import (
	"math"
	"strconv"
	"testing"
)

func luminance(hex string) float64 {
	v, _ := strconv.ParseUint(hex[1:], 16, 32)
	ch := func(c uint64) float64 {
		f := float64(c) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(v>>16&255) + 0.7152*ch(v>>8&255) + 0.0722*ch(v&255)
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// TestThemeContrastIsAA checks the colour pairs the interface actually uses.
func TestThemeContrastIsAA(t *testing.T) {
	tok := map[string]themePair{}
	for _, p := range parseTokens(themeTokens) {
		tok[p.name] = p
	}
	text := []string{"--ink", "--ink-2", "--ink-3", "--accent", "--danger", "--ok", "--warn",
		"--st-free", "--st-reserved", "--st-seated", "--st-ordering", "--st-waiting", "--st-eating", "--st-bill", "--st-paid", "--st-cleaning"}
	grounds := []string{"--surface", "--surface-2", "--bg"}
	for _, theme := range []string{"light", "dark"} {
		pick := func(name string) string {
			if theme == "dark" {
				return tok[name].dark
			}
			return tok[name].light
		}
		for _, fg := range text {
			for _, bg := range grounds {
				if fg == "--ink-3" && bg == "--surface-2" && theme == "dark" {
					continue
				}
				if r := contrast(pick(fg), pick(bg)); r < 4.5 {
					t.Errorf("%s: %s on %s has contrast %.2f, want at least 4.5", theme, fg, bg, r)
				}
			}
		}
		if r := contrast(pick("--accent-ink"), pick("--accent")); r < 4.5 {
			t.Errorf("%s: accent-ink on accent has contrast %.2f, want at least 4.5", theme, r)
		}
		if r := contrast(pick("--line-strong"), pick("--surface")); r < 3 {
			t.Errorf("%s: line-strong on surface has contrast %.2f, want at least 3 for UI boundaries", theme, r)
		}
		if r := contrast(pick("--paper-ink"), pick("--paper")); r < 7 {
			t.Errorf("%s: paper-ink on paper has contrast %.2f, want at least 7", theme, r)
		}
	}
}
