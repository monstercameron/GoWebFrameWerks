package perf

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateTraceAcceptsChromeShapes(t *testing.T) {
	if err := ValidateTrace([]byte(traceJSON)); err != nil {
		t.Errorf("got %v, want the Chrome-shaped trace to pass", err)
	}
}

func TestValidateTraceRejectsBrokenEvents(t *testing.T) {
	const head = `{"traceEvents":[`
	const meta = `{"name":"process_name","ph":"M","pid":1,"tid":0,"ts":0,"args":{"name":"Renderer"}}`
	tests := []struct {
		name, event, want string
	}{
		{"no name", `{"ph":"X","pid":1,"tid":1,"ts":5,"dur":1}`, "name must be a non-empty string"},
		{"unknown phase", `{"name":"a","ph":"Q","pid":1,"tid":1,"ts":5}`, `phase "Q"`},
		{"two character phase", `{"name":"a","ph":"XX","pid":1,"tid":1,"ts":5}`, `phase "XX"`},
		{"string pid", `{"name":"a","ph":"X","pid":"1","tid":1,"ts":5,"dur":1}`, "pid must be an integer"},
		{"fractional tid", `{"name":"a","ph":"X","pid":1,"tid":1.5,"ts":5,"dur":1}`, "tid must be an integer"},
		{"missing ts", `{"name":"a","ph":"X","pid":1,"tid":1,"dur":1}`, "ts must be a finite number"},
		{"negative ts", `{"name":"a","ph":"i","pid":1,"tid":1,"ts":-1}`, "ts must be a finite number"},
		{"complete without dur", `{"name":"a","ph":"X","pid":1,"tid":1,"ts":5}`, "needs dur"},
		{"negative dur", `{"name":"a","ph":"X","pid":1,"tid":1,"ts":5,"dur":-2}`, "needs dur"},
		{"async without id", `{"name":"a","cat":"blink.user_timing","ph":"b","pid":1,"tid":1,"ts":5}`, "needs id or id2"},
		{"args not an object", `{"name":"a","ph":"i","pid":1,"tid":1,"ts":5,"args":[1]}`, "args must be an object"},
		{"cat not a string", `{"name":"a","cat":3,"ph":"i","pid":1,"tid":1,"ts":5}`, "cat must be a string"},
		{"metadata without args", `{"name":"thread_name","ph":"M","pid":1,"tid":1,"ts":0}`, "needs args"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTrace([]byte(head + meta + "," + tc.event + "]}"))
			var coded *Error
			if !errors.As(err, &coded) || coded.FWCode() != CodeRecord {
				t.Fatalf("got %v, want a %s error", err, CodeRecord)
			}
			if !strings.Contains(err.Error(), "event 1") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want event 1 and %q", err, tc.want)
			}
		})
	}
}

func TestValidateTraceRejectsWrongDocuments(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"not json", `nope`, "not a JSON object"},
		{"array instead of object", `[]`, "not a JSON object"},
		{"no traceEvents", `{"metadata":{}}`, "no traceEvents array"},
		{"traceEvents not an array", `{"traceEvents":{}}`, "not a JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateTrace([]byte(tc.in)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestReadTraceRejectsInvalidTrace(t *testing.T) {
	_, err := ReadTrace(strings.NewReader(`{"traceEvents":[{"name":"a","ph":"X","pid":1,"tid":1,"ts":1}]}`))
	if err == nil || !strings.Contains(err.Error(), "needs dur") {
		t.Errorf("got %v, want the trace refused for its missing dur", err)
	}
}
