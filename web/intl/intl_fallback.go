package intl

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// formatNumberFallback formats v according to locale and opts using a
// deterministic pure-Go fallback that does not depend on any JavaScript engine.
func formatNumberFallback(locale string, v float64, opts NumberOptions) string {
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

	minFrac, maxFrac := fractionDigits(opts)
	intPart, fracPart := roundHalfExpand(val, maxFrac)
	// Intl.NumberFormat shows at most maxFrac digits and drops trailing zeros
	// down to minFrac; the server must print the same text or hydration
	// sees a different node.
	for len(fracPart) > minFrac && strings.HasSuffix(fracPart, "0") {
		fracPart = fracPart[:len(fracPart)-1]
	}

	p := profileFor(locale)
	if !opts.DisableGrouping {
		intPart = p.groupDigits(intPart)
	}
	num := p.localizeDigits(intPart)
	if fracPart != "" {
		num += p.decimal + p.localizeDigits(fracPart)
	}

	switch {
	case opts.Style == "currency" && opts.Currency != "":
		tmpl := p.curPos
		if neg {
			tmpl = p.curNeg
		}
		amount := num
		if p.curDecimal != "" && fracPart != "" {
			amount = p.localizeDigits(intPart) + p.curDecimal + p.localizeDigits(fracPart)
		}
		return p.expandCurrency(tmpl, p.symbol(strings.ToUpper(opts.Currency)), amount, p.minus)
	case opts.Style == "percent":
		s := num + p.pctSep + p.pctSign + p.pctTail
		if neg {
			return p.minus + s
		}
		return s
	default:
		if neg {
			return p.minus + num
		}
		return num
	}
}

// formatDateTimeFallback formats t according to locale and opts using a
// deterministic locale-aware pure-Go fallback matching browser Intl.DateTimeFormat orders
// and localized month/weekday names.
func formatDateTimeFallback(locale string, t time.Time, opts DateTimeOptions) string {
	if opts.TimeZone != "" {
		if loc, err := time.LoadLocation(opts.TimeZone); err == nil {
			t = t.In(loc)
		}
	}
	if c := opts.components(); c.any() {
		return formatComponentsFallback(locale, t, c)
	}

	lang := primaryLanguage(locale)
	dateStr := formatLocalizedDate(lang, regionSubtag(locale), t, opts.DateStyle)
	timeLayout := timeStyleLayout(lang, opts.TimeStyle, opts.HourCycle)

	switch {
	case dateStr != "" && timeLayout != "":
		sep := ", "
		if lang == "ja" || lang == "zh" || lang == "ko" {
			sep = " "
		}
		return dateStr + sep + t.Format(timeLayout)
	case dateStr != "":
		return dateStr
	case timeLayout != "":
		return t.Format(timeLayout)
	default:
		return t.Format("2006-01-02")
	}
}

// formatRelativeTimeFallback formats a relative time value and unit using a
// deterministic locale-aware pure-Go fallback. Unknown units are rendered as the
// raw unit string, which is the contract both platforms share.
func formatRelativeTimeFallback(locale string, value float64, unit RelativeTimeUnit) string {
	if unit == "" {
		unit = UnitSecond
	}
	absVal := math.Abs(value)
	numStr := strconv.FormatFloat(absVal, 'f', -1, 64)
	if value == 0 {
		numStr = "0"
	}
	future := value >= 0
	lang := primaryLanguage(locale)

	switch lang {
	case "es":
		u := relativeUnitES(unit, absVal != 1)
		if future {
			return "en " + numStr + " " + u
		}
		return "hace " + numStr + " " + u
	case "fr":
		u := relativeUnitFR(unit, pluralRuleFallback("fr", absVal) != PluralOne)
		if future {
			return "dans " + numStr + " " + u
		}
		return "il y a " + numStr + " " + u
	case "de":
		u := relativeUnitDE(unit, absVal != 1)
		if future {
			return "in " + numStr + " " + u
		}
		return "vor " + numStr + " " + u
	case "pt":
		u := relativeUnitPT(unit, absVal != 1)
		if future {
			return "em " + numStr + " " + u
		}
		return "há " + numStr + " " + u
	case "ja":
		u := relativeUnitJA(unit)
		if future {
			return numStr + u + "後"
		}
		return numStr + u + "前"
	case "zh":
		u := relativeUnitZH(unit)
		if future {
			return numStr + u + "后"
		}
		return numStr + u + "前"
	case "ko":
		u := relativeUnitKO(unit)
		if future {
			return numStr + u + " 후"
		}
		return numStr + u + " 전"
	case "ar":
		u := relativeUnitAR(unit, pluralRuleFallback("ar", absVal))
		if future {
			return "خلال " + numStr + " " + u
		}
		return "قبل " + numStr + " " + u
	default:
		unitStr := string(unit)
		if absVal != 1 {
			unitStr += "s"
		}
		if future {
			return "in " + numStr + " " + unitStr
		}
		return numStr + " " + unitStr + " ago"
	}
}

// pluralRuleFallback returns the CLDR plural category for n in the given locale.
func pluralRuleFallback(locale string, n float64) PluralCategory {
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
