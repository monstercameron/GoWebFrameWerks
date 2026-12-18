package intl_test

import (
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

func normalizeIntlSpace(s string) string {
	s = strings.ReplaceAll(s, "\u202f", " ")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "￥", "¥")
	return s
}

func TestFormatNumber(t *testing.T) {
	tests := []struct {
		name   string
		locale string
		val    float64
		opts   intl.NumberOptions
		want   string
	}{
		{name: "en_US_default", locale: "en-US", val: 1234567.89, want: "1,234,567.89"},
		{name: "en_US_integer", locale: "en-US", val: 1000, want: "1,000"},
		{name: "en_US_negative", locale: "en-US", val: -42.5, want: "-42.5"},
		{name: "en_US_no_grouping", locale: "en-US", val: 12345.6, opts: intl.NumberOptions{DisableGrouping: true}, want: "12345.6"},
		{name: "en_US_fixed_digits", locale: "en-US", val: 5.1, opts: intl.NumberOptions{MinimumFractionDigits: 2, MaximumFractionDigits: 2}, want: "5.10"},
		{name: "de_DE_separators", locale: "de-DE", val: 1234.5, want: "1.234,5"},
		{name: "fr_FR_separators", locale: "fr-FR", val: 1234.5, want: "1 234,5"},
		{name: "percent", locale: "en-US", val: 0.256, opts: intl.NumberOptions{Style: "percent", MaximumFractionDigits: 1}, want: "25.6%"},
		{name: "nan", locale: "en-US", val: math.NaN(), want: "NaN"},
		{name: "pos_inf", locale: "en-US", val: math.Inf(1), want: "∞"},
		{name: "neg_inf", locale: "en-US", val: math.Inf(-1), want: "-∞"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeIntlSpace(intl.FormatNumber(tc.locale, tc.val, tc.opts)); got != tc.want {
				t.Fatalf("FormatNumber(%q, %v, %+v): got %q, want %q", tc.locale, tc.val, tc.opts, got, tc.want)
			}
		})
	}
}

func TestFormatCurrency(t *testing.T) {
	tests := []struct {
		name     string
		locale   string
		currency string
		val      float64
		want     string
	}{
		{name: "USD", locale: "en-US", currency: "USD", val: 1234.5, want: "$1,234.50"},
		{name: "EUR", locale: "en-US", currency: "EUR", val: 99.99, want: "€99.99"},
		{name: "GBP", locale: "en-US", currency: "GBP", val: 10, want: "£10.00"},
		{name: "JPY", locale: "ja-JP", currency: "JPY", val: 1500, want: "¥1,500"},
		{name: "CHF", locale: "en-US", currency: "CHF", val: 25, want: "CHF 25.00"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeIntlSpace(intl.FormatCurrency(tc.locale, tc.currency, tc.val)); got != tc.want {
				t.Fatalf("FormatCurrency(%q, %q, %v): got %q, want %q", tc.locale, tc.currency, tc.val, got, tc.want)
			}
		})
	}
}

func TestFormatDateTime(t *testing.T) {
	tm := time.Date(2026, time.December, 17, 15, 4, 5, 0, time.UTC)
	tests := []struct {
		name string
		opts intl.DateTimeOptions
		want string
	}{
		{name: "default", opts: intl.DateTimeOptions{}, want: "2026-12-17"},
		{name: "short_date", opts: intl.DateTimeOptions{DateStyle: "short", TimeZone: "UTC"}, want: "12/17/26"},
		{name: "medium_date", opts: intl.DateTimeOptions{DateStyle: "medium", TimeZone: "UTC"}, want: "Dec 17, 2026"},
		{name: "long_date", opts: intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, want: "December 17, 2026"},
		{name: "full_date", opts: intl.DateTimeOptions{DateStyle: "full", TimeZone: "UTC"}, want: "Thursday, December 17, 2026"},
		{name: "short_time_12h", opts: intl.DateTimeOptions{TimeStyle: "short", TimeZone: "UTC"}, want: "3:04 PM"},
		{name: "short_time_24h", opts: intl.DateTimeOptions{TimeStyle: "short", TimeZone: "UTC", HourCycle: "h23"}, want: "15:04"},
		{name: "medium_time", opts: intl.DateTimeOptions{TimeStyle: "medium", TimeZone: "UTC"}, want: "3:04:05 PM"},
		{name: "long_time", opts: intl.DateTimeOptions{TimeStyle: "long", TimeZone: "UTC"}, want: "3:04:05 PM UTC"},
		{name: "date_and_time", opts: intl.DateTimeOptions{DateStyle: "medium", TimeStyle: "short", TimeZone: "UTC"}, want: "Dec 17, 2026, 3:04 PM"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeIntlSpace(intl.FormatDateTime("en-US", tm, tc.opts))
			want := tc.want
			if runtime.GOOS == "js" && tc.name == "default" {
				want = "12/17/2026"
			}
			if got != want {
				t.Fatalf("FormatDateTime(%+v): got %q, want %q", tc.opts, got, want)
			}
		})
	}
}

