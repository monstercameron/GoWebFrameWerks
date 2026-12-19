//go:build !js || !wasm

package tw_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
)

func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"flex items-center justify-between p-4",
		"dark:md:hover:bg-blue-600/80 disabled:opacity-50",
		"aria-[sort=ascending]:font-bold aria-[haspopup]:cursor-pointer",
		"bg-gradient-to-r from-[#008080]/50 via-none to-pink-500",
		"bg-[var(--a_b,var(--c_d))] text-[length:var(--fs)]",
		"font-['My\\_Font',sans-serif]",
		"-translate-x-1/2 -rotate-45 -scale-x-50 -skew-y-3 -order-2 -z-10",
		"!p-4 hover:!bg-red-500 p-4!",
		"hover:bg-[url(javascript:alert(1))]",
		"bg-[red;color:blue]",
		"bg-[</style><script>alert(1)</script>]",
		"bg-[expression(alert(1))]",
		"bg-[red/*comment*/]",
		"bg-[a\\b]",
		"p-\x004",
		"bg-\u2028red",
		"bg-\u2029red",
		"bg-\xff\xfe\xc0\xaf",
		strings.Repeat("flex ", 128),
		"hover::flex",
		"aria-[a=b]:bg-[#fff] md:grid-cols-[200px_1fr]",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, input string) {
		rules, err := tw.Parse(input)
		bad := tw.ValidateClassList(input)
		if err != nil {
			if len(bad) == 0 {
				t.Fatalf("Parse(%q) failed (%v) but ValidateClassList returned empty", input, err)
			}
			return
		}
		if len(bad) != 0 {
			t.Fatalf("Parse(%q) succeeded but ValidateClassList returned %v", input, bad)
		}

		// Idempotence and XSS/escape invariants on compiled stylesheet entries.
		s1 := css.Style(rules...)
		rules2, err2 := tw.Parse(input)
		if err2 != nil {
			t.Fatalf("second Parse(%q) failed: %v", input, err2)
		}
		s2 := css.Style(rules2...)
		if s1.ClassName() != s2.ClassName() {
			t.Fatalf("Parse(%q) not idempotent: %q vs %q", input, s1.ClassName(), s2.ClassName())
		}
		for _, e := range s1.StyleEntries() {
			if strings.Contains(e.CSS, "</") {
				t.Fatalf("Parse(%q) emitted unescaped </: %q", input, e.CSS)
			}
		}
	})
}

func FuzzLookupColor(f *testing.F) {
	for _, s := range []string{"", "blue-600", "blue-600/80", "white/0", "black/100", "current/50", "transparent/25", "stone-500/40", "blue-600/101", "blue-600/abc", "x/y/z", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		col, ok := tw.LookupColor(name)
		if !ok {
			return
		}
		if col == "" {
			t.Fatalf("LookupColor(%q) returned empty color with ok=true", name)
		}
		if err := css.ValidateCSSValue(col); err != nil {
			t.Fatalf("LookupColor(%q) returned invalid CSS value %q: %v", name, col, err)
		}
	})
}
