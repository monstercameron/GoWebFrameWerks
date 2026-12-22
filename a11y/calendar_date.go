package a11y

import (
	"strconv"
	"time"
)

const (
	calendarGridCells   = 42
	maxDisabledSkipDays = 366 * 4
)

// CalendarDate represents a timezone-independent Gregorian calendar date
// (year, month, day).
type CalendarDate struct {
	Year  int
	Month time.Month
	Day   int
}

// Today returns the current local calendar date.
func Today() CalendarDate {
	y, m, d := time.Now().Date()
	return CalendarDate{Year: y, Month: m, Day: d}
}

// IsZero reports whether d is the zero CalendarDate value.
func (d CalendarDate) IsZero() bool {
	return d.Year == 0 && d.Month == 0 && d.Day == 0
}

// Valid reports whether d represents a valid Gregorian calendar date.
func (d CalendarDate) Valid() bool {
	return d.Month >= time.January && d.Month <= time.December &&
		d.Day >= 1 && d.Day <= DaysInMonth(d.Year, d.Month)
}

// Equal reports whether d and other represent the same calendar date.
func (d CalendarDate) Equal(other CalendarDate) bool {
	return d.Year == other.Year && d.Month == other.Month && d.Day == other.Day
}

// Before reports whether d precedes other chronologically.
func (d CalendarDate) Before(other CalendarDate) bool {
	if d.Year != other.Year {
		return d.Year < other.Year
	}
	if d.Month != other.Month {
		return d.Month < other.Month
	}
	return d.Day < other.Day
}

// After reports whether d follows other chronologically.
func (d CalendarDate) After(other CalendarDate) bool {
	return other.Before(d)
}

// AddDays returns the calendar date n days after (or before, when negative) d.
func (d CalendarDate) AddDays(n int) CalendarDate {
	t := time.Date(d.Year, d.Month, d.Day+n, 0, 0, 0, 0, time.UTC)
	y, m, day := t.Date()
	return CalendarDate{Year: y, Month: m, Day: day}
}

// Weekday returns the day of the week for d.
func (d CalendarDate) Weekday() time.Weekday {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC).Weekday()
}

// ISO formats d as an ISO-8601 date string ("YYYY-MM-DD").
func (d CalendarDate) ISO() string {
	m := int(d.Month)
	day := d.Day
	if d.Year >= 0 && d.Year <= 9999 && m >= 0 && m <= 99 && day >= 0 && day <= 99 {
		var buf [10]byte
		buf[0] = byte('0' + (d.Year/1000)%10)
		buf[1] = byte('0' + (d.Year/100)%10)
		buf[2] = byte('0' + (d.Year/10)%10)
		buf[3] = byte('0' + d.Year%10)
		buf[4] = '-'
		buf[5] = byte('0' + (m/10)%10)
		buf[6] = byte('0' + m%10)
		buf[7] = '-'
		buf[8] = byte('0' + (day/10)%10)
		buf[9] = byte('0' + day%10)
		return string(buf[:])
	}
	var out []byte
	out = strconv.AppendInt(out, int64(d.Year), 10)
	out = append(out, '-')
	if m >= 0 && m < 10 {
		out = append(out, '0')
	}
	out = strconv.AppendInt(out, int64(m), 10)
	out = append(out, '-')
	if day >= 0 && day < 10 {
		out = append(out, '0')
	}
	out = strconv.AppendInt(out, int64(day), 10)
	return string(out)
}

// ParseISO parses a strict ISO-8601 date string ("YYYY-MM-DD") and reports
// whether it represents a valid Gregorian calendar date.
func ParseISO(s string) (CalendarDate, bool) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return CalendarDate{}, false
	}
	year, ok := parseASCIIDigits(s[0:4])
	if !ok {
		return CalendarDate{}, false
	}
	month, ok := parseASCIIDigits(s[5:7])
	if !ok {
		return CalendarDate{}, false
	}
	day, ok := parseASCIIDigits(s[8:10])
	if !ok {
		return CalendarDate{}, false
	}
	d := CalendarDate{Year: year, Month: time.Month(month), Day: day}
	if !d.Valid() {
		return CalendarDate{}, false
	}
	return d, true
}

func parseASCIIDigits(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func isLeapYear(year int) bool {
	return (year%4 == 0 && year%100 != 0) || year%400 == 0
}

// DaysInMonth returns the number of days in the given Gregorian year and month,
// or 0 if month is outside time.January..time.December.
func DaysInMonth(year int, month time.Month) int {
	switch month {
	case time.January, time.March, time.May, time.July, time.August, time.October, time.December:
		return 31
	case time.April, time.June, time.September, time.November:
		return 30
	case time.February:
		if isLeapYear(year) {
			return 29
		}
		return 28
	default:
		return 0
	}
}

func firstOfMonth(d CalendarDate) CalendarDate {
	return CalendarDate{Year: d.Year, Month: d.Month, Day: 1}
}

func addMonths(d CalendarDate, deltaMonths int) CalendarDate {
	total := d.Year*12 + int(d.Month-1) + deltaMonths
	year := total / 12
	rem := total % 12
	if rem < 0 {
		rem += 12
		year--
	}
	month := time.Month(rem + 1)
	day := d.Day
	if maxDay := DaysInMonth(year, month); day > maxDay {
		day = maxDay
	}
	return CalendarDate{Year: year, Month: month, Day: day}
}

func cloneCalendarDatePtr(p *CalendarDate) *CalendarDate {
	if p == nil || !p.Valid() {
		return nil
	}
	cp := *p
	return &cp
}

func equalCalendarDatePtr(a, b *CalendarDate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// CalendarCell describes a single day cell in a 6-week (42-cell) calendar grid.
type CalendarCell struct {
	Date     CalendarDate
	InMonth  bool
	Disabled bool
	Selected bool
	Focused  bool
	Today    bool
}