func TestFormatRelativeTime(t *testing.T) {
	tests := []struct {
		name string
		val  float64
		unit intl.RelativeTimeUnit
		want string
	}{
		{name: "future_singular", val: 1, unit: intl.UnitDay, want: "in 1 day"},
		{name: "future_plural", val: 3, unit: intl.UnitHour, want: "in 3 hours"},
		{name: "past_singular", val: -1, unit: intl.UnitWeek, want: "1 week ago"},
		{name: "past_plural", val: -5, unit: intl.UnitMinute, want: "5 minutes ago"},
		{name: "zero", val: 0, unit: intl.UnitSecond, want: "in 0 seconds"},
		{name: "empty_unit_defaults_second", val: 2, unit: "", want: "in 2 seconds"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := intl.FormatRelativeTime("en-US", tc.val, tc.unit); got != tc.want {
				t.Fatalf("FormatRelativeTime(%v, %q): got %q, want %q", tc.val, tc.unit, got, tc.want)
			}
		})
	}
}

func TestPluralRule(t *testing.T) {
	tests := []struct {
		name   string
		locale string
		n      float64
		want   intl.PluralCategory
	}{
		{name: "en_one", locale: "en-US", n: 1, want: intl.PluralOne},
		{name: "en_zero", locale: "en-US", n: 0, want: intl.PluralOther},
		{name: "en_many", locale: "en-US", n: 5, want: intl.PluralOther},
		{name: "fr_zero", locale: "fr-FR", n: 0, want: intl.PluralOne},
		{name: "fr_two", locale: "fr-FR", n: 2, want: intl.PluralOther},
		{name: "ru_one", locale: "ru-RU", n: 21, want: intl.PluralOne},
		{name: "ru_few", locale: "ru-RU", n: 3, want: intl.PluralFew},
		{name: "ru_many_11", locale: "ru-RU", n: 11, want: intl.PluralMany},
		{name: "pl_one", locale: "pl", n: 1, want: intl.PluralOne},
		{name: "pl_few", locale: "pl", n: 22, want: intl.PluralFew},
		{name: "pl_many", locale: "pl", n: 12, want: intl.PluralMany},
		{name: "ar_zero", locale: "ar", n: 0, want: intl.PluralZero},
		{name: "ar_one", locale: "ar", n: 1, want: intl.PluralOne},
		{name: "ar_two", locale: "ar", n: 2, want: intl.PluralTwo},
		{name: "ar_few", locale: "ar", n: 5, want: intl.PluralFew},
		{name: "ar_many", locale: "ar", n: 15, want: intl.PluralMany},
		{name: "ar_other", locale: "ar", n: 100, want: intl.PluralOther},
		{name: "ja_other", locale: "ja", n: 1, want: intl.PluralOther},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := intl.PluralRule(tc.locale, tc.n); got != tc.want {
				t.Fatalf("PluralRule(%q, %v): got %q, want %q", tc.locale, tc.n, got, tc.want)
			}
		})
	}
}

func TestOrdinalRule(t *testing.T) {
	tests := []struct {
		name   string
		locale string
		n      float64
		want   intl.PluralCategory
	}{
		{"en_0", "en", 0, intl.PluralOther},
		{"en_1", "en-US", 1, intl.PluralOne},
		{"en_2", "en-US", 2, intl.PluralTwo},
		{"en_3", "en-US", 3, intl.PluralFew},
		{"en_4", "en-US", 4, intl.PluralOther},
		{"en_11", "en-US", 11, intl.PluralOther},
		{"en_12", "en-US", 12, intl.PluralOther},
		{"en_13", "en-US", 13, intl.PluralOther},
		{"en_21", "en-US", 21, intl.PluralOne},
		{"en_22", "en-US", 22, intl.PluralTwo},
		{"en_23", "en-US", 23, intl.PluralFew},
		{"en_111", "en-US", 111, intl.PluralOther},
		{"en_frac", "en-US", 1.5, intl.PluralOther},
		{"fr_1", "fr", 1, intl.PluralOne},
		{"fr_2", "fr", 2, intl.PluralOther},
		{"de_1", "de", 1, intl.PluralOther},
		{"es_1", "es", 1, intl.PluralOther},
		{"pt_1", "pt", 1, intl.PluralOther},
		{"ja_1", "ja", 1, intl.PluralOther},
		{"zh_1", "zh", 1, intl.PluralOther},
		{"ko_1", "ko", 1, intl.PluralOther},
		{"ar_1", "ar", 1, intl.PluralOther},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := intl.OrdinalRule(tc.locale, tc.n); got != tc.want {
				t.Fatalf("OrdinalRule(%q, %v): got %q, want %q", tc.locale, tc.n, got, tc.want)
			}
		})
	}
}

