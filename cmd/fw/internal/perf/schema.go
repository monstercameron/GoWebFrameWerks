package perf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
)

// tracePhases are the event phases of the Trace Event Format that Chrome
// writes and its Performance panel reads.
const tracePhases = "BEXIiCbneSTpFstfPMNODRc()"

// asyncPhases need an id or id2 that ties their begin, step and end together.
const asyncPhases = "bneSTpFstf"

// ValidateTrace checks a trace against the Trace Event Format that Chrome's
// Performance panel opens: an object whose traceEvents array holds events with
// a name, a known phase, a finite timestamp and integer process and thread IDs.
// Complete events need a duration, and asynchronous events an id. It reports
// the first event that breaks a rule, by index.
func ValidateTrace(raw []byte) error {
	var doc struct {
		TraceEvents *[]map[string]json.RawMessage `json:"traceEvents"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return traceError("the trace is not a JSON object", err)
	}
	if doc.TraceEvents == nil {
		return traceError("the trace has no traceEvents array", nil)
	}
	for i, ev := range *doc.TraceEvents {
		if err := validateEvent(ev); err != nil {
			return traceError(fmt.Sprintf("event %d: %v", i, err), nil)
		}
	}
	return nil
}

func validateEvent(ev map[string]json.RawMessage) error {
	var name, ph string
	if err := field(ev, "name", &name); err != nil || name == "" {
		return fmt.Errorf("name must be a non-empty string")
	}
	if err := field(ev, "ph", &ph); err != nil || len(ph) != 1 || !strings.Contains(tracePhases, ph) {
		return fmt.Errorf("%s has phase %q, want one of the Trace Event Format phases", name, ph)
	}
	if _, ok := ev["cat"]; ok && field(ev, "cat", new(string)) != nil {
		return fmt.Errorf("%s: cat must be a string", name)
	}
	var pid, tid float64
	if err := field(ev, "pid", &pid); err != nil || !isInt(pid) {
		return fmt.Errorf("%s: pid must be an integer", name)
	}
	if err := field(ev, "tid", &tid); err != nil || !isInt(tid) {
		return fmt.Errorf("%s: tid must be an integer", name)
	}
	if ph != "M" {
		var ts float64
		if err := field(ev, "ts", &ts); err != nil || math.IsNaN(ts) || math.IsInf(ts, 0) || ts < 0 {
			return fmt.Errorf("%s: ts must be a finite number of microseconds", name)
		}
	}
	if ph == "X" {
		var dur float64
		if err := field(ev, "dur", &dur); err != nil || dur < 0 {
			return fmt.Errorf("%s: a complete event needs dur, a number of microseconds", name)
		}
	}
	if strings.Contains(asyncPhases, ph) && ev["id"] == nil && ev["id2"] == nil {
		return fmt.Errorf("%s: an asynchronous event needs id or id2", name)
	}
	if args, ok := ev["args"]; ok && !isObject(args) && !bytes.Equal(args, []byte("null")) {
		return fmt.Errorf("%s: args must be an object", name)
	}
	if ph == "M" && ev["args"] == nil {
		return fmt.Errorf("%s: a metadata event needs args", name)
	}
	return nil
}

// field decodes one member of an event. A missing member is an error.
func field(ev map[string]json.RawMessage, key string, dst any) error {
	raw, ok := ev[key]
	if !ok {
		return fmt.Errorf("missing %s", key)
	}
	return json.Unmarshal(raw, dst)
}

func isInt(v float64) bool { return v == math.Trunc(v) && !math.IsInf(v, 0) }

func isObject(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && t[0] == '{'
}

func traceError(msg string, cause error) error {
	return &Error{Code: CodeRecord, Message: msg, Cause: cause}
}

// ReadTrace decodes a trace written by Tracing with the JSON stream format
// and checks it with ValidateTrace.
func ReadTrace(r io.Reader) ([]TraceEvent, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, &Error{Code: CodeRecord, Message: "read the trace", Cause: err}
	}
	if err := ValidateTrace(raw); err != nil {
		return nil, err
	}
	var doc struct {
		TraceEvents []TraceEvent `json:"traceEvents"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, &Error{Code: CodeRecord, Message: "decode the trace", Cause: err}
	}
	if len(doc.TraceEvents) == 0 {
		return nil, &Error{Code: CodeRecord, Message: "the trace holds no events"}
	}
	return doc.TraceEvents, nil
}
