package intl

import (
	"testing"
	"time"
)

// dateZoneCase formats a fixed instant in another time zone. The instant is
// 2025-03-05T23:30Z, which is still 5 March in UTC and Los Angeles, 6 March in
// Tokyo and in Kiritimati (UTC+14), so the zone changes the printed date.
type dateZoneCase struct {
	locale string
	name   string
	opts   DateTimeOptions
	want   string
}

// dateZoneInstant is the instant the zone table formats.
var dateZoneInstant = time.Date(2025, 3, 5, 23, 30, 0, 0, time.UTC)

// dateZoneCases
var dateZoneCases = []dateZoneCase{
	{"en", "tz Pacific/Kiritimati M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "March 6, 2025"},
	{"en", "tz Pacific/Kiritimati W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "Thursday, March 6, 2025"},
	{"en", "tz Pacific/Kiritimati M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "3/6"},
	{"en", "tz Pacific/Kiritimati Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "2025"},
	{"en", "tz America/Los_Angeles M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "March 5, 2025"},
	{"en", "tz America/Los_Angeles W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "Wednesday, March 5, 2025"},
	{"en", "tz America/Los_Angeles M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "America/Los_Angeles"}, "3/5"},
	{"en", "tz America/Los_Angeles Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "2025"},
	{"en", "tz Asia/Tokyo M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "March 6, 2025"},
	{"en", "tz Asia/Tokyo W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "Thursday, March 6, 2025"},
	{"en", "tz Asia/Tokyo M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Asia/Tokyo"}, "3/6"},
	{"en", "tz Asia/Tokyo Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "2025"},
	{"en", "tz UTC M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "March 5, 2025"},
	{"en", "tz UTC W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "Wednesday, March 5, 2025"},
	{"en", "tz UTC M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "UTC"}, "3/5"},
	{"en", "tz UTC Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "UTC"}, "2025"},
	{"es", "tz Pacific/Kiritimati M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "6 de marzo de 2025"},
	{"es", "tz Pacific/Kiritimati W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "jueves, 6 de marzo de 2025"},
	{"es", "tz Pacific/Kiritimati M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "6/3"},
	{"es", "tz Pacific/Kiritimati Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "2025"},
	{"es", "tz America/Los_Angeles M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "5 de marzo de 2025"},
	{"es", "tz America/Los_Angeles W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "mi\u00e9rcoles, 5 de marzo de 2025"},
	{"es", "tz America/Los_Angeles M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "America/Los_Angeles"}, "5/3"},
	{"es", "tz America/Los_Angeles Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "2025"},
	{"es", "tz Asia/Tokyo M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "6 de marzo de 2025"},
	{"es", "tz Asia/Tokyo W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "jueves, 6 de marzo de 2025"},
	{"es", "tz Asia/Tokyo M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Asia/Tokyo"}, "6/3"},
	{"es", "tz Asia/Tokyo Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "2025"},
	{"es", "tz UTC M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "5 de marzo de 2025"},
	{"es", "tz UTC W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "mi\u00e9rcoles, 5 de marzo de 2025"},
	{"es", "tz UTC M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "UTC"}, "5/3"},
	{"es", "tz UTC Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "UTC"}, "2025"},
	{"ar", "tz Pacific/Kiritimati M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "6 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz Pacific/Kiritimati W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "\u0627\u0644\u062e\u0645\u064a\u0633\u060c 6 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz Pacific/Kiritimati M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "6\u200f/3"},
	{"ar", "tz Pacific/Kiritimati Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "2025"},
	{"ar", "tz America/Los_Angeles M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "5 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz America/Los_Angeles W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "\u0627\u0644\u0623\u0631\u0628\u0639\u0627\u0621\u060c 5 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz America/Los_Angeles M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "America/Los_Angeles"}, "5\u200f/3"},
	{"ar", "tz America/Los_Angeles Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "2025"},
	{"ar", "tz Asia/Tokyo M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "6 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz Asia/Tokyo W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "\u0627\u0644\u062e\u0645\u064a\u0633\u060c 6 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz Asia/Tokyo M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Asia/Tokyo"}, "6\u200f/3"},
	{"ar", "tz Asia/Tokyo Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "2025"},
	{"ar", "tz UTC M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "5 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz UTC W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "\u0627\u0644\u0623\u0631\u0628\u0639\u0627\u0621\u060c 5 \u0645\u0627\u0631\u0633 2025"},
	{"ar", "tz UTC M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "UTC"}, "5\u200f/3"},
	{"ar", "tz UTC Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "UTC"}, "2025"},
	{"ar-EG", "tz Pacific/Kiritimati M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "\u0666 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz Pacific/Kiritimati W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "\u0627\u0644\u062e\u0645\u064a\u0633\u060c \u0666 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz Pacific/Kiritimati M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "\u0666\u200f/\u0663"},
	{"ar-EG", "tz Pacific/Kiritimati Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "\u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz America/Los_Angeles M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "\u0665 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz America/Los_Angeles W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "\u0627\u0644\u0623\u0631\u0628\u0639\u0627\u0621\u060c \u0665 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz America/Los_Angeles M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "America/Los_Angeles"}, "\u0665\u200f/\u0663"},
	{"ar-EG", "tz America/Los_Angeles Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "\u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz Asia/Tokyo M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "\u0666 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz Asia/Tokyo W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "\u0627\u0644\u062e\u0645\u064a\u0633\u060c \u0666 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz Asia/Tokyo M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Asia/Tokyo"}, "\u0666\u200f/\u0663"},
	{"ar-EG", "tz Asia/Tokyo Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "\u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz UTC M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "\u0665 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz UTC W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "\u0627\u0644\u0623\u0631\u0628\u0639\u0627\u0621\u060c \u0665 \u0645\u0627\u0631\u0633 \u0662\u0660\u0662\u0665"},
	{"ar-EG", "tz UTC M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "UTC"}, "\u0665\u200f/\u0663"},
	{"ar-EG", "tz UTC Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "UTC"}, "\u0662\u0660\u0662\u0665"},
	{"ja", "tz Pacific/Kiritimati M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "2025\u5e743\u67086\u65e5"},
	{"ja", "tz Pacific/Kiritimati W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "2025\u5e743\u67086\u65e5\u6728\u66dc\u65e5"},
	{"ja", "tz Pacific/Kiritimati M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "3/6"},
	{"ja", "tz Pacific/Kiritimati Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "2025\u5e74"},
	{"ja", "tz America/Los_Angeles M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "2025\u5e743\u67085\u65e5"},
	{"ja", "tz America/Los_Angeles W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "2025\u5e743\u67085\u65e5\u6c34\u66dc\u65e5"},
	{"ja", "tz America/Los_Angeles M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "America/Los_Angeles"}, "3/5"},
	{"ja", "tz America/Los_Angeles Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "2025\u5e74"},
	{"ja", "tz Asia/Tokyo M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "2025\u5e743\u67086\u65e5"},
	{"ja", "tz Asia/Tokyo W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "2025\u5e743\u67086\u65e5\u6728\u66dc\u65e5"},
	{"ja", "tz Asia/Tokyo M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Asia/Tokyo"}, "3/6"},
	{"ja", "tz Asia/Tokyo Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "2025\u5e74"},
	{"ja", "tz UTC M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "2025\u5e743\u67085\u65e5"},
	{"ja", "tz UTC W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "2025\u5e743\u67085\u65e5\u6c34\u66dc\u65e5"},
	{"ja", "tz UTC M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "UTC"}, "3/5"},
	{"ja", "tz UTC Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "UTC"}, "2025\u5e74"},
	{"de", "tz Pacific/Kiritimati M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "6. M\u00e4rz 2025"},
	{"de", "tz Pacific/Kiritimati W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "Donnerstag, 6. M\u00e4rz 2025"},
	{"de", "tz Pacific/Kiritimati M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "6.3."},
	{"de", "tz Pacific/Kiritimati Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Pacific/Kiritimati"}, "2025"},
	{"de", "tz America/Los_Angeles M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "5. M\u00e4rz 2025"},
	{"de", "tz America/Los_Angeles W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "Mittwoch, 5. M\u00e4rz 2025"},
	{"de", "tz America/Los_Angeles M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "America/Los_Angeles"}, "5.3."},
	{"de", "tz America/Los_Angeles Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "America/Los_Angeles"}, "2025"},
	{"de", "tz Asia/Tokyo M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "6. M\u00e4rz 2025"},
	{"de", "tz Asia/Tokyo W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "Donnerstag, 6. M\u00e4rz 2025"},
	{"de", "tz Asia/Tokyo M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "Asia/Tokyo"}, "6.3."},
	{"de", "tz Asia/Tokyo Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "Asia/Tokyo"}, "2025"},
	{"de", "tz UTC M=long D=numeric Y=numeric", DateTimeOptions{Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "5. M\u00e4rz 2025"},
	{"de", "tz UTC W=long M=long D=numeric Y=numeric", DateTimeOptions{Weekday: FieldLong, Month: FieldLong, Day: FieldNumeric, Year: FieldNumeric, TimeZone: "UTC"}, "Mittwoch, 5. M\u00e4rz 2025"},
	{"de", "tz UTC M=numeric D=numeric", DateTimeOptions{Month: FieldNumeric, Day: FieldNumeric, TimeZone: "UTC"}, "5.3."},
	{"de", "tz UTC Y=numeric", DateTimeOptions{Year: FieldNumeric, TimeZone: "UTC"}, "2025"},
}

// TestFormatDateTimeZoneMatchNodeIntl checks that the time zone moves the date
// the same way Intl does.
func TestFormatDateTimeZoneMatchNodeIntl(t *testing.T) {
	for _, tc := range dateZoneCases {
		t.Run(tc.locale+" "+tc.name, func(t *testing.T) {
			if got := FormatDateTime(tc.locale, dateZoneInstant, tc.opts); got != tc.want {
				t.Fatalf("FormatDateTime(%q, %+v) = %q, want %q", tc.locale, tc.opts, got, tc.want)
			}
		})
	}
}
