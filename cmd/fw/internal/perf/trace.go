package perf

import (
	"cmp"
	"encoding/json"
	"io"
	"slices"
	"strings"
)

// StartMark is the user-timing mark that ties the page clock to the trace clock.
const StartMark = "fw-trace-start"

// trackGroup is devtools.TrackGroup, the group of the framework's custom tracks.
const trackGroup = "GoWebFrameWerks"

// longTaskMicros is the duration from which a main-thread task counts as long.
const longTaskMicros = 50_000

// maxList bounds each list of the summary.
const maxList = 10

// DefaultCategories are the trace categories fw_trace records when none are named.
var DefaultCategories = []string{
	"blink.user_timing", "devtools.timeline", "disabled-by-default-devtools.timeline",
	"disabled-by-default-devtools.timeline.frame", "disabled-by-default-v8.cpu_profiler",
	"latencyInfo", "loading", "toplevel", "v8.execute",
}

// ScriptTiming is one script of a long animation frame.
type ScriptTiming struct {
	Invoker            string  `json:"invoker,omitempty"`
	InvokerType        string  `json:"invokerType,omitempty"`
	SourceURL          string  `json:"sourceURL,omitempty"`
	SourceFunctionName string  `json:"sourceFunctionName,omitempty"`
	Duration           float64 `json:"duration"`
	ForcedLayoutMs     float64 `json:"forcedStyleAndLayoutDuration,omitempty"`
}

// PageFrame is a long-animation-frame entry as the page reports it.
type PageFrame struct {
	StartTime           float64        `json:"startTime"`
	Duration            float64        `json:"duration"`
	BlockingDuration    float64        `json:"blockingDuration"`
	StyleAndLayoutStart float64        `json:"styleAndLayoutStart"`
	Scripts             []ScriptTiming `json:"scripts"`
}

// PageRecord is what the in-page recorder collected between start and stop.
type PageRecord struct {
	// Start is performance.now() at the StartMark.
	Start  float64     `json:"start"`
	Frames []PageFrame `json:"frames"`
}

// PageStartScript installs the long-animation-frame recorder and marks the
// start of the trace. It evaluates to nothing of interest.
const PageStartScript = `(() => {
  const frames = [];
  const add = (list) => { for (const e of list) frames.push(e.toJSON()); };
  let obs = null;
  try { obs = new PerformanceObserver((l) => add(l.getEntries())); obs.observe({type: "long-animation-frame"}); } catch (_) {}
  const start = performance.mark("` + StartMark + `").startTime;
  window.__fwPerfRecorder = {take() {
    if (obs) { add(obs.takeRecords()); obs.disconnect(); }
    delete window.__fwPerfRecorder;
    return JSON.stringify({start: start, frames: frames});
  }};
  return true;
})()`

// PageStopScript returns the recorder's JSON, or null when the page was
// replaced during the recording.
const PageStopScript = `window.__fwPerfRecorder ? window.__fwPerfRecorder.take() : null`

// Span is one reactive flush, mount, hydration, event handler or worker
// dispatch from the framework's custom Performance tracks.
type Span struct {
	Track      string  `json:"track"`
	Label      string  `json:"label"`
	Detail     string  `json:"detail,omitempty"`
	StartMs    float64 `json:"startMs"`
	DurationMs float64 `json:"durationMs"`
}

// SpanStat aggregates the spans with one track and label.
type SpanStat struct {
	Track   string  `json:"track"`
	Label   string  `json:"label"`
	Count   int     `json:"count"`
	TotalMs float64 `json:"totalMs"`
	MaxMs   float64 `json:"maxMs"`
	// Detail is the detail of the longest span.
	Detail string `json:"detail,omitempty"`
}

// LongFrame is a long animation frame with what ran inside it.
type LongFrame struct {
	StartMs          float64 `json:"startMs"`
	DurationMs       float64 `json:"durationMs"`
	BlockingMs       float64 `json:"blockingMs"`
	StyleAndLayoutMs float64 `json:"styleAndLayoutMs"`
	// Causes are the framework spans inside the frame, longest first.
	Causes  []Span         `json:"causes"`
	Scripts []ScriptTiming `json:"scripts"`
}

// LongTask is a main-thread task of 50 ms or more.
type LongTask struct {
	StartMs    float64 `json:"startMs"`
	DurationMs float64 `json:"durationMs"`
	Causes     []Span  `json:"causes"`
}

// Cost counts events of one kind and their total duration.
type Cost struct {
	Count   int     `json:"count"`
	TotalMs float64 `json:"totalMs"`
	MaxMs   float64 `json:"maxMs"`
}

func (c *Cost) add(ms float64) {
	c.Count++
	c.TotalMs = round3(c.TotalMs + ms)
	c.MaxMs = max(c.MaxMs, round3(ms))
}

// Shifts sums the layout shifts that did not follow recent input.
type Shifts struct {
	Count int     `json:"count"`
	Score float64 `json:"score"`
}

