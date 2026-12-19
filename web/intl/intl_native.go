//go:build !js || !wasm

package intl

import "time"

// FormatNumber formats v according to locale and opts using the deterministic
// pure-Go fallback, because the native build has no JavaScript Intl engine.
func FormatNumber(locale string, v float64, opts NumberOptions) string {
	return formatNumberFallback(locale, v, opts)
}

// FormatDateTime formats t according to locale and opts using the deterministic
// pure-Go fallback.
func FormatDateTime(locale string, t time.Time, opts DateTimeOptions) string {
	return formatDateTimeFallback(locale, t, opts)
}

// FormatRelativeTime formats value and unit using the deterministic pure-Go
// fallback. Unknown units are rendered as the raw unit string.
func FormatRelativeTime(locale string, value float64, unit RelativeTimeUnit) string {
	return formatRelativeTimeFallback(locale, value, unit)
}

// PluralRule returns the CLDR plural category for n using the pure-Go rules.
func PluralRule(locale string, n float64) PluralCategory {
	return pluralRuleFallback(locale, n)
}

// OrdinalRule returns the CLDR ordinal plural category for n using the pure-Go rules.
func OrdinalRule(locale string, n float64) PluralCategory {
	return ordinalRuleFallback(locale, n)
}
