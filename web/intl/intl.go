// Package intl provides internationalization formatting and plural rules
// backed by the browser Intl API on js/wasm and a deterministic Go standard
// library fallback on native/SSR targets.
package intl

import "math"

// NumberOptions configures number formatting for FormatNumber.
type NumberOptions struct {
	Style                 string
	Currency              string
	MinimumFractionDigits int
	MaximumFractionDigits int
	DisableGrouping       bool
}

// DateTimeOptions configures date and time formatting for FormatDateTime.
//
// Year, Month, Day and Weekday select individual date components, as
// Intl.DateTimeFormat does with its component fields; the zero value leaves a
// component out. Every combination is allowed, and the locale decides the order
// and punctuation. When any component is set, DateStyle, TimeStyle and
// HourCycle are ignored (Intl rejects component fields combined with a style);
// format the time with a second call. TimeZone still applies.
//
// A width a field does not support is treated as unset: Year and Day take
// FieldNumeric or FieldTwoDigit, Weekday takes FieldShort, FieldLong or
// FieldNarrow, and Month takes all five.
//
// Native builds have component layouts for en, en-GB, es, es-MX, ar, ar-EG, de,
// fr, it, nl, pl, pt, ja, ko and zh; another tag uses its parent tag, then en,
// with the Gregorian calendar. js/wasm uses the browser's own data. For server
// and client output to match, name one of these locales and set TimeZone: an
// empty TimeZone means the zone of t natively and the viewer's zone in a browser.
type DateTimeOptions struct {
	DateStyle string
	TimeStyle string
	TimeZone  string
	HourCycle string
	Year      DateFieldWidth
	Month     DateFieldWidth
	Day       DateFieldWidth
	Weekday   DateFieldWidth
}

// DateFieldWidth is the display width of one date component in
// DateTimeOptions. The constants match the strings Intl.DateTimeFormat takes.
type DateFieldWidth string

const (
	// FieldNumeric prints the component as a number, such as 5 or 2025.
	FieldNumeric DateFieldWidth = "numeric"
	// FieldTwoDigit prints the component as a number padded to two digits, such as 05 or 25.
	FieldTwoDigit DateFieldWidth = "2-digit"
	// FieldShort prints the component as an abbreviated name, such as Mar or Wed.
	FieldShort DateFieldWidth = "short"
	// FieldLong prints the component as a full name, such as March or Wednesday.
	FieldLong DateFieldWidth = "long"
	// FieldNarrow prints the component as a one-letter name, such as M or W.
	FieldNarrow DateFieldWidth = "narrow"
)

// RelativeTimeUnit identifies a time unit for FormatRelativeTime.
type RelativeTimeUnit string

const (
	// UnitSecond formats relative time in seconds.
	UnitSecond RelativeTimeUnit = "second"
	// UnitMinute formats relative time in minutes.
	UnitMinute RelativeTimeUnit = "minute"
	// UnitHour formats relative time in hours.
	UnitHour RelativeTimeUnit = "hour"
	// UnitDay formats relative time in days.
	UnitDay RelativeTimeUnit = "day"
	// UnitWeek formats relative time in weeks.
	UnitWeek RelativeTimeUnit = "week"
	// UnitMonth formats relative time in months.
	UnitMonth RelativeTimeUnit = "month"
	// UnitQuarter formats relative time in quarters.
	UnitQuarter RelativeTimeUnit = "quarter"
	// UnitYear formats relative time in years.
	UnitYear RelativeTimeUnit = "year"
)

// PluralCategory represents a CLDR plural category returned by PluralRule.
type PluralCategory string

const (
	// PluralZero is the CLDR "zero" plural category.
	PluralZero PluralCategory = "zero"
	// PluralOne is the CLDR "one" plural category.
	PluralOne PluralCategory = "one"
	// PluralTwo is the CLDR "two" plural category.
	PluralTwo PluralCategory = "two"
	// PluralFew is the CLDR "few" plural category.
	PluralFew PluralCategory = "few"
	// PluralMany is the CLDR "many" plural category.
	PluralMany PluralCategory = "many"
	// PluralOther is the CLDR "other" plural category.
	PluralOther PluralCategory = "other"
)

// FormatCurrency formats v as a currency amount in the given locale and ISO 4217 currency code.
func FormatCurrency(locale, currency string, v float64) string {
	digits := 2
	if currency == "JPY" || currency == "KRW" {
		digits = 0
	}
	return FormatNumber(locale, v, NumberOptions{
		Style:                 "currency",
		Currency:              currency,
		MinimumFractionDigits: digits,
		MaximumFractionDigits: digits,
	})
}

func primaryLanguage(locale string) string {
	for i := 0; i < len(locale); i++ {
		if locale[i] == '-' || locale[i] == '_' {
			return toLowerASCII(locale[:i])
		}
	}
	return toLowerASCII(locale)
}

func toLowerASCII(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			if b == nil {
				b = []byte(s)
			}
			b[i] = c + ('a' - 'A')
		}
	}
	if b == nil {
		return s
	}
	return string(b)
}

func ordinalRuleFallback(locale string, n float64) PluralCategory {
	lang := primaryLanguage(locale)
	absN := math.Abs(n)
	isInt := absN == math.Trunc(absN)
	i := int64(absN)

	switch lang {
	case "en":
		if !isInt {
			return PluralOther
		}
		mod10, mod100 := i%10, i%100
		if mod10 == 1 && mod100 != 11 {
			return PluralOne
		}
		if mod10 == 2 && mod100 != 12 {
			return PluralTwo
		}
		if mod10 == 3 && mod100 != 13 {
			return PluralFew
		}
		return PluralOther
	case "fr":
		if absN == 1 {
			return PluralOne
		}
		return PluralOther
	case "de", "es", "pt", "ja", "zh", "ko", "ar":
		return PluralOther
	default:
		return PluralOther
	}
}

func regionSubtag(locale string) string {
	norm := toLowerASCII(locale)
	start := 0
	partIdx := 0
	for i := 0; i <= len(norm); i++ {
		if i < len(norm) && norm[i] != '-' && norm[i] != '_' {
			continue
		}
		sub := norm[start:i]
		start = i + 1
		if partIdx == 0 {
			partIdx++
			continue
		}
		partIdx++
		if len(sub) == 1 {
			// Extension or private-use singleton.
			break
		}
		if len(sub) == 2 && sub[0] >= 'a' && sub[0] <= 'z' && sub[1] >= 'a' && sub[1] <= 'z' {
			return sub
		}
	}
	return ""
}