// TraceSummary is the compact answer of fw_trace.
type TraceSummary struct {
	Events       int         `json:"events"`
	LongFrames   []LongFrame `json:"longFrames"`
	LongTasks    []LongTask  `json:"longTasks"`
	Layout       Cost        `json:"layout"`
	StyleRecalc  Cost        `json:"styleRecalc"`
	Paint        Cost        `json:"paint"`
	LayoutShifts Shifts      `json:"layoutShifts"`
	// GC is the browser's own JavaScript garbage collection. The Go collector
	// runs inside WebAssembly and shows as "Go GC" spans.
	GC    Cost       `json:"gc"`
	Spans []SpanStat `json:"spans"`
	// Notes say what could not be measured.
	Notes []string `json:"notes,omitempty"`
}

// TraceEvent is one entry of a Chrome trace in the JSON object format.
type TraceEvent struct {
	Name string          `json:"name"`
	Cat  string          `json:"cat"`
	Ph   string          `json:"ph"`
	Ts   float64         `json:"ts"`
	Dur  float64         `json:"dur"`
	Pid  int             `json:"pid"`
	Tid  int             `json:"tid"`
	ID   json.RawMessage `json:"id"`
	ID2  json.RawMessage `json:"id2"`
	Args json.RawMessage `json:"args"`
}

// ReadTrace decodes a trace written by Tracing with the JSON stream format.
func ReadTrace(r io.Reader) ([]TraceEvent, error) {
	var doc struct {
		TraceEvents []TraceEvent `json:"traceEvents"`
	}
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return nil, &Error{Code: CodeRecord, Message: "decode the trace", Cause: err}
	}
	if len(doc.TraceEvents) == 0 {
		return nil, &Error{Code: CodeRecord, Message: "the trace holds no events"}
	}
	return doc.TraceEvents, nil
}

type threadKey struct{ pid, tid int }

type openKey struct {
	pid, tid int
	name, id string
}

// interval is a completed event, whether it arrived as X or as a begin/end pair.
type interval struct {
	ev     TraceEvent
	start  float64
	micros float64
}

// pair folds B/E and b/e pairs into intervals and keeps X and instant events.
func pair(events []TraceEvent) []interval {
	sorted := append([]TraceEvent{}, events...)
	slices.SortStableFunc(sorted, func(a, b TraceEvent) int { return cmp.Compare(a.Ts, b.Ts) })
	open := map[openKey][]TraceEvent{}
	out := make([]interval, 0, len(sorted))
	for _, e := range sorted {
		k := openKey{pid: e.Pid, name: e.Name}
		switch e.Ph {
		case "B", "E":
			k.tid = e.Tid
		case "b", "e":
			k.id = e.Cat + string(e.ID) + string(e.ID2)
		}
		switch e.Ph {
		case "B", "b":
			open[k] = append(open[k], e)
		case "E", "e":
			if s := open[k]; len(s) > 0 {
				begin := s[len(s)-1]
				open[k] = s[:len(s)-1]
				out = append(out, interval{ev: begin, start: begin.Ts, micros: e.Ts - begin.Ts})
			}
		case "M":
		default:
			out = append(out, interval{ev: e, start: e.Ts, micros: e.Dur})
		}
	}
	slices.SortStableFunc(out, func(a, b interval) int { return cmp.Compare(a.start, b.start) })
	return out
}

// mainThread finds the renderer thread that emitted the start mark.
func mainThread(events []TraceEvent) (threadKey, float64, bool) {
	for _, e := range events {
		if e.Name == StartMark && strings.Contains(e.Cat, "blink.user_timing") {
			return threadKey{e.Pid, e.Tid}, e.Ts, true
		}
	}
	return threadKey{}, 0, false
}

// userTimingSpan decodes a performance.measure or mark made by devtools.
func userTimingSpan(args json.RawMessage) (track, detail string, ok bool) {
	var a struct {
		Detail string `json:"detail"`
		Data   struct {
			Detail string `json:"detail"`
		} `json:"data"`
	}
	if json.Unmarshal(args, &a) != nil {
		return "", "", false
	}
	raw := a.Detail
	if raw == "" {
		raw = a.Data.Detail
	}
	var d struct {
		Devtools struct {
			Track      string     `json:"track"`
			TrackGroup string     `json:"trackGroup"`
			Properties [][]string `json:"properties"`
		} `json:"devtools"`
	}
	if raw == "" || json.Unmarshal([]byte(raw), &d) != nil {
		return "", "", false
	}
	track = d.Devtools.Track
	for _, p := range d.Devtools.Properties {
		if len(p) != 2 {
			continue
		}
		switch {
		case p[0] == "detail":
			detail = p[1]
		case p[0] == "track" && track == "":
			track = p[1] // markers carry the track only as a property
		}
	}
	return track, detail, track != "" && (d.Devtools.TrackGroup == trackGroup || d.Devtools.TrackGroup == "")
}

