package restaurant

import (
	"math"
	"strconv"
	"strings"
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

// colour reads a token in a mode: one of the library's, tuned by uiConfig, or
// one of the app's own.
func colour(t *testing.T, name, mode string) string {
	t.Helper()
	for _, row := range splitRows(domainTokens) {
		if row[0] == name {
			return row[map[string]int{"light": 1, "dark": 2, "contrast": 3}[mode]]
		}
	}
	v := uiConfig.ValueIn(name, mode)
	if !strings.HasPrefix(v, "#") {
		t.Fatalf("%s in %s is %q, want a hex colour", name, mode, v)
	}
	return v
}

// TestThemeContrastIsAA checks the colour pairs the interface actually uses.
func TestThemeContrastIsAA(t *testing.T) {
	text := []string{"--fw-fg", "--fw-fg-soft", "--fw-muted", "--fw-blue", "--fw-rose", "--fw-emerald", "--fw-amber",
		"--st-free", "--st-reserved", "--st-seated", "--st-ordering", "--st-waiting", "--st-eating", "--st-bill", "--st-paid", "--st-cleaning"}
	grounds := []string{"--fw-surface", "--surface-2", "--fw-bg"}
	for _, mode := range []string{"light", "dark", "contrast"} {
		for _, fg := range text {
			for _, bg := range grounds {
				if r := contrast(colour(t, fg, mode), colour(t, bg, mode)); r < 4.5 {
					t.Errorf("%s: %s on %s has contrast %.2f, want at least 4.5", mode, fg, bg, r)
				}
			}
		}
		if r := contrast(colour(t, "--fw-cyan-ink", mode), colour(t, "--fw-blue", mode)); r < 4.5 {
			t.Errorf("%s: accent text on accent has contrast %.2f, want at least 4.5", mode, r)
		}
		if r := contrast(colour(t, "--fw-border-strong", mode), colour(t, "--fw-surface", mode)); r < 3 {
			t.Errorf("%s: border-strong on surface has contrast %.2f, want at least 3 for UI boundaries", mode, r)
		}
		if r := contrast(colour(t, "--paper-ink", mode), colour(t, "--paper", mode)); r < 7 {
			t.Errorf("%s: paper-ink on paper has contrast %.2f, want at least 7", mode, r)
		}
	}
}
