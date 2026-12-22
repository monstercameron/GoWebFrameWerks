//go:build js && wasm

package intl

import (
	"testing"
	"time"
)

// TestFormatDateTimeComponentsServerClientParity compares the pure-Go layouts a
// server renders with what the client's Intl prints, for every tabled locale
// and every component combination. A failure after a Node or ICU update means
// testdata/gen_datecomponents.mjs has to be run again.
func TestFormatDateTimeComponentsServerClientParity(t *testing.T) {
	instants := []time.Time{
		time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2005, 5, 8, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 21, 23, 59, 59, 0, time.UTC),
		time.Date(2100, 12, 31, 12, 0, 0, 0, time.UTC),
	}
	for _, loc := range dateLocales {
		t.Run(loc.tag, func(t *testing.T) {
			for _, weekday := range weekdayWidths {
				for _, month := range monthWidths {
					for _, day := range numberWidths {
						for _, year := range numberWidths {
							opts := DateTimeOptions{Weekday: weekday, Month: month, Day: day, Year: year, TimeZone: "UTC"}
							if !opts.components().any() {
								continue
							}
							for _, at := range instants {
								server := formatDateTimeFallback(loc.tag, at, opts)
								// formatDateTimeJS, not FormatDateTime: its native fallback
								// must not stand in for the browser here.
								client, ok := formatDateTimeJS(loc.tag, at, opts)
								if !ok || server != client {
									t.Fatalf("%+v at %s: server %q, client %q", opts, at.Format(time.DateOnly), server, client)
								}
							}
						}
					}
				}
			}
		})
	}
}
