package i18n_test

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

func newTestBundle() *i18n.Bundle {
	b := i18n.NewBundle("en")

	b.AddCatalog("en", i18n.Catalog{
		Messages: map[string]string{
			"greeting":   "Hello, {name}!",
			"escaped":    "Use {{name}} for {name} and }}",
			"only_en":    "English fallback {v}",
			"multi_args": "{a} + {b} = {c} ({rate})",
		},
		Plurals: map[string]i18n.PluralForms{
			"items": {
				One:   "{count} item",
				Other: "{count} items",
			},
			"en_only_plural": {
				One:   "1 apple",
				Other: "{count} apples",
			},
		},
	})

	b.AddMessages("es", map[string]string{
		"greeting": "Hola, {name}!",
	})
	b.AddMessages("es-MX", map[string]string{
		"greeting": "¡Qué onda, {name}!",
	})
	b.AddPlurals("es", map[string]i18n.PluralForms{
		"items": {
			One:   "{count} artículo",
			Other: "{count} artículos",
		},
	})

	b.AddCatalog("ru", i18n.Catalog{
		Messages: map[string]string{
			"greeting": "Привет, {name}!",
		},
		Plurals: map[string]i18n.PluralForms{
			"items": {
				One:   "{count} товар",
				Few:   "{count} товара",
				Many:  "{count} товаров",
				Other: "{count} товара",
			},
		},
	})

	b.AddCatalog("ar", i18n.Catalog{
		Messages: map[string]string{
			"greeting": "مرحبا {name}",
		},
		Plurals: map[string]i18n.PluralForms{
			"items": {
				Zero:  "لا عناصر ({count})",
				One:   "عنصر واحد ({count})",
				Two:   "عنصران ({count})",
				Few:   "{count} عناصر",
				Many:  "{count} عنصرًا",
				Other: "{count} عنصر",
			},
		},
	})

	return b
}

func TestArgHelpers(t *testing.T) {
	cases := []struct {
		name string
		arg  i18n.Arg
		want i18n.Arg
	}{
		{"str", i18n.Str("name", "Sam"), i18n.Arg{Key: "name", Value: "Sam"}},
		{"int", i18n.Int("n", -42), i18n.Arg{Key: "n", Value: "-42"}},
		{"float", i18n.Float("pi", 3.14159, 2), i18n.Arg{Key: "pi", Value: "3.14"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.arg != tc.want {
				t.Errorf("got %+v, want %+v", tc.arg, tc.want)
			}
		})
	}
}

func TestBundleContextAndConfig(t *testing.T) {
	if b, ok := i18n.BundleFromContext(nil); ok || b != nil {
		t.Errorf("BundleFromContext(nil) = (%v, %v), want (nil, false)", b, ok)
	}
	if b, ok := i18n.BundleFromContext(context.Background()); ok || b != nil {
		t.Errorf("BundleFromContext(bg) = (%v, %v), want (nil, false)", b, ok)
	}

	ctxNil := i18n.WithBundle(context.Background(), nil)
	if b, ok := i18n.BundleFromContext(ctxNil); ok || b != nil {
		t.Errorf("BundleFromContext(WithBundle(nil)) = (%v, %v), want (nil, false)", b, ok)
	}

	b := i18n.NewBundle("")
	ctx := i18n.WithBundle(context.Background(), b)
	got, ok := i18n.BundleFromContext(ctx)
	if !ok || got != b {
		t.Fatalf("BundleFromContext() = (%v, %v), want (%v, true)", got, ok, b)
	}

	// Config struct literal with optional Bundle field.
	cfg := i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "es"},
		Bundle:        b,
	}
	if cfg.Bundle != b {
		t.Errorf("Config.Bundle = %v, want %v", cfg.Bundle, b)
	}

	// Nil and empty-locale guards should not panic.
	var nilBundle *i18n.Bundle
	nilBundle.AddMessages("en", map[string]string{"a": "b"})
	nilBundle.AddPlurals("en", map[string]i18n.PluralForms{"a": {Other: "x"}})
	nilBundle.AddCatalog("en", i18n.Catalog{})
	if got := nilBundle.MissingKeys("fr"); got != nil {
		t.Errorf("nilBundle.MissingKeys() = %v, want nil", got)
	}
	b.AddMessages("", map[string]string{"a": "b"})
	b.AddPlurals("", map[string]i18n.PluralForms{"a": {Other: "x"}})
	b.AddCatalog("", i18n.Catalog{Messages: map[string]string{"a": "b"}})
}

