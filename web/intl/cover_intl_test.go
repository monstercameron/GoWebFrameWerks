package intl

import (
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestCoverRelativeTimeAllLocalesAndUnits(t *testing.T) {
	units := []RelativeTimeUnit{
		UnitSecond, UnitMinute, UnitHour, UnitDay,
		UnitWeek, UnitMonth, UnitQuarter, UnitYear,
		RelativeTimeUnit("century"), // unknown unit falls back to raw string
	}

	locales := []struct {
		locale string
		want   map[RelativeTimeUnit][4]string // [0]=past1, [1]=past3, [2]=future1, [3]=future2
	}{
		{
			locale: "es-ES",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"hace 1 segundo", "hace 3 segundos", "en 1 segundo", "en 2 segundos"},
				UnitMinute:                  {"hace 1 minuto", "hace 3 minutos", "en 1 minuto", "en 2 minutos"},
				UnitHour:                    {"hace 1 hora", "hace 3 horas", "en 1 hora", "en 2 horas"},
				UnitDay:                     {"hace 1 día", "hace 3 días", "en 1 día", "en 2 días"},
				UnitWeek:                    {"hace 1 semana", "hace 3 semanas", "en 1 semana", "en 2 semanas"},
				UnitMonth:                   {"hace 1 mes", "hace 3 meses", "en 1 mes", "en 2 meses"},
				UnitQuarter:                 {"hace 1 trimestre", "hace 3 trimestres", "en 1 trimestre", "en 2 trimestres"},
				UnitYear:                    {"hace 1 año", "hace 3 años", "en 1 año", "en 2 años"},
				RelativeTimeUnit("century"): {"hace 1 century", "hace 3 century", "en 1 century", "en 2 century"},
			},
		},
		{
			locale: "fr-FR",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"il y a 1 seconde", "il y a 3 secondes", "dans 1 seconde", "dans 2 secondes"},
				UnitMinute:                  {"il y a 1 minute", "il y a 3 minutes", "dans 1 minute", "dans 2 minutes"},
				UnitHour:                    {"il y a 1 heure", "il y a 3 heures", "dans 1 heure", "dans 2 heures"},
				UnitDay:                     {"il y a 1 jour", "il y a 3 jours", "dans 1 jour", "dans 2 jours"},
				UnitWeek:                    {"il y a 1 semaine", "il y a 3 semaines", "dans 1 semaine", "dans 2 semaines"},
				UnitMonth:                   {"il y a 1 mois", "il y a 3 mois", "dans 1 mois", "dans 2 mois"},
				UnitQuarter:                 {"il y a 1 trimestre", "il y a 3 trimestres", "dans 1 trimestre", "dans 2 trimestres"},
				UnitYear:                    {"il y a 1 an", "il y a 3 ans", "dans 1 an", "dans 2 ans"},
				RelativeTimeUnit("century"): {"il y a 1 century", "il y a 3 century", "dans 1 century", "dans 2 century"},
			},
		},
		{
			locale: "de-DE",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"vor 1 Sekunde", "vor 3 Sekunden", "in 1 Sekunde", "in 2 Sekunden"},
				UnitMinute:                  {"vor 1 Minute", "vor 3 Minuten", "in 1 Minute", "in 2 Minuten"},
				UnitHour:                    {"vor 1 Stunde", "vor 3 Stunden", "in 1 Stunde", "in 2 Stunden"},
				UnitDay:                     {"vor 1 Tag", "vor 3 Tagen", "in 1 Tag", "in 2 Tagen"},
				UnitWeek:                    {"vor 1 Woche", "vor 3 Wochen", "in 1 Woche", "in 2 Wochen"},
				UnitMonth:                   {"vor 1 Monat", "vor 3 Monaten", "in 1 Monat", "in 2 Monaten"},
				UnitQuarter:                 {"vor 1 Quartal", "vor 3 Quartalen", "in 1 Quartal", "in 2 Quartalen"},
				UnitYear:                    {"vor 1 Jahr", "vor 3 Jahren", "in 1 Jahr", "in 2 Jahren"},
				RelativeTimeUnit("century"): {"vor 1 century", "vor 3 century", "in 1 century", "in 2 century"},
			},
		},
		{
			locale: "pt-BR",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"há 1 segundo", "há 3 segundos", "em 1 segundo", "em 2 segundos"},
				UnitMinute:                  {"há 1 minuto", "há 3 minutos", "em 1 minuto", "em 2 minutos"},
				UnitHour:                    {"há 1 hora", "há 3 horas", "em 1 hora", "em 2 horas"},
				UnitDay:                     {"há 1 dia", "há 3 dias", "em 1 dia", "em 2 dias"},
				UnitWeek:                    {"há 1 semana", "há 3 semanas", "em 1 semana", "em 2 semanas"},
				UnitMonth:                   {"há 1 mês", "há 3 meses", "em 1 mês", "em 2 meses"},
				UnitQuarter:                 {"há 1 trimestre", "há 3 trimestres", "em 1 trimestre", "em 2 trimestres"},
				UnitYear:                    {"há 1 ano", "há 3 anos", "em 1 ano", "em 2 anos"},
				RelativeTimeUnit("century"): {"há 1 century", "há 3 century", "em 1 century", "em 2 century"},
			},
		},
		{
			locale: "ja-JP",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"1秒前", "3秒前", "1秒後", "2秒後"},
				UnitMinute:                  {"1分前", "3分前", "1分後", "2分後"},
				UnitHour:                    {"1時間前", "3時間前", "1時間後", "2時間後"},
				UnitDay:                     {"1日前", "3日前", "1日後", "2日後"},
				UnitWeek:                    {"1週間前", "3週間前", "1週間後", "2週間後"},
				UnitMonth:                   {"1か月前", "3か月前", "1か月後", "2か月後"},
				UnitQuarter:                 {"1四半期前", "3四半期前", "1四半期後", "2四半期後"},
				UnitYear:                    {"1年前", "3年前", "1年後", "2年後"},
				RelativeTimeUnit("century"): {"1century前", "3century前", "1century後", "2century後"},
			},
		},
		{
			locale: "zh-CN",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"1秒前", "3秒前", "1秒后", "2秒后"},
				UnitMinute:                  {"1分钟前", "3分钟前", "1分钟后", "2分钟后"},
				UnitHour:                    {"1小时前", "3小时前", "1小时后", "2小时后"},
				UnitDay:                     {"1天前", "3天前", "1天后", "2天后"},
				UnitWeek:                    {"1周前", "3周前", "1周后", "2周后"},
				UnitMonth:                   {"1个月前", "3个月前", "1个月后", "2个月后"},
				UnitQuarter:                 {"1个季度前", "3个季度前", "1个季度后", "2个季度后"},
				UnitYear:                    {"1年前", "3年前", "1年后", "2年後"},
				RelativeTimeUnit("century"): {"1century前", "3century前", "1century后", "2century后"},
			},
		},
		{
			locale: "ko-KR",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"1초 전", "3초 전", "1초 후", "2초 후"},
				UnitMinute:                  {"1분 전", "3분 전", "1분 후", "2분 후"},
				UnitHour:                    {"1시간 전", "3시간 전", "1시간 후", "2시간 후"},
				UnitDay:                     {"1일 전", "3일 전", "1일 후", "2일 후"},
				UnitWeek:                    {"1주 전", "3주 전", "1주 후", "2주 후"},
				UnitMonth:                   {"1개월 전", "3개월 전", "1개월 후", "2개월 후"},
				UnitQuarter:                 {"1분기 전", "3분기 전", "1분기 후", "2분기 후"},
				UnitYear:                    {"1년 전", "3년 전", "1년 후", "2년 후"},
				RelativeTimeUnit("century"): {"1century 전", "3century 전", "1century 후", "2century 후"},
			},
		},
		{
			locale: "ar-SA",
			want: map[RelativeTimeUnit][4]string{
				UnitSecond:                  {"قبل 1 ثانية", "قبل 3 ثوانٍ", "خلال 1 ثانية", "خلال 2 ثانيتين"},
				UnitMinute:                  {"قبل 1 دقيقة", "قبل 3 دقائق", "خلال 1 دقيقة", "خلال 2 دقيقتين"},
				UnitHour:                    {"قبل 1 ساعة", "قبل 3 ساعات", "خلال 1 ساعة", "خلال 2 ساعتين"},
				UnitDay:                     {"قبل 1 يوم", "قبل 3 أيام", "خلال 1 يوم", "خلال 2 يومين"},
				UnitWeek:                    {"قبل 1 أسبوع", "قبل 3 أسابيع", "خلال 1 أسبوع", "خلال 2 أسبوعين"},
				UnitMonth:                   {"قبل 1 شهر", "قبل 3 أشهر", "خلال 1 شهر", "خلال 2 شهرين"},
				UnitQuarter:                 {"قبل 1 ربع سنة", "قبل 3 أرباع سنة", "خلال 1 ربع سنة", "خلال 2 ربعي سنة"},
				UnitYear:                    {"قبل 1 سنة", "قبل 3 سنوات", "خلال 1 سنة", "خلال 2 سنتين"},
				RelativeTimeUnit("century"): {"قبل 1 century", "قبل 3 century", "خلال 1 century", "خلال 2 century"},
			},
		},
	}
	// Fix simplified Chinese year character in test expectation above.
	locales[5].want[UnitYear] = [4]string{"1年前", "3年前", "1年后", "2年后"}

	vals := []float64{-1, -3, 1, 2}
	for _, loc := range locales {
		for _, unit := range units {
			// On js/wasm the known-unit wording comes from the browser's ICU data,
			// which differs between engine versions (Node 22 and 26 disagree on
			// es-ES). Those rows are checked by engine-independent properties in
			// unit_wasm_intl_test.go. The unknown-unit rows are pure-Go fallback
			// output, identical on both targets, and stay exact everywhere.
			if runtime.GOOS == "js" && unit != RelativeTimeUnit("century") {
				continue
			}
			for i, v := range vals {
				want := loc.want[unit][i]
				t.Run(loc.locale+"/"+string(unit), func(t *testing.T) {
					got := FormatRelativeTime(loc.locale, v, unit)
					if got != want {
						t.Fatalf("FormatRelativeTime(%q, %v, %q) got %q, want %q", loc.locale, v, unit, got, want)
					}
				})
			}
		}
	}

	t.Run("empty_unit_and_zero_value", func(t *testing.T) {
		if runtime.GOOS == "js" {
			// Zero-value wording is ICU data on js/wasm; only the shape is portable.
			if got := FormatRelativeTime("en-US", 0, ""); got == "" {
				t.Fatal("got empty string for zero value with empty unit")
			}
			return
		}
		if got, want := FormatRelativeTime("en-US", 0, ""), "in 0 seconds"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if got, want := FormatRelativeTime("fr-FR", 0, UnitDay), "dans 0 jour"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

// coverIntlDateJSPortable lists FormatDateTime rows whose output is the same on
// js/wasm and native: ISO fallbacks, invalid-input fallbacks, and numeric-only
// dates in an explicit zone. Every other row is ICU data.
var coverIntlDateJSPortable = map[string]bool{
	"unknown_style_defaults_iso": true,
	"invalid_tz_keeps_input":     true,
	"two_digit_pad2_day":         true,
	"extension_singleton_region": true,
}

func TestCoverDateTimeAllLocalesAndStyles(t *testing.T) {
	ref := time.Date(2025, time.March, 5, 14, 7, 9, 0, time.UTC)

	tests := []struct {
		name   string
		locale string
		opts   DateTimeOptions
		want   string
	}{
		{"es_short", "es-ES", DateTimeOptions{DateStyle: "short"}, "5/3/25"},
		{"es_medium", "es-ES", DateTimeOptions{DateStyle: "medium"}, "5 mar 2025"},
		{"es_long", "es-ES", DateTimeOptions{DateStyle: "long"}, "5 de marzo de 2025"},
		{"es_full", "es-ES", DateTimeOptions{DateStyle: "full"}, "miércoles, 5 de marzo de 2025"},
		{"fr_short", "fr-FR", DateTimeOptions{DateStyle: "short"}, "05/03/2025"},
		{"fr_medium", "fr-FR", DateTimeOptions{DateStyle: "medium"}, "5 mars 2025"},
		{"fr_long", "fr-FR", DateTimeOptions{DateStyle: "long"}, "5 mars 2025"},
		{"fr_full", "fr-FR", DateTimeOptions{DateStyle: "full"}, "mercredi 5 mars 2025"},
		{"de_short", "de-DE", DateTimeOptions{DateStyle: "short"}, "05.03.25"},
		{"de_medium", "de-DE", DateTimeOptions{DateStyle: "medium"}, "05.03.2025"},
		{"de_long", "de-DE", DateTimeOptions{DateStyle: "long"}, "5. März 2025"},
		{"de_full", "de-DE", DateTimeOptions{DateStyle: "full"}, "Mittwoch, 5. März 2025"},
		{"pt_short", "pt-BR", DateTimeOptions{DateStyle: "short"}, "05/03/2025"},
		{"pt_medium", "pt-BR", DateTimeOptions{DateStyle: "medium"}, "5 de mar. de 2025"},
		{"pt_long", "pt-BR", DateTimeOptions{DateStyle: "long"}, "5 de março de 2025"},
		{"pt_full", "pt-BR", DateTimeOptions{DateStyle: "full"}, "quarta-feira, 5 de março de 2025"},
		{"ja_short", "ja-JP", DateTimeOptions{DateStyle: "short"}, "2025/03/05"},
		{"ja_long", "ja-JP", DateTimeOptions{DateStyle: "long"}, "2025年3月5日"},
		{"ja_full_time", "ja-JP", DateTimeOptions{DateStyle: "full", TimeStyle: "short"}, "2025年3月5日水曜日 14:07"},
		{"zh_short", "zh-CN", DateTimeOptions{DateStyle: "short"}, "2025/3/5"},
		{"zh_medium", "zh-CN", DateTimeOptions{DateStyle: "medium"}, "2025年3月5日"},
		{"zh_full_time", "zh-CN", DateTimeOptions{DateStyle: "full", TimeStyle: "short"}, "2025年3月5日星期三 2:07 PM"},
		{"ko_short", "ko-KR", DateTimeOptions{DateStyle: "short"}, "25. 3. 5."},
		{"ko_medium", "ko-KR", DateTimeOptions{DateStyle: "medium"}, "2025. 3. 5."},
		{"ko_long", "ko-KR", DateTimeOptions{DateStyle: "long"}, "2025년 3월 5일"},
		{"ko_full", "ko-KR", DateTimeOptions{DateStyle: "full"}, "2025년 3월 5일 수요일"},
		{"ar_short", "ar-SA", DateTimeOptions{DateStyle: "short"}, "5/3/2025"},
		{"ar_long", "ar-SA", DateTimeOptions{DateStyle: "long"}, "5 مارس 2025"},
		{"ar_full", "ar-SA", DateTimeOptions{DateStyle: "full"}, "الأربعاء، 5 مارس 2025"},
		{"en_gb_short", "en-GB", DateTimeOptions{DateStyle: "short"}, "05/03/2025"},
		{"en_gb_medium", "en-GB", DateTimeOptions{DateStyle: "medium"}, "5 Mar 2025"},
		{"en_gb_long", "en-GB", DateTimeOptions{DateStyle: "long"}, "5 March 2025"},
		{"en_gb_full", "en-GB", DateTimeOptions{DateStyle: "full"}, "Wednesday, 5 March 2025"},
		{"en_us_short", "en-US", DateTimeOptions{DateStyle: "short"}, "3/5/25"},
		{"en_us_medium", "en-US", DateTimeOptions{DateStyle: "medium"}, "Mar 5, 2025"},
		{"en_us_long", "en-US", DateTimeOptions{DateStyle: "long"}, "March 5, 2025"},
		{"en_us_full", "en-US", DateTimeOptions{DateStyle: "full"}, "Wednesday, March 5, 2025"},
		{"en_time_only_h23_full", "en-US", DateTimeOptions{TimeStyle: "full", HourCycle: "h23"}, "14:07:09 UTC"},
		{"en_time_only_h24_long", "en-US", DateTimeOptions{TimeStyle: "long", HourCycle: "h24"}, "14:07:09 UTC"},
		{"en_time_only_h12_medium", "en-US", DateTimeOptions{TimeStyle: "medium", HourCycle: "h12"}, "2:07:09 PM"},
		{"fr_time_only_h11_short", "fr-FR", DateTimeOptions{TimeStyle: "short", HourCycle: "h11"}, "2:07 PM"},
		{"fr_time_only_long", "fr-FR", DateTimeOptions{TimeStyle: "long"}, "14:07:09 UTC"},
		{"fr_time_only_medium", "fr-FR", DateTimeOptions{TimeStyle: "medium"}, "14:07:09"},
		{"en_time_only_full", "en-US", DateTimeOptions{TimeStyle: "full"}, "2:07:09 PM UTC"},
		{"en_time_only_long", "en-US", DateTimeOptions{TimeStyle: "long"}, "2:07:09 PM UTC"},
		{"unknown_style_defaults_iso", "en-US", DateTimeOptions{DateStyle: "bogus"}, "2025-03-05"},
		{"invalid_tz_keeps_input", "en-US", DateTimeOptions{TimeZone: "Not/A_Zone", DateStyle: "short"}, "3/5/25"},
		{"two_digit_pad2_day", "en-GB", DateTimeOptions{DateStyle: "short", TimeZone: "UTC"}, "05/03/2025"},
		{"extension_singleton_region", "en-x-gb", DateTimeOptions{DateStyle: "short"}, "3/5/25"},
	}

	for _, tc := range tests {
		// Rows that print month names, weekdays, hour cycles or zone names are
		// browser ICU output and local-zone dependent on js/wasm; unit_wasm_intl_test.go
		// compares those against a direct Intl.DateTimeFormat call instead.
		if runtime.GOOS == "js" && !coverIntlDateJSPortable[tc.name] {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			got := FormatDateTime(tc.locale, ref, tc.opts)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("pad2_double_digits", func(t *testing.T) {
		if runtime.GOOS == "js" {
			// Intl renders in the browser's local zone, so UTC midnight can be the
			// previous day there. The pure-Go path formats in the value's own zone.
			t.Skip("local-zone rendering on js/wasm; native fallback covers pad2")
		}
		oct := time.Date(2025, time.October, 15, 0, 0, 0, 0, time.UTC)
		if got, want := FormatDateTime("de-DE", oct, DateTimeOptions{DateStyle: "short"}), "15.10.25"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func TestCoverNumberAndPluralEdgeCases(t *testing.T) {
	t.Run("format_number_edge_cases", func(t *testing.T) {
		tests := []struct {
			name   string
			locale string
			val    float64
			opts   NumberOptions
			want   string
		}{
			{"max_less_than_min", "en-US", 3.1, NumberOptions{MinimumFractionDigits: 3, MaximumFractionDigits: 1}, "3.100"},
			{"exact_3_digit_no_group", "en-US", 100, NumberOptions{}, "100"},
			{"six_digit_grouping", "en-US", 123456, NumberOptions{}, "123,456"},
			{"disable_grouping", "en-US", 123456, NumberOptions{DisableGrouping: true}, "123456"},
			{"gbp_currency", "en-GB", 42.5, NumberOptions{Style: "currency", Currency: "GBP", MinimumFractionDigits: 2, MaximumFractionDigits: 2}, "£42.50"},
			{"unknown_currency", "en-US", 12, NumberOptions{Style: "currency", Currency: "CHF", MinimumFractionDigits: 2, MaximumFractionDigits: 2}, "CHF\u00a012.00"},
			{"fr_grouping_dec", "fr-FR", 1234.5, NumberOptions{MinimumFractionDigits: 2, MaximumFractionDigits: 2}, "1\u202f234,50"},
			{"de_grouping_dec", "de-DE", 1234.5, NumberOptions{MinimumFractionDigits: 2, MaximumFractionDigits: 2}, "1.234,50"},
		}
		for _, tc := range tests {
			// The browser inserts CLDR-specific currency and group glyphs (NBSP,
			// narrow NBSP) that differ from the pure-Go output; unit_wasm_intl_test.go
			// checks those two rows against a direct Intl.NumberFormat call.
			if runtime.GOOS == "js" && (tc.name == "unknown_currency" || tc.name == "fr_grouping_dec") {
				continue
			}
			t.Run(tc.name, func(t *testing.T) {
				got := FormatNumber(tc.locale, tc.val, tc.opts)
				if got != tc.want {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("plural_and_ordinal_edge_cases", func(t *testing.T) {
		if got, want := PluralRule("pl", 1.5), PluralOther; got != want {
			t.Fatalf("pl 1.5 got %q, want %q", got, want)
		}
		if got, want := PluralRule("ru", 1.5), PluralOther; got != want {
			t.Fatalf("ru 1.5 got %q, want %q", got, want)
		}
		if got, want := PluralRule("ar", 100.5), PluralOther; got != want {
			t.Fatalf("ar 100.5 got %q, want %q", got, want)
		}
		if got, want := OrdinalRule("en", 1.5), PluralOther; got != want {
			t.Fatalf("en ordinal 1.5 got %q, want %q", got, want)
		}
		if got, want := OrdinalRule("fr", 1), PluralOne; got != want {
			t.Fatalf("fr ordinal 1 got %q, want %q", got, want)
		}
		// Swedish ordinal categories are CLDR data the browser owns (2 is "two" in
		// ICU), so the exact value is asserted only for the pure-Go rules.
		if runtime.GOOS != "js" {
			if got, want := OrdinalRule("sv", 2), PluralOther; got != want {
				t.Fatalf("sv ordinal 2 got %q, want %q", got, want)
			}
		}
	})
}

func TestCoverCollatorAccentsSignAndSegmentation(t *testing.T) {
	t.Run("normalize_compare_sign", func(t *testing.T) {
		tests := []struct {
			in   float64
			want int
		}{
			{-2.5, -1},
			{0, 0},
			{3.1, 1},
		}
		for _, tc := range tests {
			if got := normalizeCompareSign(tc.in); got != tc.want {
				t.Fatalf("normalizeCompareSign(%v) got %d, want %d", tc.in, got, tc.want)
			}
		}
	})

	t.Run("strip_latin_accent_all_groups", func(t *testing.T) {
		tests := []struct {
			in   rune
			want rune
		}{
			{'Á', 'A'}, {'á', 'a'}, {'Ç', 'C'}, {'ç', 'c'},
			{'Ď', 'D'}, {'ď', 'd'}, {'É', 'E'}, {'é', 'e'},
			{'Í', 'I'}, {'í', 'i'}, {'Ñ', 'N'}, {'ñ', 'n'},
			{'Ó', 'O'}, {'ó', 'o'}, {'Ř', 'R'}, {'ř', 'r'},
			{'Š', 'S'}, {'š', 's'}, {'Ť', 'T'}, {'ť', 't'},
			{'Ú', 'U'}, {'ú', 'u'}, {'Ý', 'Y'}, {'ý', 'y'},
			{'Ž', 'Z'}, {'ž', 'z'}, {'β', 'β'},
		}
		for _, tc := range tests {
			if got := stripLatinAccent(tc.in); got != tc.want {
				t.Fatalf("stripLatinAccent(%q) got %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("compare_and_sort_edge_cases", func(t *testing.T) {
		one := []string{"only"}
		SortStrings("en", one, CollatorOptions{})
		if !slices.Equal(one, []string{"only"}) {
			t.Fatalf("got %v, want [only]", one)
		}

		// Length differences and numeric equal prefix.
		if got := Compare("en", "abc", "ab", CollatorOptions{}); got != 1 {
			t.Fatalf("abc vs ab got %d, want 1", got)
		}
		if got := Compare("en", "ab", "abc", CollatorOptions{}); got != -1 {
			t.Fatalf("ab vs abc got %d, want -1", got)
		}
		if got := Compare("en", "item02", "item2", CollatorOptions{Numeric: true, Sensitivity: "base"}); got != 0 {
			t.Fatalf("item02 vs item2 base got %d, want 0", got)
		}
		if got := Compare("en", "item2", "item10", CollatorOptions{Numeric: true}); got != -1 {
			t.Fatalf("item2 vs item10 got %d, want -1", got)
		}
		if got := Compare("en", "item10", "item2", CollatorOptions{Numeric: true}); got != 1 {
			t.Fatalf("item10 vs item2 got %d, want 1", got)
		}
		// Case-first ordering and accent sensitivity.
		if got := Compare("en", "A", "a", CollatorOptions{CaseFirst: "upper"}); got != -1 {
			t.Fatalf("A vs a upper got %d, want -1", got)
		}
		if got := Compare("en", "a", "A", CollatorOptions{CaseFirst: "upper"}); got != 1 {
			t.Fatalf("a vs A upper got %d, want 1", got)
		}
		if got := Compare("en", "A", "a", CollatorOptions{CaseFirst: "lower"}); got != 1 {
			t.Fatalf("A vs a lower got %d, want 1", got)
		}
		if got := Compare("en", "a", "A", CollatorOptions{CaseFirst: "lower"}); got != -1 {
			t.Fatalf("a vs A lower got %d, want -1", got)
		}
		if got := Compare("en", "é", "e", CollatorOptions{Sensitivity: "accent"}); got != 1 {
			t.Fatalf("é vs e accent got %d, want 1", got)
		}
		if got := Compare("en", "e", "é", CollatorOptions{Sensitivity: "accent"}); got != -1 {
			t.Fatalf("e vs é accent got %d, want -1", got)
		}
		if got := Compare("en", "a-b", "ab", CollatorOptions{IgnorePunctuation: true}); got != 0 {
			t.Fatalf("ignore punctuation got %d, want 0", got)
		}
	})

	t.Run("segment_edge_cases", func(t *testing.T) {
		if got := Segment("en", "", GranularityWord); got != nil {
			t.Fatalf("empty text got %v, want nil", got)
		}
		if got := segmentFallback("en", "", GranularityGrapheme); got != nil {
			t.Fatalf("empty fallback got %v, want nil", got)
		}
		if got, want := Segment("en", "a\r\nb", ""), []string{"a", "\r\n", "b"}; !slices.Equal(got, want) {
			t.Fatalf("default granularity CRLF got %v, want %v", got, want)
		}
		if got, want := Segment("en", "🇺🇸👍🏽", GranularityGrapheme), []string{"🇺🇸", "👍🏽"}; !slices.Equal(got, want) {
			t.Fatalf("flag+skintone got %v, want %v", got, want)
		}
		if got, want := Segment("en", "don't\r\n3.14! ", GranularityWord), []string{"don't", "\r\n", "3.14", "!", " "}; !slices.Equal(got, want) {
			t.Fatalf("words got %v, want %v", got, want)
		}
		sentences := Segment("en", "Pi is 3.14!\" Next line\r\nFinal.", GranularitySentence)
		wantSent := []string{"Pi is 3.14!\" ", "Next line\r\n", "Final."}
		if !slices.Equal(sentences, wantSent) {
			t.Fatalf("sentences got %q, want %q", sentences, wantSent)
		}
		if got, want := Segment("en", "Wait?\nDone!", GranularitySentence), []string{"Wait?\n", "Done!"}; !slices.Equal(got, want) {
			t.Fatalf("LF sentence got %q, want %q", got, want)
		}
		if got, want := Segment("en", "One.\r\nTwo", GranularitySentence), []string{"One.\r\n", "Two"}; !slices.Equal(got, want) {
			t.Fatalf("CRLF after terminator got %q, want %q", got, want)
		}
		if got, want := Segment("en", "Line\nTail", GranularitySentence), []string{"Line\n", "Tail"}; !slices.Equal(got, want) {
			t.Fatalf("LF without terminator got %q, want %q", got, want)
		}
	})
}