func TestFormatDateTimeLocalizedNative(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("native SSR formatting check")
	}
	tm := time.Date(2026, time.December, 17, 15, 4, 5, 0, time.UTC)

	tests := []struct {
		name   string
		locale string
		opts   intl.DateTimeOptions
		want   string
	}{
		{"en_US_long", "en-US", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "December 17, 2026"},
		{"en_GB_short", "en-GB", intl.DateTimeOptions{DateStyle: "short", TimeZone: "UTC"}, "17/12/2026"},
		{"en_GB_long", "en-GB", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "17 December 2026"},
		{"es_long", "es-ES", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "17 de diciembre de 2026"},
		{"es_full", "es", intl.DateTimeOptions{DateStyle: "full", TimeZone: "UTC"}, "jueves, 17 de diciembre de 2026"},
		{"fr_long", "fr-FR", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "17 décembre 2026"},
		{"fr_full", "fr", intl.DateTimeOptions{DateStyle: "full", TimeZone: "UTC"}, "jeudi 17 décembre 2026"},
		{"fr_date_time", "fr", intl.DateTimeOptions{DateStyle: "short", TimeStyle: "short", TimeZone: "UTC"}, "17/12/2026, 15:04"},
		{"de_short", "de-DE", intl.DateTimeOptions{DateStyle: "short", TimeZone: "UTC"}, "17.12.26"},
		{"de_long", "de", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "17. Dezember 2026"},
		{"de_full", "de", intl.DateTimeOptions{DateStyle: "full", TimeZone: "UTC"}, "Donnerstag, 17. Dezember 2026"},
		{"pt_long", "pt-BR", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "17 de dezembro de 2026"},
		{"ja_short", "ja-JP", intl.DateTimeOptions{DateStyle: "short", TimeZone: "UTC"}, "2026/12/17"},
		{"ja_long", "ja", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "2026年12月17日"},
		{"ja_full", "ja", intl.DateTimeOptions{DateStyle: "full", TimeZone: "UTC"}, "2026年12月17日木曜日"},
		{"zh_long", "zh-CN", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "2026年12月17日"},
		{"ko_long", "ko-KR", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "2026년 12월 17일"},
		{"ar_short", "ar", intl.DateTimeOptions{DateStyle: "short", TimeZone: "UTC"}, "17/12/2026"},
		{"ar_long", "ar-EG", intl.DateTimeOptions{DateStyle: "long", TimeZone: "UTC"}, "17 ديسمبر 2026"},
		{"ar_full", "ar", intl.DateTimeOptions{DateStyle: "full", TimeZone: "UTC"}, "الخميس، 17 ديسمبر 2026"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := intl.FormatDateTime(tc.locale, tm, tc.opts); got != tc.want {
				t.Fatalf("FormatDateTime(%q, %+v): got %q, want %q", tc.locale, tc.opts, got, tc.want)
			}
		})
	}
}

func TestFormatRelativeTimeLocalizedNative(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("native SSR formatting check")
	}
	tests := []struct {
		name   string
		locale string
		val    float64
		unit   intl.RelativeTimeUnit
		want   string
	}{
		{"en_future", "en", 3, intl.UnitDay, "in 3 days"},
		{"en_past", "en", -3, intl.UnitDay, "3 days ago"},
		{"es_future", "es", 3, intl.UnitDay, "en 3 días"},
		{"es_past", "es-MX", -3, intl.UnitDay, "hace 3 días"},
		{"es_singular", "es", 1, intl.UnitDay, "en 1 día"},
		{"fr_future", "fr", 3, intl.UnitDay, "dans 3 jours"},
		{"fr_past", "fr-CA", -3, intl.UnitDay, "il y a 3 jours"},
		{"fr_zero", "fr", 0, intl.UnitDay, "dans 0 jour"},
		{"de_future", "de", 3, intl.UnitDay, "in 3 Tagen"},
		{"de_past", "de-DE", -3, intl.UnitDay, "vor 3 Tagen"},
		{"de_singular", "de", -1, intl.UnitDay, "vor 1 Tag"},
		{"pt_future", "pt", 3, intl.UnitDay, "em 3 dias"},
		{"pt_past", "pt-BR", -3, intl.UnitDay, "há 3 dias"},
		{"ja_future", "ja", 3, intl.UnitDay, "3日後"},
		{"ja_past", "ja-JP", -3, intl.UnitDay, "3日前"},
		{"zh_future", "zh", 3, intl.UnitDay, "3天后"},
		{"zh_past", "zh-CN", -3, intl.UnitDay, "3天前"},
		{"ko_future", "ko", 3, intl.UnitDay, "3일 후"},
		{"ko_past", "ko-KR", -3, intl.UnitDay, "3일 전"},
		{"ar_future_few", "ar", 3, intl.UnitDay, "خلال 3 أيام"},
		{"ar_past_few", "ar", -3, intl.UnitDay, "قبل 3 أيام"},
		{"ar_future_two", "ar", 2, intl.UnitDay, "خلال 2 يومين"},
		{"ar_past_one", "ar", -1, intl.UnitDay, "قبل 1 يوم"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := intl.FormatRelativeTime(tc.locale, tc.val, tc.unit); got != tc.want {
				t.Fatalf("FormatRelativeTime(%q, %v, %q): got %q, want %q", tc.locale, tc.val, tc.unit, got, tc.want)
			}
		})
	}
}
