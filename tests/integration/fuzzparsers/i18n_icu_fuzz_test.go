//go:build !js || !wasm

package fuzzparsers_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

func FuzzI18nICUMessages(f *testing.F) {
	type seed struct {
		tmpl   string
		locale string
		sel    string
		name   string
		count  int
	}
	seeds := []seed{
		{"", "en", "other", "Ada", 0},
		{"Plain ASCII text with no braces", "en", "other", "Ada", 1},
		{"Hello, {name}!", "en", "other", "Grace", 2},
		{"{{literal}} and {missing} and }}", "en", "other", "Ada", 3},
		{"{count, plural, =0{empty} one{# item} other{# items}}", "en", "other", "Ada", 0},
		{"{count, plural, =0{empty} one{# item} other{# items}}", "en", "other", "Ada", 1},
		{"{count, plural, =0{empty} one{# item} other{# items}}", "en", "other", "Ada", 1250},
		{"{count, plural, offset:1 =0{none} =1{{name}} one{{name} + #} other{{name} + #}}", "en", "other", "Ada", 2},
		{"{count, plural, offset:-2.5 =1.5{exact} one{#} other{#}}", "en", "other", "Ada", 4},
		{"{count, plural, offset:1e309 one{#} other{#}}", "en", "other", "Ada", 1},
		{"{count, plural, offset:NaN one{#} other{#}}", "en", "other", "Ada", 1},
		{"{count, plural, offset:Inf one{#} other{#}}", "en", "other", "Ada", 1},
		{"{count, plural, one{# товар} few{# товара} many{# товаров} other{# товара}}", "ru", "other", "Ada", 21},
		{"{count, plural, zero{لا} one{واحد} two{اثنان} few{#} many{#} other{#}}", "ar", "other", "Ada", 2},
		{"{sel, select, a{{count, plural, one{A #} other{A #'s}}} b{B '{not}' '' #} other{O}}", "en", "a", "Ada", 5},
		{"{sel, select, a{'{''}''#'} other{'#unclosed}}", "en", "a", "Ada", 1},
		{"{count, plural, one{{sel, select, x{he has #} other{they have #}}} other{# total}}", "en", "x", "Ada", 1},
		{"{outer, plural, one{# ({count, plural, one{# inner} other{# inners}})} other{# outers}}", "en", "x", "Ada", 1},
		{"{sel, select, }", "en", "a", "Ada", 1},
		{"{count, plural, offset:bad one{#}}", "en", "a", "Ada", 1},
		{"{, select, other{x}}", "en", "a", "Ada", 1},
		{"{a, unknown, x{y}}", "en", "a", "Ada", 1},
		{"{sel, select, a{unclosed", "en", "a", "Ada", 1},
		{strings.Repeat("{sel, select, other{", 40) + "leaf" + strings.Repeat("}}", 40), "en", "other", "Ada", 1},
		{strings.Repeat("{sel, select, a{", 32) + "unclosed", "en", "a", "Ada", 1},
		{"\xc0\xaf\xff\x00\u2028\u2029</script>{count, plural, other{#}}", "en", "a", "Ada", -42},
		{"{name}{name}{name}{count, plural, other{####}}", "en", "a", "X", 999999},
	}
	for _, s := range seeds {
		f.Add(s.tmpl, s.locale, s.sel, s.name, s.count)
	}

	f.Fuzz(func(t *testing.T, tmpl, locale, sel, name string, count int) {
		tmpl = clampString(tmpl, 1024)
		locale = clampString(locale, 64)
		sel = clampString(sel, 64)
		name = clampString(name, 64)
		if strings.TrimSpace(locale) == "" {
			locale = "en"
		}

		b := i18n.NewBundle("en")
		b.AddMessages(locale, map[string]string{"msg": tmpl})
		ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), locale), b)
		args := []i18n.Arg{
			i18n.Str("name", name),
			i18n.Str("sel", sel),
			i18n.Int("count", count),
			i18n.Int("outer", count),
		}

		got1 := i18n.T(ctx, "msg", args...)
		got2 := i18n.T(ctx, "msg", args...)

		// Property 1: deterministic output across repeated calls.
		if got1 != got2 {
			t.Fatalf("i18n.T non-deterministic: got %q, want %q for tmpl=%q", got1, got2, tmpl)
		}

		// Property 2: templates without brace syntax pass through unchanged.
		if !strings.ContainsAny(tmpl, "{}") && got1 != tmpl {
			t.Fatalf("plain template mutated: got %q, want %q", got1, tmpl)
		}

		// Property 3: linear output-size bound. Each byte of tmpl can expand to
		// at most a formatted number (~32 bytes for '#') or an arg value (len(name)/len(sel)/int).
		// Using len(name)+len(sel)+40 as a conservative per-placeholder bound ensures
		// no accidental exponential expansion.
		maxArgLen := max(len(name), len(sel), 32)
		maxOut := len(tmpl)*maxArgLen + 64
		if len(got1) > maxOut {
			t.Fatalf("output size bound exceeded: got %d bytes, want <= %d (tmpl=%d, maxArg=%d)",
				len(got1), maxOut, len(tmpl), maxArgLen)
		}

		// Property 4: Dir and Negotiate agree and always return "ltr" or "rtl".
		dir := i18n.Dir(locale)
		if dir != "ltr" && dir != "rtl" {
			t.Fatalf("Dir(%q) got %q, want ltr or rtl", locale, dir)
		}
		negLoc, negDir := i18n.Negotiate("/"+locale+"/page", locale, locale+";q=0.8", i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "ru", "ar", "fr"},
		})
		if negDir != i18n.Dir(negLoc) {
			t.Fatalf("Negotiate dir mismatch for %q: got %q, want %q", negLoc, negDir, i18n.Dir(negLoc))
		}
	})
}

