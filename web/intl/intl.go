// Package intl provides internationalization formatting and plural rules
// backed by the browser Intl API on js/wasm and a deterministic Go standard
// library fallback on native/SSR targets.
package intl

// NumberOptions configures number formatting for FormatNumber.
type NumberOptions struct {
	Style                 string
	Currency              string
	MinimumFractionDigits int
	MaximumFractionDigits int
	DisableGrouping       bool
}

// DateTimeOptions configures date and time formatting for FormatDateTime.
type DateTimeOptions struct {
	DateStyle string
	TimeStyle string
	TimeZone  string
	HourCycle string
}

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