func TestTranslateFallbackAndInterpolation(t *testing.T) {
	b := newTestBundle()

	cases := []struct {
		name   string
		locale string
		key    string
		args   []i18n.Arg
		want   string
	}{
		{
			name:   "exact regional tag case-insensitive",
			locale: "ES_mx",
			key:    "greeting",
			args:   []i18n.Arg{i18n.Str("name", "Ana")},
			want:   "¡Qué onda, Ana!",
		},
		{
			name:   "subtag fallback es-AR -> es",
			locale: "es-AR",
			key:    "greeting",
			args:   []i18n.Arg{i18n.Str("name", "Ana")},
			want:   "Hola, Ana!",
		},
		{
			name:   "default locale fallback es-MX -> es -> en",
			locale: "es-MX",
			key:    "only_en",
			args:   []i18n.Arg{i18n.Int("v", 7)},
			want:   "English fallback 7",
		},
		{
			name:   "unknown key returns raw key",
			locale: "es-MX",
			key:    "does.not.exist",
			want:   "does.not.exist",
		},
		{
			name:   "escaped braces and named interpolation",
			locale: "en",
			key:    "escaped",
			args:   []i18n.Arg{i18n.Str("name", "Sam")},
			want:   "Use {name} for Sam and }",
		},
		{
			name:   "multiple typed args",
			locale: "en",
			key:    "multi_args",
			args: []i18n.Arg{
				i18n.Int("a", 2),
				i18n.Int("b", 3),
				i18n.Int("c", 5),
				i18n.Float("rate", 0.5, 1),
			},
			want: "2 + 3 = 5 (0.5)",
		},
		{
			name:   "unclosed and nested brace edge cases",
			locale: "en",
			key:    "bad {brace {name} {missing",
			args:   []i18n.Arg{i18n.Str("name", "Jo")},
			want:   "bad {brace Jo {missing",
		},
		{
			name:   "unknown placeholder preserved",
			locale: "en",
			key:    "hi {unknown}",
			want:   "hi {unknown}",
		},
		{
			name:   "triple braces around arg",
			locale: "en",
			key:    "{{{name}}}",
			args:   []i18n.Arg{i18n.Str("name", "Sam")},
			want:   "{Sam}",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), tc.locale), b)
			if got := i18n.T(ctx, tc.key, tc.args...); got != tc.want {
				t.Errorf("T() = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("T without bundle still interpolates raw key", func(t *testing.T) {
		ctx := i18n.WithLocale(context.Background(), "en")
		if got := i18n.T(ctx, "Hi {name}", i18n.Str("name", "Sam")); got != "Hi Sam" {
			t.Errorf("T() = %q, want %q", got, "Hi Sam")
		}
	})
}

