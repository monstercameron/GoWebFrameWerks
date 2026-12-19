package css

import (
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

func TestWave2AllocValidatorsAndEscape(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	cases := []struct {
		name      string
		fn        func()
		maxAllocs float64
	}{
		{
			name: "ValidateVarName/valid",
			fn: func() {
				if err := ValidateVarName("--fw-primary-bg"); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "ValidateCSSValue/fast_simd",
			fn: func() {
				if err := ValidateCSSValue("1px solid #cbd5e1"); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "ValidateCSSValue/paren_rgb",
			fn: func() {
				if err := ValidateCSSValue("rgba(0, 0, 0, 0.5)"); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "ValidateCSSValue/calc_nested",
			fn: func() {
				if err := ValidateCSSValue("calc(100% - (1rem + 8px))"); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "EscapeCSS/clean",
			fn: func() {
				if got := EscapeCSS(".fw-123{color:red}"); got != ".fw-123{color:red}" {
					t.Fatalf("got %q", got)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "EscapeCSS/dirty",
			fn: func() {
				if got := EscapeCSS(".fw-123{content:'</style>'}"); got != `.fw-123{content:'<\/style>'}` {
					t.Fatalf("got %q", got)
				}
			},
			maxAllocs: 2,
		},
		{
			name: "RawDecl/valid",
			fn: func() {
				_ = RawDecl("color", "red")
			},
			maxAllocs: 1,
		},
		{
			name: "Token.Ref/no_fallback",
			fn: func() {
				tok := Token{name: "--fw-bg"}
				if got := tok.Ref(); got != "var(--fw-bg)" {
					t.Fatalf("got %q", got)
				}
			},
			maxAllocs: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(100, tc.fn)
			t.Logf("%-28s: %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("%s allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func TestWave2AllocStyleAndMerge(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	s1 := Style(Padding(Px(8)), Bg("#ffffff"))
	s2 := Style(Color("#111827"), Radius(Px(6)))
	s3 := Style(Hover(Bg("#f1f5f9")), Padding(Px(12)))
	wSheet := Style(Color("#ef4444"))
	wRaw := wSheet.StyleEntries()

	var lastCls string
	var lastEntries int

	cases := []struct {
		name      string
		fn        func()
		check     func(t *testing.T)
		maxAllocs float64
	}{
		{
			name: "Style/single_decl",
			fn: func() {
				s := Style(Padding(Px(8)))
				lastCls = s.ClassName()
			},
			check:     func(t *testing.T) { assertNonEmpty(t, lastCls) },
			maxAllocs: 12,
		},
		{
			name: "Style/card_6_rules",
			fn: func() {
				s := Style(
					DisplayFlex(),
					Padding(Px(16)),
					Gap(Px(8)),
					Bg("#ffffff"),
					Color("#0f172a"),
					Radius(Px(8)),
				)
				lastCls = s.ClassName()
			},
			check:     func(t *testing.T) { assertNonEmpty(t, lastCls) },
			maxAllocs: 24,
		},
		{
			name: "Style/with_variants",
			fn: func() {
				s := Style(
					Bg("#2563eb"),
					Color("#ffffff"),
					Hover(Bg("#1d4ed8")),
					Dark(Bg("#1e40af")),
					Media("(min-width: 768px)", Padding(Px(24))),
				)
				lastCls = s.ClassName()
			},
			check:     func(t *testing.T) { assertNonEmpty(t, lastCls) },
			maxAllocs: 52,
		},
		{
			name: "MergeSheets/1_sheet",
			fn: func() {
				cls, entries := MergeSheets(s1)
				lastCls, lastEntries = cls, len(entries)
			},
			check: func(t *testing.T) {
				assertNonEmpty(t, lastCls)
				if lastEntries != 1 {
					t.Fatalf("got %d entries, want 1", lastEntries)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "MergeSheets/2_sheets",
			fn: func() {
				cls, entries := MergeSheets(s1, s2)
				lastCls, lastEntries = cls, len(entries)
			},
			check: func(t *testing.T) {
				assertNonEmpty(t, lastCls)
				if lastEntries != 1 {
					t.Fatalf("got %d entries, want 1", lastEntries)
				}
			},
			maxAllocs: 18,
		},
		{
			name: "MergeSheets/3_sheets_variant",
			fn: func() {
				cls, entries := MergeSheets(s1, s2, s3)
				lastCls, lastEntries = cls, len(entries)
			},
			check: func(t *testing.T) {
				assertNonEmpty(t, lastCls)
				if lastEntries != 2 {
					t.Fatalf("got %d entries, want 2", lastEntries)
				}
			},
			maxAllocs: 28,
		},
		{
			name: "WithWhenSublayer/1_entry",
			fn: func() {
				entries := WithWhenSublayer(wRaw, 2)
				lastEntries = len(entries)
			},
			check: func(t *testing.T) {
				if lastEntries != 1 {
					t.Fatalf("got %d entries, want 1", lastEntries)
				}
			},
			maxAllocs: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(100, tc.fn)
			tc.check(t)
			t.Logf("%-28s: %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("%s allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func assertNonEmpty(t *testing.T, s string) {
	t.Helper()
	if s == "" {
		t.Fatal("got empty class name, want non-empty")
	}
}

func TestWave2AllocResponsiveSortScaling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	sizes := []int{4, 16, 32}
	for _, n := range sizes {
		rules := make([]Rule, n)
		for i := range n {
			// Reverse order to exercise sortResponsiveVariants insertion sort.
			px := (n - i) * 100
			rules[i] = Media("(min-width: "+strconv.Itoa(px)+"px)", Padding(Px(float64(i+1))))
		}
		var s Sheet
		allocs := testing.AllocsPerRun(20, func() {
			s = Style(rules...)
		})
		if len(s.StyleEntries()) != n {
			t.Fatalf("got %d entries, want %d", len(s.StyleEntries()), n)
		}
		t.Logf("Style responsive n=%2d: %.2f allocs/op (%.2f allocs/variant)", n, allocs, allocs/float64(n))
	}
}

func TestWave2StyleRepeatedDeterminism(t *testing.T) {
	first := Style(Padding(Px(8)), Color("#000000"))
	second := Style(Padding(Px(8)), Color("#000000"))
	if first.ClassName() != second.ClassName() {
		t.Fatalf("ClassName mismatch: got %q, want %q", second.ClassName(), first.ClassName())
	}
	a1 := testing.AllocsPerRun(100, func() {
		_ = Style(Padding(Px(8)), Color("#000000"))
	})
	t.Logf("Repeated identical css.Style: %.2f allocs/op (note: css.Style compiles fresh; tw.Class provides caching)", a1)
}

func BenchmarkWave2CSS(b *testing.B) {
	s1 := Style(Padding(Px(8)), Bg("#ffffff"))
	s2 := Style(Color("#111827"), Radius(Px(6)))
	s3 := Style(Hover(Bg("#f1f5f9")), Padding(Px(12)))

	b.Run("ValidateVarName", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = ValidateVarName("--fw-primary-bg")
		}
	})
	b.Run("ValidateCSSValue/fast", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = ValidateCSSValue("1px solid #cbd5e1")
		}
	})
	b.Run("ValidateCSSValue/paren", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = ValidateCSSValue("rgba(0, 0, 0, 0.5)")
		}
	})
	b.Run("EscapeCSS/clean", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = EscapeCSS(".fw-123{color:red}")
		}
	})
	b.Run("Style/single", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Style(Padding(Px(8)))
		}
	})
	b.Run("Style/card_6", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Style(
				DisplayFlex(),
				Padding(Px(16)),
				Gap(Px(8)),
				Bg("#ffffff"),
				Color("#0f172a"),
				Radius(Px(8)),
			)
		}
	})
	b.Run("Style/variants", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Style(
				Bg("#2563eb"),
				Color("#ffffff"),
				Hover(Bg("#1d4ed8")),
				Dark(Bg("#1e40af")),
				Media("(min-width: 768px)", Padding(Px(24))),
			)
		}
	})
	b.Run("MergeSheets/1", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = MergeSheets(s1)
		}
	})
	b.Run("MergeSheets/2", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = MergeSheets(s1, s2)
		}
	})
	b.Run("MergeSheets/3", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = MergeSheets(s1, s2, s3)
		}
	})
}
