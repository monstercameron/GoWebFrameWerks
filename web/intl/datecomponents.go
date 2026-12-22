package intl

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// dateComponents is the validated form of the component fields in
// DateTimeOptions. Empty fields are unset. Both platforms format from this
// struct, so an unsupported width is dropped the same way everywhere.
type dateComponents struct {
	year, month, day, weekday DateFieldWidth
}

// The widths each field accepts, in the column order of the generated layout
// tables. Index 0 is an absent field.
var (
	numberWidths  = [...]DateFieldWidth{"", FieldNumeric, FieldTwoDigit}
	monthWidths   = [...]DateFieldWidth{"", FieldNumeric, FieldTwoDigit, FieldLong, FieldShort, FieldNarrow}
	weekdayWidths = [...]DateFieldWidth{"", FieldLong, FieldShort, FieldNarrow}
)

// components returns the component fields of o that the formatters support.
func (o DateTimeOptions) components() dateComponents {
	keep := func(w DateFieldWidth, accepted []DateFieldWidth) DateFieldWidth {
		if slices.Contains(accepted, w) {
			return w
		}
		return ""
	}
	return dateComponents{
		year:    keep(o.Year, numberWidths[:]),
		month:   keep(o.Month, monthWidths[:]),
		day:     keep(o.Day, numberWidths[:]),
		weekday: keep(o.Weekday, weekdayWidths[:]),
	}
}

// any reports whether at least one component is set. When it is, the
// component fields replace DateStyle, TimeStyle and HourCycle.
func (c dateComponents) any() bool {
	return c != dateComponents{}
}

// dateLayoutIndex locates c in the layouts of a locale: weekday, month, day and
// year, with year varying fastest.
func dateLayoutIndex(c dateComponents) int {
	i := slices.Index(weekdayWidths[:], c.weekday)
	i = i*len(monthWidths) + slices.Index(monthWidths[:], c.month)
	i = i*len(numberWidths) + slices.Index(numberWidths[:], c.day)
	return i*len(numberWidths) + slices.Index(numberWidths[:], c.year)
}

// formatComponentsFallback renders the components of c for t in locale from the
// tables in datecomponents_data.go. A tag without a table falls back through
// its parents and then to English.
func formatComponentsFallback(locale string, t time.Time, c dateComponents) string {
	pattern := datePatterns[lookupDateLayout(locale, dateLayoutIndex(c))]
	digits := profileFor(locale)

	var b strings.Builder
	b.Grow(len(pattern) + 32)
	for {
		open := strings.IndexByte(pattern, '{')
		if open < 0 {
			b.WriteString(pattern)
			return b.String()
		}
		end := open + strings.IndexByte(pattern[open:], '}')
		b.WriteString(pattern[:open])
		switch token := pattern[open+1 : end]; token {
		case "m":
			b.WriteString(digits.localizeDigits(strconv.Itoa(int(t.Month()))))
		case "mm":
			b.WriteString(digits.localizeDigits(twoDigits(int(t.Month()))))
		case "d":
			b.WriteString(digits.localizeDigits(strconv.Itoa(t.Day())))
		case "dd":
			b.WriteString(digits.localizeDigits(twoDigits(t.Day())))
		case "y":
			b.WriteString(digits.localizeDigits(strconv.Itoa(t.Year())))
		case "yy":
			b.WriteString(digits.localizeDigits(twoDigits((t.Year()%100 + 100) % 100)))
		default:
			// The generator writes only name list numbers here.
			n, _ := strconv.Atoi(token)
			list := dateNameLists[n]
			if len(list) == 7 {
				b.WriteString(list[t.Weekday()])
			} else {
				b.WriteString(list[t.Month()-1])
			}
		}
		pattern = pattern[end+1:]
	}
}

// lookupDateLayout returns the pattern number for the layout at index in the
// closest tabled tag for locale.
func lookupDateLayout(locale string, index int) uint16 {
	tag := toLowerASCII(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	for tag != "" {
		for i := range dateLocales {
			if dateLocales[i].tag == tag {
				return dateLocales[i].layouts[index]
			}
		}
		tag = tag[:max(strings.LastIndexByte(tag, '-'), 0)]
	}
	return dateLocales[0].layouts[index] // English
}

// twoDigits formats a non-negative n zero-padded to at least two digits.
func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
