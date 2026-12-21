package perf

import (
	"encoding/json"
	"strings"
	"testing"
)

// traceJSON mirrors the event shapes Chrome writes: a mark, a measure from
// devtools as a b/e pair, a GC as a B/E pair and complete events.
const traceJSON = `{"traceEvents":[
{"name":"thread_name","ph":"M","pid":1,"tid":2,"ts":0,"args":{"name":"CrRendererMain"}},
{"name":"fw-trace-start","cat":"blink.user_timing","ph":"R","pid":1,"tid":2,"ts":1000000},
{"name":"RunTask","cat":"toplevel","ph":"X","pid":1,"tid":2,"ts":1010000,"dur":120000},
{"name":"on:click","cat":"blink.user_timing","ph":"b","id2":{"local":"0x1"},"pid":1,"tid":2,"ts":1011000,
 "args":{"detail":"{\"devtools\":{\"track\":\"Events\",\"trackGroup\":\"GoWebFrameWerks\",\"properties\":[[\"detail\",\"button#slow\"]]}}"}},
{"name":"on:click","cat":"blink.user_timing","ph":"e","id2":{"local":"0x1"},"pid":1,"tid":2,"ts":1121000},
{"name":"GC #1","cat":"blink.user_timing","ph":"R","pid":1,"tid":2,"ts":1050000,
 "args":{"data":{"detail":"{\"devtools\":{\"dataType\":\"marker\",\"properties\":[[\"track\",\"Go GC\"],[\"detail\",\"pause=40us\"]]}}"}}},
{"name":"theirs","cat":"blink.user_timing","ph":"R","pid":1,"tid":2,"ts":1051000,"args":{"detail":"{\"devtools\":{\"track\":\"Other\",\"trackGroup\":\"Library\"}}"}},
{"name":"MajorGC","cat":"devtools.timeline","ph":"B","pid":1,"tid":2,"ts":1060000},
{"name":"MajorGC","cat":"devtools.timeline","ph":"E","pid":1,"tid":2,"ts":1063000},
{"name":"Layout","cat":"devtools.timeline","ph":"X","pid":1,"tid":2,"ts":1122000,"dur":2000},
{"name":"UpdateLayoutTree","cat":"devtools.timeline","ph":"X","pid":1,"tid":2,"ts":1124000,"dur":1000},
{"name":"Paint","cat":"devtools.timeline","ph":"X","pid":1,"tid":2,"ts":1125000,"dur":500},
{"name":"LayoutShift","cat":"loading","ph":"I","pid":1,"tid":2,"ts":1126000,"args":{"data":{"score":0.25,"had_recent_input":false}}},
{"name":"LayoutShift","cat":"loading","ph":"I","pid":1,"tid":2,"ts":1127000,"args":{"data":{"score":0.5,"had_recent_input":true}}},
{"name":"Layout","cat":"devtools.timeline","ph":"X","pid":9,"tid":9,"ts":1122000,"dur":9000}
]}`

func TestSummarize(t *testing.T) {
	events, err := ReadTrace(strings.NewReader(traceJSON))
	if err != nil {
		t.Fatal(err)
	}
	page := &PageRecord{Start: 500, Frames: []PageFrame{
		{StartTime: 509, Duration: 125, BlockingDuration: 70, StyleAndLayoutStart: 620},
		{StartTime: 100, Duration: 60},
	}}
	got, err := json.Marshal(Summarize(events, page))
	if err != nil {
		t.Fatal(err)
	}
	handler := `{"track":"Events","label":"on:click","detail":"button#slow","startMs":11,"durationMs":110}`
	for _, want := range []string{
		`"longFrames":[{"startMs":9,"durationMs":125,"blockingMs":70,"styleAndLayoutMs":14,"causes":[` + handler + `],"scripts":[]}]`,
		`"longTasks":[{"startMs":10,"durationMs":120,"causes":[` + handler + `]}]`,
		`"layout":{"count":1,"totalMs":2,"maxMs":2}`,
		`"styleRecalc":{"count":1,"totalMs":1,"maxMs":1}`,
		`"paint":{"count":1,"totalMs":0.5,"maxMs":0.5}`,
		`"layoutShifts":{"count":1,"score":0.25}`,
		`"gc":{"count":1,"totalMs":3,"maxMs":3}`,
		`{"track":"Go GC","label":"GC #1","count":1,"totalMs":0,"maxMs":0,"detail":"pause=40us"}`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("got %s, want it to contain %s", got, want)
		}
	}
	if strings.Contains(string(got), "theirs") {
		t.Errorf("got %s, want another library's track left out", got)
	}
}

func TestSummarizeWithoutMarkOrPage(t *testing.T) {
	sum := Summarize([]TraceEvent{{Name: "Layout", Ph: "X", Ts: 5000, Dur: 1000, Pid: 3}}, nil)
	if sum.Layout.Count != 1 || len(sum.Notes) != 2 {
		t.Errorf("got %d layouts and notes %q, want 1 layout and both notes", sum.Layout.Count, sum.Notes)
	}
}

func TestReadTraceErrors(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"not json", "nope"},
		{"no events", `{"traceEvents":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ReadTrace(strings.NewReader(tc.in)); err == nil || !strings.Contains(err.Error(), CodeRecord) {
				t.Errorf("got %v, want %s", err, CodeRecord)
			}
		})
	}
}
