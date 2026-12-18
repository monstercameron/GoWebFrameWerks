//go:build !js || !wasm

package intl

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// FormatNumber formats v according to locale and opts using a deterministic
// SSR/native fallback.
func FormatNumber(locale string, v float64, opts NumberOptions) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "∞"
	}
	if math.IsInf(v, -1) {
		return "-∞"
	}

	val := v
	if opts.Style == "percent" {
		val *= 100
	}

	neg := val < 0
	if neg {
		val = -val
	}

	minFrac := opts.MinimumFractionDigits
	maxFrac := opts.MaximumFractionDigits
	autoTrim := false
	if minFrac == 0 && maxFrac == 0 {
		maxFrac = 3
		autoTrim = true
	}
	if maxFrac < minFrac {
		maxFrac = minFrac
	}

	raw := strconv.FormatFloat(val, 'f', maxFrac, 64)
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	if autoTrim && hasDot {
		fracPart = strings.TrimRight(fracPart, "0")
	}
	if len(fracPart) < minFrac {
		fracPart += strings.Repeat("0", minFrac-len(fracPart))
	}

	groupSep, decSep := numberSeparators(locale)
	if !opts.DisableGrouping {
		intPart = insertGrouping(intPart, groupSep)
	}

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	if opts.Style == "currency" && opts.Currency != "" {
		b.WriteString(currencyPrefix(opts.Currency))
	}
	b.WriteString(intPart)
	if fracPart != "" {
		b.WriteString(decSep)
		b.WriteString(fracPart)
	}
	if opts.Style == "percent" {
		b.WriteByte('%')
	}
	return b.String()
}

// FormatDateTime formats t according to locale and opts using a deterministic
// SSR/native fallback.
func FormatDateTime(_ string, t time.Time, opts DateTimeOptions) string {
	if opts.TimeZone != "" {
		if loc, err := time.LoadLocation(opts.TimeZone); err == nil {
			t = t.In(loc)
		}
	}

	dateLayout := dateStyleLayout(opts.DateStyle)
	timeLayout := timeStyleLayout(opts.TimeStyle, opts.HourCycle)

	switch {
	case dateLayout != "" && timeLayout != "":
		return t.Format(dateLayout + ", " + timeLayout)
	case dateLayout != "":
		return t.Format(dateLayout)
	case timeLayout != "":
		return t.Format(timeLayout)
	default:
		return t.Format("2006-01-02")
	}
}

// FormatRelativeTime formats a relative time value and unit using a
// deterministic English SSR/native fallback.
func FormatRelativeTime(_ string, value float64, unit RelativeTimeUnit) string {
	if unit == "" {
		unit = UnitSecond
	}
	if value == 0 {
		return "in 0 " + string(unit) + "s"
	}
	absVal := math.Abs(value)
	numStr := strconv.FormatFloat(absVal, 'f', -1, 64)
	unitStr := string(unit)
	if absVal != 1 {
		unitStr += "s"
	}
	if value > 0 {
		return "in " + numStr + " " + unitStr
	}
	return numStr + " " + unitStr + " ago"
}

// PluralRule returns the CLDR plural category for n in the given locale.
func PluralRule(locale string, n float64) PluralCategory {
	lang := primaryLanguage(locale)
	absN := math.Abs(n)
	isInt := absN == math.Trunc(absN)
	i := int64(absN)

	switch lang {
	case "fr":
		if absN == 0 || absN == 1 {
			return PluralOne
		}
		return PluralOther
	case "ru", "uk":
		if !isInt {
			return PluralOther
		}
		mod10, mod100 := i%10, i%100
		if mod10 == 1 && mod100 != 11 {
			return PluralOne
		}
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return PluralFew
		}
		return PluralMany
	case "pl":
		if !isInt {
			return PluralOther
		}
		if i == 1 {
			return PluralOne
		}
		mod10, mod100 := i%10, i%100
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return PluralFew
		}
		return PluralMany
	case "ar":
		if absN == 0 {
			return PluralZero
		}
		if absN == 1 {
			return PluralOne
		}
		if absN == 2 {
			return PluralTwo
		}
		if isInt {
			mod100 := i % 100
			if mod100 >= 3 && mod100 <= 10 {
				return PluralFew
			}
			if mod100 >= 11 && mod100 <= 99 {
				return PluralMany
			}
		}
		return PluralOther
	case "ja", "zh", "ko", "vi", "th":
		return PluralOther
	default:
		if absN == 1 {
			return PluralOne
		}
		return PluralOther
	}
}

func numberSeparators(locale string) (group, dec string) {
	switch primaryLanguage(locale) {
	case "de", "es", "it", "nl", "pt":
		return ".", ","
	case "fr":
		return " ", ","
	default:
		return ",", "."
	}
}

func insertGrouping(s, sep string) string {
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(s[:rem])
	for i := rem; i < len(s); i += 3 {
		b.WriteString(sep)
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func currencyPrefix(code string) string {
	switch code {
	case "USD":
		return "$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "JPY":
		return "¥"
	default:
		return code + " "
	}
}

func dateStyleLayout(style string) string {
	switch style {
	case "full":
		return "Monday, January 2, 2006"
	case "long":
		return "January 2, 2006"
	case "medium":
		return "Jan 2, 2006"
	case "short":
		return "1/2/06"
	default:
		return ""
	}
}

func timeStyleLayout(style, hourCycle string) string {
	h24 := hourCycle == "h23" || hourCycle == "h24"
	switch style {
	case "full":
		if h24 {
			return "15:04:05 MST"
		}
		return "3:04:05 PM MST"
	case "long":
		if h24 {
			return "15:04:05 MST"
		}
		return "3:04:05 PM MST"
	case "medium":
		if h24 {
			return "15:04:05"
		}
		return "3:04:05 PM"
	case "short":
		if h24 {
			return "15:04"
		}
		return "3:04 PM"
	default:
		return ""
	}
}