func TestI18nICUScalingAndProperties(t *testing.T) {
	t.Run("escaped braces and arg non-reevaluation", func(t *testing.T) {
		cases := []struct {
			name string
			tmpl string
			args []i18n.Arg
			want string
		}{
			{
				name: "double braces outside plural",
				tmpl: "{{name}}={name}",
				args: []i18n.Arg{i18n.Str("name", "Ada")},
				want: "{name}=Ada",
			},
			{
				name: "arg value containing ICU syntax is not re-evaluated",
				tmpl: "hi {name}",
				args: []i18n.Arg{i18n.Str("name", "{count, plural, other{BOOM}}")},
				want: "hi {count, plural, other{BOOM}}",
			},
			{
				name: "unknown arg placeholder preserved verbatim",
				tmpl: "hi {unknown}",
				args: []i18n.Arg{i18n.Str("name", "Ada")},
				want: "hi {unknown}",
			},
			{
				name: "select with missing other omits output",
				tmpl: "pre:{sel, select, a{A} b{B}}:post",
				args: []i18n.Arg{i18n.Str("sel", "z")},
				want: "pre::post",
			},
			{
				name: "plural offset exact match uses raw count",
				tmpl: "{count, plural, offset:1 =1{solo} one{# other} other{# others}}",
				args: []i18n.Arg{i18n.Int("count", 1)},
				want: "solo",
			},
			{
				name: "plural offset adjusts pound value",
				tmpl: "{count, plural, offset:1 =1{solo} one{# other} other{# others}}",
				args: []i18n.Arg{i18n.Int("count", 2)},
				want: "1 other",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				b := i18n.NewBundle("en")
				b.AddMessages("en", map[string]string{"k": tc.tmpl})
				ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), b)
				if got := i18n.T(ctx, "k", tc.args...); got != tc.want {
					t.Errorf("i18n.T(%q) got %q, want %q", tc.tmpl, got, tc.want)
				}
			})
		}
	})

	t.Run("deep nesting terminates within size bound", func(t *testing.T) {
		for _, depth := range []int{10, 32, 64, 128} {
			tmpl := strings.Repeat("{sel, select, other{", depth) + "leaf" + strings.Repeat("}}", depth)
			b := i18n.NewBundle("en")
			b.AddMessages("en", map[string]string{"deep": tmpl})
			ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), b)
			got := i18n.T(ctx, "deep", i18n.Str("sel", "other"))
			if len(got) > len(tmpl) {
				t.Errorf("depth %d expanded output: got %d bytes, want <= %d", depth, len(got), len(tmpl))
			}
			if !strings.Contains(got, "leaf") {
				t.Errorf("depth %d lost leaf text: got %q", depth, got)
			}
		}
	})

	t.Run("plural and ordinal catalog helpers", func(t *testing.T) {
		b := i18n.NewBundle("en")
		b.AddPlurals("en", map[string]i18n.PluralForms{
			"files": {One: "{count} file", Other: "{count} files"},
		})
		b.AddOrdinals("en", map[string]i18n.PluralForms{
			"rank": {One: "{n}st", Two: "{n}nd", Few: "{n}rd", Other: "{n}th"},
		})
		b.AddSelects("en", map[string]map[string]string{
			"role": {"admin": "Administrator", "other": "Member"},
		})
		ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), b)

		if got, want := i18n.Plural(ctx, "files", 1), "1 file"; got != want {
			t.Errorf("Plural(1) got %q, want %q", got, want)
		}
		if got, want := i18n.Ordinal(ctx, "rank", 3), "3rd"; got != want {
			t.Errorf("Ordinal(3) got %q, want %q", got, want)
		}
		if got, want := i18n.Select(ctx, "role", "guest"), "Member"; got != want {
			t.Errorf("Select(guest) got %q, want %q", got, want)
		}
	})

	t.Run("allocation bound scales linearly with template length", func(t *testing.T) {
		makeTmpl := func(n int) string {
			return strings.Repeat("item {name} ", n)
		}
		b := i18n.NewBundle("en")
		b.AddMessages("en", map[string]string{
			"small": makeTmpl(10),
			"large": makeTmpl(100),
		})
		ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), b)
		args := []i18n.Arg{i18n.Str("name", "Ada")}

		allocsSmall := testing.AllocsPerRun(20, func() {
			_ = i18n.T(ctx, "small", args...)
		})
		allocsLarge := testing.AllocsPerRun(20, func() {
			_ = i18n.T(ctx, "large", args...)
		})
		// 10x larger template should not cause > 12x allocations (constant or linear).
		if !racedetect.Enabled && allocsSmall > 0 && allocsLarge > allocsSmall*12+20 {
			t.Errorf("super-linear alloc growth: small=%.1f large=%.1f", allocsSmall, allocsLarge)
		}
	})
}
