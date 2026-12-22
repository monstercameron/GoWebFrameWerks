package intl

import (
	"testing"
	"time"
)

// dateComponentCase is one FormatDateTime call and the Intl output for it.
type dateComponentCase struct {
	locale string
	name   string
	opts   DateTimeOptions
	want   string
}

// dateComponentAt is the instant the component tables format: Wednesday 5 March
// 2025, 14:07:09 UTC.
var dateComponentAt = time.Date(2025, 3, 5, 14, 7, 9, 0, time.UTC)

// TestFormatDateTimeComponentsMatchNodeIntl checks each component combination
// against Intl output. Native builds run the pure-Go layouts; js/wasm builds
// format through the browser, so both sides share one expectation.
func TestFormatDateTimeComponentsMatchNodeIntl(t *testing.T) {
	for _, tables := range [][]dateComponentCase{dateComponentCasesEnEs, dateComponentCasesArabic, dateComponentCasesOther} {
		for _, tc := range tables {
			t.Run(tc.locale+" "+tc.name, func(t *testing.T) {
				if got := FormatDateTime(tc.locale, dateComponentAt, tc.opts); got != tc.want {
					t.Fatalf("FormatDateTime(%q, %+v) = %q, want %q", tc.locale, tc.opts, got, tc.want)
				}
			})
		}
	}
}

// TestFormatDateTimeComponentsBehavior covers the formats the component fields
// exist for and the rules around them. The want values are Intl's.
func TestFormatDateTimeComponentsBehavior(t *testing.T) {
	june := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	september := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	month := DateTimeOptions{Month: FieldShort, TimeZone: "UTC"}
	dayMonth := DateTimeOptions{Month: FieldShort, Day: FieldNumeric, TimeZone: "UTC"}
	monthYear := DateTimeOptions{Month: FieldLong, Year: FieldNumeric, TimeZone: "UTC"}
	tests := []struct {
		name   string
		locale string
		at     time.Time
		opts   DateTimeOptions
		want   string
	}{
		{"es month axis label", "es", june, month, "jun"},
		{"en month axis label", "en", june, month, "Jun"},
		{"es day and month", "es", june, dayMonth, "15 jun"},
		{"en day and month", "en-US", june, dayMonth, "Jun 15"},
		{"es month and year", "es", september, monthYear, "septiembre de 2026"},
		{"en month and year", "en", september, monthYear, "September 2026"},
		{"ar month and year", "ar", september, monthYear, "\u0633\u0628\u062a\u0645\u0628\u0631 2026"},
		{"region without a table uses its parent", "es_AR", june, dayMonth, "15 jun"},
		{"weekday and month without day are both kept", "en", dateComponentAt,
			DateTimeOptions{Weekday: FieldLong, Month: FieldLong, TimeZone: "UTC"}, "March Wednesday"},
		{"day and year without month are both kept", "es", dateComponentAt,
			DateTimeOptions{Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "2025 (d\u00eda: 5)"},
		{"styles are ignored beside a component", "en", june,
			DateTimeOptions{Month: FieldShort, DateStyle: "full", TimeStyle: "short", HourCycle: "h23", TimeZone: "UTC"}, "Jun"},
		{"unsupported width is unset", "en", june,
			DateTimeOptions{Month: FieldShort, Year: FieldLong, Day: "wide", TimeZone: "UTC"}, "Jun"},
		{"only unsupported widths leaves the style", "en", june,
			DateTimeOptions{Year: FieldNarrow, DateStyle: "medium", TimeZone: "UTC"}, "Jun 15, 2026"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatDateTime(tc.locale, tc.at, tc.opts); got != tc.want {
				t.Fatalf("FormatDateTime(%q, %+v) = %q, want %q", tc.locale, tc.opts, got, tc.want)
			}
		})
	}
}
