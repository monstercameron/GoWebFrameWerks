package intl

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// unitInvalidIntlBadLocale is a locale tag that Intl rejects with a RangeError.
const unitInvalidIntlBadLocale = "xx-INVALID-TAG-!!"

// TestUnitInvalidIntlInputsNeverPanic checks that invalid locale tags, unit
// names, and options return the same result on native and js/wasm instead of
// letting a JavaScript exception escape as a Go panic.
func TestUnitInvalidIntlInputsNeverPanic(t *testing.T) {
	ref := time.Date(2025, time.March, 5, 14, 7, 9, 0, time.UTC)
	tests := []struct {
		name string
		got  func() string
		want string
	}{
		{"relative_unknown_unit", func() string {
			return FormatRelativeTime("en-US", 1, RelativeTimeUnit("century"))
		}, "in 1 century"},
		{"relative_bad_locale", func() string {
			return FormatRelativeTime(unitInvalidIntlBadLocale, 2, UnitDay)
		}, "in 2 days"},
		{"number_bad_locale", func() string {
			return FormatNumber(unitInvalidIntlBadLocale, 1234.5, NumberOptions{})
		}, "1,234.5"},
		{"number_bad_style", func() string {
			return FormatNumber("en-US", 12, NumberOptions{Style: "bogus"})
		}, "12"},
		{"datetime_bad_locale", func() string {
			return FormatDateTime(unitInvalidIntlBadLocale, ref, DateTimeOptions{DateStyle: "short"})
		}, "3/5/25"},
		{"datetime_bad_hour_cycle", func() string {
			return FormatDateTime("en-US", ref, DateTimeOptions{TimeStyle: "short", HourCycle: "bogus"})
		}, "2:07 PM"},
		{"plural_bad_locale", func() string {
			return string(PluralRule(unitInvalidIntlBadLocale, 1))
		}, string(PluralOne)},
		{"ordinal_bad_locale", func() string {
			return string(OrdinalRule(unitInvalidIntlBadLocale, 2))
		}, string(PluralOther)},
		{"compare_bad_locale", func() string {
			return strconv.Itoa(Compare(unitInvalidIntlBadLocale, "a", "b", CollatorOptions{}))
		}, "-1"},
		{"segment_bad_locale", func() string {
			return strings.Join(Segment(unitInvalidIntlBadLocale, "ab", GranularityGrapheme), "|")
		}, "a|b"},
		{"list_bad_locale", func() string {
			return FormatList(unitInvalidIntlBadLocale, []string{"a", "b"}, ListConjunction, ListLong)
		}, "a and b"},
		{"compare_bad_option", func() string {
			return strconv.Itoa(Compare("en-US", "a", "b", CollatorOptions{Sensitivity: "bogus"}))
		}, "-1"},
		{"list_bad_type", func() string {
			return FormatList("en-US", []string{"a", "b"}, ListType("bogus"), ListLong)
		}, "a and b"},
		{"segment_bad_granularity", func() string {
			return strings.Join(Segment("en-US", "ab", Granularity("bogus")), "|")
		}, "a|b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panicked: %v", r)
				}
			}()
			if got := tc.got(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
