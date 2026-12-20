//go:build js && wasm

package intl

import (
	"syscall/js"
	"testing"
	"time"
)

// unitWasmIntlOpts builds a plain JavaScript options object from string and
// integer pairs, so the direct Intl reference calls below mirror the inputs.
func unitWasmIntlOpts(pairs map[string]any) js.Value {
	obj := js.Global().Get("Object").New()
	for k, v := range pairs {
		obj.Set(k, v)
	}
	return obj
}

// unitWasmIntlDirectRelative calls Intl.RelativeTimeFormat directly, bypassing
// the package, to obtain the engine's own wording for comparison.
func unitWasmIntlDirectRelative(locale string, v float64, unit RelativeTimeUnit) string {
	rtf := js.Global().Get("Intl").Get("RelativeTimeFormat").New(locale)
	return rtf.Call("format", v, string(unit)).String()
}

// TestUnitWasmIntlRelativeTimeEngineProperties checks known units without
// hard-coding ICU wording, which differs between Node 22 and Node 26. Every
// result must equal the direct engine call, and the wording must distinguish
// past from future and singular from plural where the locale has a plural.
func TestUnitWasmIntlRelativeTimeEngineProperties(t *testing.T) {
	locales := []struct {
		locale   string
		singular bool // locale inflects 1 and 3 differently
	}{
		{"en-US", true}, {"es-ES", true}, {"fr-FR", true}, {"de-DE", true},
		{"pt-BR", true}, {"ar-SA", true}, {"ja-JP", false}, {"zh-CN", false}, {"ko-KR", false},
	}
	units := []RelativeTimeUnit{
		UnitSecond, UnitMinute, UnitHour, UnitDay,
		UnitWeek, UnitMonth, UnitQuarter, UnitYear,
	}
	for _, loc := range locales {
		for _, unit := range units {
			t.Run(loc.locale+"/"+string(unit), func(t *testing.T) {
				past1 := FormatRelativeTime(loc.locale, -1, unit)
				future1 := FormatRelativeTime(loc.locale, 1, unit)
				for _, v := range []float64{-3, -1, 1, 2} {
					got := FormatRelativeTime(loc.locale, v, unit)
					if want := unitWasmIntlDirectRelative(loc.locale, v, unit); got != want {
						t.Fatalf("FormatRelativeTime(%q, %v, %q) got %q, want %q (direct Intl)", loc.locale, v, unit, got, want)
					}
					if got == "" {
						t.Fatalf("FormatRelativeTime(%q, %v, %q) returned empty string", loc.locale, v, unit)
					}
				}
				if past1 == future1 {
					t.Fatalf("past and future wording are equal: %q", past1)
				}
				if loc.singular {
					one := FormatRelativeTime(loc.locale, 1, unit)
					three := FormatRelativeTime(loc.locale, 3, unit)
					if one == three {
						t.Fatalf("singular and plural wording are equal: %q", one)
					}
				}
			})
		}
	}
}

// TestUnitWasmIntlNativeFallbackRowsMatchEngine checks the rows that the native
// table pins exactly but whose wording the browser formats itself. Each must
// equal the direct Intl call for the same inputs.
func TestUnitWasmIntlNativeFallbackRowsMatchEngine(t *testing.T) {
	t.Run("number_currency_unknown_code", func(t *testing.T) {
		opts := unitWasmIntlOpts(map[string]any{
			"style": "currency", "currency": "CHF",
			"minimumFractionDigits": 2, "maximumFractionDigits": 2,
		})
		want := js.Global().Get("Intl").Get("NumberFormat").New("en-US", opts).Call("format", 12).String()
		got := FormatNumber("en-US", 12, NumberOptions{
			Style: "currency", Currency: "CHF", MinimumFractionDigits: 2, MaximumFractionDigits: 2,
		})
		if got != want {
			t.Fatalf("got %q, want %q (direct Intl)", got, want)
		}
	})
	t.Run("number_fr_grouping", func(t *testing.T) {
		opts := unitWasmIntlOpts(map[string]any{"minimumFractionDigits": 2, "maximumFractionDigits": 2})
		want := js.Global().Get("Intl").Get("NumberFormat").New("fr-FR", opts).Call("format", 1234.5).String()
		got := FormatNumber("fr-FR", 1234.5, NumberOptions{MinimumFractionDigits: 2, MaximumFractionDigits: 2})
		if got != want {
			t.Fatalf("got %q, want %q (direct Intl)", got, want)
		}
	})
	t.Run("datetime_full_time_matches_engine", func(t *testing.T) {
		ref := time.Date(2025, time.March, 5, 14, 7, 9, 0, time.UTC)
		opts := unitWasmIntlOpts(map[string]any{"dateStyle": "full", "timeStyle": "short"})
		date := js.Global().Get("Date").New(float64(ref.UnixMilli()))
		want := js.Global().Get("Intl").Get("DateTimeFormat").New("ja-JP", opts).Call("format", date).String()
		got := FormatDateTime("ja-JP", ref, DateTimeOptions{DateStyle: "full", TimeStyle: "short"})
		if got != want {
			t.Fatalf("got %q, want %q (direct Intl)", got, want)
		}
	})
}

// TestUnitWasmIntlCachedFormattersKeepTheirOptions checks that the formatters
// the package keeps for reuse are keyed by locale and options: the same call
// gives the same text again, and a call that differs in either gets its own
// formatter, never another one's.
func TestUnitWasmIntlCachedFormattersKeepTheirOptions(t *testing.T) {
	usd := NumberOptions{Style: "currency", Currency: "USD"}
	eur := NumberOptions{Style: "currency", Currency: "EUR"}
	first := FormatNumber("en", 1234.5, usd)
	for i := 0; i < 3; i++ {
		if got := FormatNumber("en", 1234.5, usd); got != first {
			t.Fatalf("repeat %d got %q, want %q", i, got, first)
		}
	}
	if got := FormatNumber("en", 1234.5, eur); got == first {
		t.Errorf("got %q for EUR, the same as USD %q: the formatter was shared across options", got, first)
	}
	if got := FormatNumber("de", 1234.5, usd); got == first {
		t.Errorf("got %q for de, the same as en %q: the formatter was shared across locales", got, first)
	}
	if got, want := PluralRule("en", 1), PluralCategory("one"); got != want {
		t.Errorf("PluralRule(en, 1) got %q, want %q", got, want)
	}
	if got, want := PluralRule("en", 2), PluralCategory("other"); got != want {
		t.Errorf("PluralRule(en, 2) got %q, want %q after the rule for 1", got, want)
	}
	opts := DateTimeOptions{TimeStyle: "short", TimeZone: "UTC"}
	at := time.Date(2026, 12, 19, 14, 5, 0, 0, time.UTC)
	if a, b := FormatDateTime("en", at, opts), FormatDateTime("en", at.Add(time.Hour), opts); a == b {
		t.Errorf("got %q for two different hours, want them to differ", a)
	}
	// An invalid locale throws in the constructor: it must fall back every time and never be cached.
	for i := 0; i < 2; i++ {
		if got := FormatNumber("not a locale!", 1.5, NumberOptions{}); got == "" {
			t.Errorf("repeat %d: got an empty result for an invalid locale, want the fallback's", i)
		}
	}
}
