package replay

import (
	"strings"
	"testing"
)

func TestRecorderNilDefaultsAndClamps(t *testing.T) {
	var none *Recorder
	none.RecordClick("a")
	none.SetExpectedError("e")
	none.SetExpectedDOMHash("h")
	if s := none.Snapshot(); s.InitialURL != "/" || s.FormatVersion != Version || len(s.Steps) != 0 {
		t.Errorf("nil recorder: got %+v", s)
	}

	now := int64(1000)
	r := NewRecorder("", WithClock(func() int64 { return now }), WithClock(nil), nil)
	now = 10
	r.RecordNavigate("")
	r.RecordTimerAdvance(-5)
	s := r.Snapshot()
	if s.InitialURL != "/" || s.Steps[0].Target != "/" || s.Steps[0].OffsetMs != 0 || s.Steps[1].Value != "0" {
		t.Errorf("got %+v", s)
	}
}

func TestDecodeJSONRejectsBrokenStepsAndSkippedValues(t *testing.T) {
	steps := func(step string) string { return `{"formatVersion":1,"steps":[` + step + `]}` }
	unknown := func(v string) string { return `{"formatVersion":1,"x":` + v + `}` }
	deep := func(open, close string) string {
		return strings.Repeat(open, maxJSONDepth+2) + "1" + strings.Repeat(close, maxJSONDepth+2)
	}
	cases := map[string]string{
		"step is not an object":     steps(`1`),
		"step key is not a string":  steps(`{1:2}`),
		"step without a colon":      steps(`{"seq" 1}`),
		"step seq not a number":     steps(`{"seq":"a"}`),
		"step offset not a number":  steps(`{"offsetMs":"a"}`),
		"step kind not a string":    steps(`{"kind":1}`),
		"step selector not text":    steps(`{"selector":1}`),
		"step value not text":       steps(`{"value":1}`),
		"step target not text":      steps(`{"target":1}`),
		"step not closed":           steps(`{"seq":1`),
		"step bad unknown value":    steps(`{"x":tru}`),
		"meta not an object":        steps(`{"meta":1}`),
		"meta key not a string":     steps(`{"meta":{1:1}}`),
		"meta without a colon":      steps(`{"meta":{"a" "b"}}`),
		"meta value not text":       steps(`{"meta":{"a":1}}`),
		"meta not closed":           steps(`{"meta":{"a":"b"]}`),
		"nothing after a key":       `{"formatVersion":1,"x":`,
		"skipped bad object key":    unknown(`{1:2}`),
		"skipped object no colon":   unknown(`{"a" 1}`),
		"skipped object bad value":  unknown(`{"a":tru}`),
		"skipped object not closed": unknown(`{"a":1]`),
		"skipped array bad value":   unknown(`[tru]`),
		"skipped array not closed":  unknown(`[1}`),
		"skipped bad false":         unknown(`fals`),
		"skipped bad null":          unknown(`nul`),
		"skipped deep objects":      unknown(deep(`{"a":`, `}`)),
		"skipped deep arrays":       unknown(deep(`[`, `]`)),
		"lone minus":                unknown(`-`),
		"bad short escape":          `{"formatVersion":1,"appVersion":"\u12"}`,
	}
	for name, raw := range cases {
		if s, err := DecodeJSON([]byte(raw)); err == nil {
			t.Errorf("%s: accepted %q as %+v", name, raw, s)
		}
	}
	s, err := DecodeJSON([]byte(`{"formatVersion":1,"x":{"a":[],"b":{},"c":[1,false,null,"s"]},"steps":[{"meta":null,"selector":null},{"meta":{}}]}`))
	if err != nil || len(s.Steps) != 2 || s.Steps[0].Meta != nil {
		t.Errorf("valid skipped values: %+v, %v", s, err)
	}
}

func TestEncodeJSONEscapesControlCharacters(t *testing.T) {
	const hostile = "a\b\f\n\r\t\x01\"\\ é\xffz"
	raw, err := EncodeJSON(Session{AppVersion: hostile, Steps: []Step{{Meta: map[string]string{"b": "2", "a": "1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"appVersion":"a\b\f\n\r\t\u0001\"\\ é\ufffdz"`, `"initialURL":"/"`, `"meta":{"a":"1","b":"2"}`, `"formatVersion":1`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("got %s, want it to contain %s", raw, want)
		}
	}
}
