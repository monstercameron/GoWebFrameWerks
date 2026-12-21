package devserver

import (
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

func row(kind, target, detail string) []string { return []string{kind, target, detail} }

func TestNewCausalEvents(t *testing.T) {
	a, b, c, d := row("signal.set", "a", "1"), row("dom.update", "b", "2"), row("effect.run", "c", "3"), row("signal.set", "d", "4")
	ev := func(r []string) mcpserver.CausalEvent {
		return mcpserver.CausalEvent{Kind: r[0], Target: r[1], Detail: r[2]}
	}
	tests := []struct {
		name          string
		before, after [][]string
		want          []mcpserver.CausalEvent
	}{
		{name: "nothing before", after: [][]string{a, b}, want: []mcpserver.CausalEvent{ev(a), ev(b)}},
		{name: "appended", before: [][]string{a}, after: [][]string{a, b, c}, want: []mcpserver.CausalEvent{ev(b), ev(c)}},
		{name: "unchanged", before: [][]string{a, b}, after: [][]string{a, b}},
		{name: "ring dropped the oldest", before: [][]string{a, b, c}, after: [][]string{b, c, d}, want: []mcpserver.CausalEvent{ev(d)}},
		{name: "ring replaced entirely", before: [][]string{a, b}, after: [][]string{c, d}, want: []mcpserver.CausalEvent{ev(c), ev(d)}},
		{name: "no devtools", before: nil, after: nil},
		{name: "malformed row is skipped", before: nil, after: [][]string{{"x"}, a}, want: []mcpserver.CausalEvent{ev(a)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := newCausalEvents(tc.before, tc.after)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestConsoleErrorText covers the step line built from a telemetry entry; the
// telemetry package tests how protocol events become entries.
func TestConsoleErrorText(t *testing.T) {
	entry := func(level, kind, text, url string) telemetry.ConsoleEntry {
		return telemetry.ConsoleEntry{Level: level, Kind: kind, Text: text, URL: url}
	}
	tests := []struct {
		name string
		in   telemetry.ConsoleEntry
		want string
	}{
		{name: "console.error", in: entry("error", telemetry.KindConsole, "boom 7", "http://x/app.js"), want: "console.error: boom 7"},
		{name: "console.log is not an error", in: entry("log", telemetry.KindConsole, "hi", "")},
		{name: "uncaught exception", in: entry("error", telemetry.KindException, "Error: kaput", ""), want: "uncaught: Error: kaput"},
		{name: "uncaught without description", in: entry("error", telemetry.KindException, "Uncaught", ""), want: "uncaught: Uncaught"},
		{name: "rejection", in: entry("error", telemetry.KindRejection, "Uncaught (in promise) nope", ""), want: "uncaught: (in promise) nope"},
		{name: "log error with url", in: entry("error", telemetry.KindLog, "Failed to load resource", "http://x/y.js"), want: "log: Failed to load resource (http://x/y.js)"},
		{name: "log error without url", in: entry("error", telemetry.KindLog, "blocked", ""), want: "log: blocked"},
		{name: "log warning", in: entry("warn", telemetry.KindLog, "slow", "")},
		{name: "audit issue repeats the log", in: entry("error", telemetry.KindIssue, "CSP issue", "")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := consoleErrorText(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	long := consoleErrorText(entry("error", telemetry.KindConsole, strings.Repeat("x", 500), ""))
	if len(long) > 310 || !strings.HasSuffix(long, "\u2026") {
		t.Errorf("got length %d, want at most 310 bytes ending in an ellipsis", len(long))
	}
}

func TestMouseButton(t *testing.T) {
	tests := []struct {
		in       string
		wantName string
		wantMask int
		wantErr  bool
	}{
		{"", "left", 1, false}, {"left", "left", 1, false}, {"Right", "right", 2, false}, {"middle", "middle", 4, false}, {"back", "", 0, true},
	}
	for _, tc := range tests {
		name, mask, err := mouseButton(tc.in)
		if name != tc.wantName || mask != tc.wantMask || (err != nil) != tc.wantErr {
			t.Errorf("mouseButton(%q) = %q, %d, %v; want %q, %d, error %v", tc.in, name, mask, err, tc.wantName, tc.wantMask, tc.wantErr)
		}
	}
}

func TestLinePoints(t *testing.T) {
	got := linePoints(0, 0, 10, 20, 4)
	want := [][2]float64{{2.5, 5}, {5, 10}, {7.5, 15}, {10, 20}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for in, want := range map[int]int{0: 10, -3: 10, 5: 5, 999: 200} {
		if got := stepsOr(in, 10); got != want {
			t.Errorf("stepsOr(%d, 10) = %d, want %d", in, got, want)
		}
	}
}