func TestPluralCLDR(t *testing.T) {
	b := newTestBundle()

	cases := []struct {
		name   string
		locale string
		key    string
		count  float64
		args   []i18n.Arg
		want   string
	}{
		{"en one", "en", "items", 1, nil, "1 item"},
		{"en zero uses other", "en", "items", 0, nil, "0 items"},
		{"en thousands formatted", "en", "items", 1250, nil, "1,250 items"},
		{"en explicit count override", "en", "items", 5, []i18n.Arg{i18n.Str("count", "five")}, "five items"},
		{"ru one (21)", "ru", "items", 21, nil, "21 товар"},
		{"ru few (3)", "ru", "items", 3, nil, "3 товара"},
		{"ru many (11)", "ru", "items", 11, nil, "11 товаров"},
		{"ru many (5)", "ru", "items", 5, nil, "5 товаров"},
		{"ru other (1.5)", "ru", "items", 1.5, nil, "1.5 товара"},
		{"ar zero", "ar", "items", 0, nil, "لا عناصر (0)"},
		{"ar one", "ar", "items", 1, nil, "عنصر واحد (1)"},
		{"ar two", "ar", "items", 2, nil, "عنصران (2)"},
		{"ar few", "ar", "items", 5, nil, "5 عناصر"},
		{"ar many", "ar", "items", 25, nil, "25 عنصرًا"},
		{"ar other", "ar", "items", 100, nil, "100 عنصر"},
		{"plural fallback es-MX -> es -> en", "es-MX", "en_only_plural", 3, nil, "3 apples"},
		{"plural missing key", "en", "missing.plural", 2, nil, "missing.plural"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), tc.locale), b)
			got := i18n.Plural(ctx, tc.key, tc.count, tc.args...)
			want := tc.want
			if runtime.GOOS == "js" && tc.locale == "ru" && tc.count == 1.5 {
				want = "1,5 товара"
			}
			if got != want {
				t.Errorf("Plural() = %q, want %q", got, want)
			}
		})
	}
}

func TestReactiveBindingsLiveLocaleSwitch(t *testing.T) {
	b := newTestBundle()
	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	ctx := i18n.WithBundle(i18n.WithLocale(rootCtx, "en"), b)
	countSig := rx.New(1.0)
	tmSig := rx.New(time.Date(2026, 3, 15, 14, 5, 0, 0, time.UTC))

	tMemo := rx.NewMemo(ctx, i18n.BindT(ctx, "greeting", i18n.Str("name", "Sam")))
	pMemo := rx.NewMemo(ctx, i18n.BindPlural(ctx, "items", func(t *rx.Track) float64 {
		return countSig.Get(t)
	}))
	dirMemo := rx.NewMemo(ctx, i18n.BindDir(ctx))
	numMemo := rx.NewMemo(ctx, i18n.BindNumber(ctx, func(t *rx.Track) float64 {
		return 1234.5
	}, intl.NumberOptions{MinimumFractionDigits: 1, MaximumFractionDigits: 1}))
	curMemo := rx.NewMemo(ctx, i18n.BindCurrency(ctx, "USD", func(t *rx.Track) float64 {
		return 1234.5
	}))
	dtMemo := rx.NewMemo(ctx, i18n.BindDateTime(ctx, func(t *rx.Track) time.Time {
		return tmSig.Get(t)
	}, intl.DateTimeOptions{DateStyle: "short"}))
	relMemo := rx.NewMemo(ctx, i18n.BindRelativeTime(ctx, func(t *rx.Track) float64 {
		return -2
	}, intl.UnitDay))

	if got := tMemo.Get(rx.Untracked()); got != "Hello, Sam!" {
		t.Fatalf("initial BindT = %q, want %q", got, "Hello, Sam!")
	}
	if got := pMemo.Get(rx.Untracked()); got != "1 item" {
		t.Fatalf("initial BindPlural = %q, want %q", got, "1 item")
	}
	if got := dirMemo.Get(rx.Untracked()); got != "ltr" {
		t.Fatalf("initial BindDir = %q, want %q", got, "ltr")
	}
	if got := numMemo.Get(rx.Untracked()); got != "1,234.5" {
		t.Fatalf("initial BindNumber = %q, want %q", got, "1,234.5")
	}
	if got := curMemo.Get(rx.Untracked()); got != "$1,234.50" {
		t.Fatalf("initial BindCurrency = %q, want %q", got, "$1,234.50")
	}
	if got := dtMemo.Get(rx.Untracked()); got == "" {
		t.Fatalf("initial BindDateTime was empty")
	}
	if got := relMemo.Get(rx.Untracked()); got != "2 days ago" {
		t.Fatalf("initial BindRelativeTime = %q, want %q", got, "2 days ago")
	}

	// Switch locale to Arabic ("ar"): BindT, BindPlural, BindDir, BindCurrency all update.
	i18n.SetLocale(ctx, "ar")
	countSig.Set(2)
	rx.Flush(ctx)

	if got := tMemo.Get(rx.Untracked()); got != "مرحبا Sam" {
		t.Errorf("after SetLocale(ar) BindT = %q, want %q", got, "مرحبا Sam")
	}
	if got := pMemo.Get(rx.Untracked()); got != "عنصران (2)" {
		t.Errorf("after SetLocale(ar) BindPlural = %q, want %q", got, "عنصران (2)")
	}
	if got := dirMemo.Get(rx.Untracked()); got != "rtl" {
		t.Errorf("after SetLocale(ar) BindDir = %q, want %q", got, "rtl")
	}

	// Switch locale to German ("de"): number/currency separators flip.
	i18n.SetLocale(ctx, "de")
	rx.Flush(ctx)

	if got := numMemo.Get(rx.Untracked()); got != "1.234,5" {
		t.Errorf("after SetLocale(de) BindNumber = %q, want %q", got, "1.234,5")
	}
	if got := curMemo.Get(rx.Untracked()); got != "$1.234,50" {
		if runtime.GOOS != "js" || !strings.Contains(got, "1.234,50") || !strings.Contains(got, "$") {
			t.Errorf("after SetLocale(de) BindCurrency = %q, want %q", got, "$1.234,50")
		}
	}
	if got := dirMemo.Get(rx.Untracked()); got != "ltr" {
		t.Errorf("after SetLocale(de) BindDir = %q, want %q", got, "ltr")
	}
}

