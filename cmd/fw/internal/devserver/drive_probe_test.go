package devserver

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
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

func TestConsoleErrorText(t *testing.T) {
	tests := []struct {
		name   string
		method string
		params string
		want   string
	}{
		{name: "console.error", method: "Runtime.consoleAPICalled", params: `{"type":"error","args":[{"type":"string","value":"boom"},{"type":"number","value":7}]}`, want: "console.error: boom 7"},
		{name: "console.error with an object", method: "Runtime.consoleAPICalled", params: `{"type":"error","args":[{"type":"object","description":"Error: bad\n at x"}]}`, want: "console.error: Error: bad\n at x"},
		{name: "console.log is not an error", method: "Runtime.consoleAPICalled", params: `{"type":"log","args":[{"type":"string","value":"hi"}]}`},
		{name: "uncaught exception", method: "Runtime.exceptionThrown", params: `{"exceptionDetails":{"text":"Uncaught","exception":{"description":"Error: kaput"}}}`, want: "uncaught: Error: kaput"},
		{name: "uncaught without description", method: "Runtime.exceptionThrown", params: `{"exceptionDetails":{"text":"Uncaught"}}`, want: "uncaught: Uncaught"},
		{name: "log error with url", method: "Log.entryAdded", params: `{"entry":{"level":"error","text":"Failed to load resource","url":"http://x/y.js"}}`, want: "log: Failed to load resource (http://x/y.js)"},
		{name: "log warning", method: "Log.entryAdded", params: `{"entry":{"level":"warning","text":"slow"}}`},
		{name: "other event", method: "Page.loadEventFired", params: `{}`},
		{name: "bad json", method: "Runtime.consoleAPICalled", params: `{`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := consoleErrorText(cdp.Event{Method: tc.method, Params: json.RawMessage(tc.params)})
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	long := consoleErrorText(cdp.Event{Method: "Runtime.consoleAPICalled", Params: json.RawMessage(`{"type":"error","args":[{"value":"` + strings.Repeat("x", 500) + `"}]}`)})
	if len(long) > 310 || !strings.HasSuffix(long, "...") {
		t.Errorf("long message length %d, want it clipped with an ellipsis", len(long))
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