// Summarize reads the recording: the trace events and, when the page survived,
// its long animation frames. Times in the result are relative to the start mark.
func Summarize(events []TraceEvent, page *PageRecord) TraceSummary {
	sum := TraceSummary{Events: len(events), LongFrames: []LongFrame{}, LongTasks: []LongTask{}, Spans: []SpanStat{}}
	main, zero, marked := mainThread(events)
	if !marked {
		sum.Notes = append(sum.Notes, "the start mark is missing from the trace, so times are relative to the first event and every renderer thread is counted")
		for _, e := range events {
			if e.Ph != "M" && e.Ts > 0 && (zero == 0 || e.Ts < zero) {
				zero = e.Ts
			}
		}
	}
	rel := func(ts float64) float64 { return round3((ts - zero) / 1000) }

	var spans []Span
	var tasks []interval
	for _, iv := range pair(events) {
		e, ms := iv.ev, iv.micros/1000
		if marked && (e.Pid != main.pid || iv.start < zero) {
			continue
		}
		if strings.Contains(e.Cat, "blink.user_timing") {
			if track, detail, ok := userTimingSpan(e.Args); ok {
				spans = append(spans, Span{Track: track, Label: e.Name, Detail: detail, StartMs: rel(iv.start), DurationMs: round3(ms)})
			}
			continue
		}
		onMain := !marked || e.Tid == main.tid
		switch e.Name {
		case "RunTask", "ThreadControllerImpl::RunTask":
			if onMain && iv.micros >= longTaskMicros {
				tasks = append(tasks, iv)
			}
		case "Layout":
			sum.Layout.add(ms)
		case "UpdateLayoutTree", "RecalculateStyles":
			sum.StyleRecalc.add(ms)
		case "Paint":
			sum.Paint.add(ms)
		case "MinorGC", "MajorGC":
			sum.GC.add(ms)
		case "LayoutShift":
			var a struct {
				Data struct {
					Score          float64 `json:"score"`
					HadRecentInput bool    `json:"had_recent_input"`
				} `json:"data"`
			}
			if json.Unmarshal(e.Args, &a) == nil && !a.Data.HadRecentInput {
				sum.LayoutShifts.Count++
				sum.LayoutShifts.Score = round3(sum.LayoutShifts.Score + a.Data.Score)
			}
		}
	}

	for _, iv := range tasks {
		start, ms := rel(iv.start), round3(iv.micros/1000)
		// Two category names can report one task; keep the outermost.
		if n := len(sum.LongTasks); n > 0 && start+ms <= sum.LongTasks[n-1].StartMs+sum.LongTasks[n-1].DurationMs {
			continue
		}
		sum.LongTasks = append(sum.LongTasks, LongTask{StartMs: start, DurationMs: ms, Causes: causes(spans, start, ms)})
	}
	slices.SortStableFunc(sum.LongTasks, func(a, b LongTask) int { return cmp.Compare(b.DurationMs, a.DurationMs) })
	sum.LongTasks = sum.LongTasks[:min(maxList, len(sum.LongTasks))]

	if page == nil {
		sum.Notes = append(sum.Notes, "the page was replaced during the recording, so long animation frames are missing")
	} else {
		for _, f := range page.Frames {
			start := round3(f.StartTime - page.Start)
			// A frame that ended before the recording started is not part of it.
			if start+f.Duration < 0 {
				continue
			}
			lf := LongFrame{StartMs: start, DurationMs: round3(f.Duration), BlockingMs: round3(f.BlockingDuration), Causes: causes(spans, start, f.Duration), Scripts: f.Scripts}
			if f.StyleAndLayoutStart > 0 {
				lf.StyleAndLayoutMs = round3(max(f.StartTime+f.Duration-f.StyleAndLayoutStart, 0))
			}
			if lf.Scripts == nil {
				lf.Scripts = []ScriptTiming{}
			}
			sum.LongFrames = append(sum.LongFrames, lf)
		}
		slices.SortStableFunc(sum.LongFrames, func(a, b LongFrame) int { return cmp.Compare(b.DurationMs, a.DurationMs) })
		sum.LongFrames = sum.LongFrames[:min(maxList, len(sum.LongFrames))]
	}
	sum.Spans = spanStats(spans)
	return sum
}

// causes returns the spans that lie mostly inside the window, longest first.
func causes(spans []Span, startMs, durationMs float64) []Span {
	out := []Span{}
	for _, s := range spans {
		overlap := min(s.StartMs+s.DurationMs, startMs+durationMs) - max(s.StartMs, startMs)
		if s.DurationMs > 0 && overlap >= s.DurationMs/2 {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b Span) int { return cmp.Compare(b.DurationMs, a.DurationMs) })
	return out[:min(5, len(out))]
}

func spanStats(spans []Span) []SpanStat {
	type key struct{ track, label string }
	index := map[key]int{}
	out := []SpanStat{}
	for _, s := range spans {
		k := key{s.Track, s.Label}
		i, ok := index[k]
		if !ok {
			i = len(out)
			index[k] = i
			out = append(out, SpanStat{Track: s.Track, Label: s.Label, Detail: s.Detail})
		}
		st := &out[i]
		st.Count++
		st.TotalMs = round3(st.TotalMs + s.DurationMs)
		if s.DurationMs > st.MaxMs {
			st.MaxMs, st.Detail = s.DurationMs, s.Detail
		}
	}
	slices.SortStableFunc(out, func(a, b SpanStat) int { return cmp.Compare(b.TotalMs, a.TotalMs) })
	return out[:min(2*maxList, len(out))]
}