func TestUntrackedFormattingHelpers(t *testing.T) {
	ctx := i18n.WithLocale(context.Background(), "en")
	tm := time.Date(2026, 3, 15, 14, 5, 0, 0, time.UTC)

	if got := i18n.FormatNumber(ctx, 1000, intl.NumberOptions{}); got != "1,000" {
		t.Errorf("FormatNumber() = %q, want %q", got, "1,000")
	}
	if got := i18n.FormatCurrency(ctx, "USD", 19.5); got != "$19.50" {
		t.Errorf("FormatCurrency() = %q, want %q", got, "$19.50")
	}
	if got := i18n.FormatDateTime(ctx, tm, intl.DateTimeOptions{DateStyle: "short"}); got == "" {
		t.Errorf("FormatDateTime() returned empty string")
	}
	if got := i18n.FormatRelativeTime(ctx, 3, intl.UnitHour); got != "in 3 hours" {
		t.Errorf("FormatRelativeTime() = %q, want %q", got, "in 3 hours")
	}
}

func TestMissingKeys(t *testing.T) {
	b := newTestBundle()

	cases := []struct {
		name   string
		locale string
		want   []string
	}{
		{
			name:   "default locale has no missing keys",
			locale: "en",
			want:   nil,
		},
		{
			name:   "ru missing message and plural keys sorted",
			locale: "ru",
			want:   []string{"en_only_plural", "escaped", "multi_args", "only_en"},
		},
		{
			name:   "completely missing locale returns all default keys sorted",
			locale: "ja",
			want:   []string{"en_only_plural", "escaped", "greeting", "items", "multi_args", "only_en"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := b.MissingKeys(tc.locale)
			if !slices.Equal(got, tc.want) {
				t.Errorf("MissingKeys(%q) = %v, want %v", tc.locale, got, tc.want)
			}
		})
	}

	empty := i18n.NewBundle("en")
	if got := empty.MissingKeys("fr"); got != nil {
		t.Errorf("empty.MissingKeys(fr) = %v, want nil", got)
	}
}

func TestBundleConcurrentAccess(t *testing.T) {
	b := newTestBundle()
	ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), b)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				b.AddMessages("fr", map[string]string{"greeting": "Bonjour, {name}!"})
				_ = i18n.T(ctx, "greeting", i18n.Int("name", id))
				_ = i18n.Plural(ctx, "items", float64(j))
				_ = b.MissingKeys("fr")
			}
		}(i)
	}
	wg.Wait()
}
