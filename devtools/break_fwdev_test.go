//go:build fwdev

package devtools

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// resetBreakState empties every break and probe buffer and removes the platform pause
// hook for one test, putting the hook back afterwards: the js/wasm build installs the
// real one at init and the wasm tests in this package rely on it.
func resetBreakState(t *testing.T) {
	t.Helper()
	breakMu.Lock()
	prevHook := breakPaused
	breakMu.Unlock()
	ResetBreaks()
	ResetProbes()
	DisableProbes("")
	devhook.ResetCausal()
	setBreakPauseHook(nil)
	t.Cleanup(func() {
		ResetBreaks()
		ResetProbes()
		DisableProbes("")
		setBreakPauseHook(prevHook)
	})
}

func fieldByKey(t *testing.T, fs []FieldValue, key string) FieldValue {
	t.Helper()
	for _, f := range fs {
		if f.Key == key {
			return f
		}
	}
	t.Fatalf("field %q not found in %+v", key, fs)
	return FieldValue{}
}

type testStringer struct{}

func (testStringer) String() string { return "stringer-value" }

type panicStringer struct{}

func (panicStringer) String() string { panic("boom") }

func TestFieldFormatting(t *testing.T) {
	tests := []struct {
		name     string
		field    Field
		wantKind string
		want     string
	}{
		{"int", Int("n", -42), "int", "-42"},
		{"float", Float("f", 1.5), "float", "1.5"},
		{"bool true", Bool("b", true), "bool", "true"},
		{"bool false", Bool("b", false), "bool", "false"},
		{"str", Str("s", "hello"), "string", "hello"},
		{"any nil", Any("a", nil), "any", "nil"},
		{"any int64", Any("a", int64(7)), "any", "7"},
		{"any uint8", Any("a", uint8(200)), "any", "200"},
		{"any float32", Any("a", float32(0.5)), "any", "0.5"},
		{"any error", Any("a", errors.New("bad")), "any", "bad"},
		{"any duration", Any("a", 1500*time.Millisecond), "any", "1.5s"},
		{"any stringer", Any("a", testStringer{}), "any", "stringer-value"},
		{"any strings", Any("a", []string{"x", "y"}), "any", "[x,y]"},
		{"any ints", Any("a", []int{1, 2, 3}), "any", "[1,2,3]"},
		{"any floats", Any("a", []float64{0.5, 2}), "any", "[0.5,2]"},
		{"any unsupported", Any("a", struct{ X int }{1}), "any", "(unsupported type)"},
		{"any panicking stringer", Any("a", panicStringer{}), "any", "(panic while formatting)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatField(tc.field)
			if got.Value != tc.want || got.Kind != tc.wantKind {
				t.Errorf("formatField = {kind %q value %q}, want {kind %q value %q}", got.Kind, got.Value, tc.wantKind, tc.want)
			}
		})
	}
}

func TestFieldRedactionAndBounds(t *testing.T) {
	if got := formatField(Str("password", "hunter2")).Value; got != "[REDACTED]" {
		t.Errorf("password field = %q, want [REDACTED]", got)
	}
	if got := formatField(Int("session_id", 12345)).Value; got != "[REDACTED]" {
		t.Errorf("session_id int field = %q, want [REDACTED]", got)
	}
	got := formatField(Str("url", "https://x.test/cb?access_token=abc123&ok=1")).Value
	if strings.Contains(got, "abc123") {
		t.Errorf("url field %q still carries the token", got)
	}
	long := formatField(Str("big", strings.Repeat("é", 400))).Value
	if len(long) > MaxFieldValueBytes+3 || !strings.HasSuffix(long, "...") {
		t.Errorf("long value len %d suffix %q, want bounded with ...", len(long), long[len(long)-3:])
	}
	if strings.ContainsRune(long, '\uFFFD') {
		t.Errorf("long value was cut inside a UTF-8 sequence")
	}
	many := make([]Field, 0, 40)
	for i := 0; i < 40; i++ {
		many = append(many, Int("k"+string(rune('a'+i%26))+string(rune('a'+i/26)), i))
	}
	if n := len(formatFields(many)); n != MaxSnapshotFields {
		t.Errorf("formatFields kept %d fields, want %d", n, MaxSnapshotFields)
	}
	if n := len(formatFields([]Field{{}, Int("a", 1)})); n != 1 {
		t.Errorf("formatFields kept %d fields, want the keyless one skipped", n)
	}
}

func TestParseConditionAndMatch(t *testing.T) {
	fields := []Field{Int("qty", 3), Float("price", 9.5), Bool("vip", true), Str("name", "ada"), Any("note", "x y")}
	tests := []struct {
		cond string
		want bool
	}{
		{"qty == 3", true},
		{"qty==3", true},
		{"qty != 3", false},
		{"qty > 2", true},
		{"qty < 3", false},
		{"qty <= 3", true},
		{"qty >= 4", false},
		{"price > 9.4", true},
		{"vip == true", true},
		{"vip != true", false},
		{"vip == false", false},
		{"name == ada", true},
		{`name == "ada"`, true},
		{`name != "bob"`, true},
		{"name < bob", true},
		{`note == "x y"`, true},
		{"missing == 1", false},
		{"qty == three", false},
		{"qty != three", true},
		{"vip < true", false},
	}
	for _, tc := range tests {
		t.Run(tc.cond, func(t *testing.T) {
			c, err := parseCondition(tc.cond)
			if err != nil {
				t.Fatalf("parseCondition(%q) error: %v", tc.cond, err)
			}
			if got := c.matches(fields); got != tc.want {
				t.Errorf("%q matches = %v, want %v", tc.cond, got, tc.want)
			}
		})
	}
	if c, err := parseCondition("  "); c != nil || err != nil {
		t.Errorf("blank condition = (%v, %v), want (nil, nil)", c, err)
	}
	for _, bad := range []string{"qty", "qty = 3", "== 3", "qty ==", "bad key == 1", "qty == a b", `qty == "unterminated`, "a(b) == 1", "x == $(y)"} {
		_, err := parseCondition(bad)
		if got, _ := errcode.CodeOf(err); got != errcode.DevtoolsBreakCondition {
			t.Errorf("parseCondition(%q) code = %q (err %v), want %q", bad, got, err, errcode.DevtoolsBreakCondition)
		}
	}
}

func TestGlobMatch(t *testing.T) {
	tests := []struct {
		pattern, s string
		want       bool
	}{
		{"cart.*", "cart.add", true},
		{"cart.*", "cart.", true},
		{"cart.*", "cart", false},
		{"*", "anything.at.all", true},
		{"*.add", "cart.add", true},
		{"c?rt", "cart", true},
		{"c?rt", "crt", false},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXbYY", false},
		{"exact", "exact", true},
		{"exact", "exactly", false},
		{"", "", true},
		{"", "x", false},
		{"**", "", true},
	}
	for _, tc := range tests {
		if got := globMatch(tc.pattern, tc.s); got != tc.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", tc.pattern, tc.s, got, tc.want)
		}
	}
}

func TestBreakRecordsSnapshot(t *testing.T) {
	resetBreakState(t)
	devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: "cart.count", Detail: "1 -> 2 token=sk-abcdef123456"})
	devhook.RegisterSignal("cart.count", func() any { return 2 }, nil, "int")
	t.Cleanup(func() { devhook.UnregisterSignal("cart.count") })
	devhook.RecordOwnerCreate(900001, 0, "root")
	devhook.RecordOwnerCreate(900002, 900001, "child")

	Break("cart.add", Int("qty", 2), Str("sku", "A1"), Str("password", "pw"))

	snaps := Breaks()
	if len(snaps) != 1 {
		t.Fatalf("Breaks() len = %d, want 1", len(snaps))
	}
	s := snaps[0]
	if s.Label != "cart.add" || s.Mode != BreakRecord || s.Paused || s.Seq == 0 || s.Hit != 1 {
		t.Errorf("snapshot header = %+v, want label cart.add mode record, nonzero seq, hit 1", s)
	}
	if got := fieldByKey(t, s.Fields, "qty").Value; got != "2" {
		t.Errorf("qty = %q, want 2", got)
	}
	if got := fieldByKey(t, s.Fields, "password").Value; got != "[REDACTED]" {
		t.Errorf("password = %q, want [REDACTED]", got)
	}
	if len(s.Stack) == 0 || !strings.HasSuffix(s.Stack[0].Function, "TestBreakRecordsSnapshot") || s.Stack[0].Line == 0 || s.Stack[0].File == "" {
		t.Errorf("stack[0] = %+v, want the test function with file:line", s.Stack)
	}
	for _, f := range s.Stack {
		if strings.HasPrefix(f.Function, devtoolsFramePrefix+"Break") {
			t.Errorf("stack still holds devtools frame %q", f.Function)
		}
	}
	if len(s.Causal) != 1 || s.Causal[0].Target != "cart.count" || strings.Contains(s.Causal[0].Detail, "abcdef123456") {
		t.Errorf("causal = %+v, want one event with the token scrubbed", s.Causal)
	}
	if got := fieldByKey(t, s.Signals, "cart.count"); got.Value != "2" || got.Kind != "int" {
		t.Errorf("signal = %+v, want value 2 kind int", got)
	}
	if len(s.OwnerChain) < 2 || s.OwnerChain[0].ID != 900002 || s.OwnerChain[1].ID != 900001 {
		t.Errorf("ownerChain = %+v, want 900002 then 900001", s.OwnerChain)
	}

	bps := BreakPoints()
	if len(bps) != 1 || bps[0].Label != "cart.add" || bps[0].Hits != 1 || bps[0].Recorded != 1 || bps[0].Mode != BreakRecord {
		t.Errorf("BreakPoints() = %+v, want one record-mode point with 1 hit", bps)
	}
}

func TestBreakConfigModesConditionAndLimit(t *testing.T) {
	resetBreakState(t)
	if _, err := ConfigureBreak(BreakConfig{Label: "x", Mode: BreakOff}); err != nil {
		t.Fatalf("ConfigureBreak off: %v", err)
	}
	Break("x", Int("n", 1))
	if n := len(Breaks()); n != 0 {
		t.Errorf("snapshots with mode off = %d, want 0", n)
	}
	if bps := BreakPoints(); len(bps) != 1 || bps[0].Hits != 1 || bps[0].Recorded != 0 {
		t.Errorf("BreakPoints() = %+v, want 1 hit and 0 recorded", bps)
	}

	if _, err := ConfigureBreak(BreakConfig{Label: "x", Mode: BreakRecord, Condition: "n >= 5", HitLimit: 2}); err != nil {
		t.Fatalf("ConfigureBreak condition: %v", err)
	}
	for _, n := range []int{1, 5, 9, 12, 20} {
		Break("x", Int("n", n))
	}
	var got []string
	for _, s := range Breaks() {
		got = append(got, fieldByKey(t, s.Fields, "n").Value)
	}
	if strings.Join(got, ",") != "5,9" {
		t.Errorf("recorded n values = %v, want [5 9] (condition n >= 5, hit limit 2)", got)
	}

	bp, err := ConfigureBreak(BreakConfig{Label: "x"})
	if err != nil || bp.Mode != BreakRecord || bp.Condition != "" || bp.HitLimit != 0 {
		t.Errorf("ConfigureBreak clear = (%+v, %v), want mode kept, condition and limit cleared", bp, err)
	}
	Break("x", Int("n", 0))
	if n := len(Breaks()); n != 3 {
		t.Errorf("snapshots after clearing = %d, want 3", n)
	}
}

func TestBreakConfigRejectsBadInput(t *testing.T) {
	resetBreakState(t)
	tests := []struct {
		name string
		cfg  BreakConfig
		want errcode.Code
	}{
		{"empty label", BreakConfig{Mode: BreakOff}, errcode.DevtoolsBreakConfig},
		{"unknown mode", BreakConfig{Label: "a", Mode: "freeze"}, errcode.DevtoolsBreakConfig},
		{"negative limit", BreakConfig{Label: "a", HitLimit: -1}, errcode.DevtoolsBreakConfig},
		{"bad condition", BreakConfig{Label: "a", Condition: "n === 3"}, errcode.DevtoolsBreakCondition},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ConfigureBreak(tc.cfg)
			if err == nil {
				t.Fatalf("ConfigureBreak(%+v) = nil error, want rejection", tc.cfg)
			}
			if got, _ := errcode.CodeOf(err); got != tc.want {
				t.Errorf("ConfigureBreak(%+v) code = %q, want %q (err %v)", tc.cfg, got, tc.want, err)
			}
			if msg := err.Error(); !strings.HasPrefix(msg, "["+string(tc.want)+"] ") || strings.HasSuffix(msg, ".") {
				t.Errorf("ConfigureBreak(%+v) error = %q, want [%s] prefix and no trailing period", tc.cfg, msg, tc.want)
			}
		})
	}
	if n := len(BreakPoints()); n != 0 {
		t.Errorf("rejected configs left %d break points, want 0", n)
	}
}

func TestBreakConfigBeforeFirstHit(t *testing.T) {
	resetBreakState(t)
	if _, err := ConfigureBreak(BreakConfig{Label: "later", Mode: BreakPause}); err != nil {
		t.Fatalf("ConfigureBreak: %v", err)
	}
	var pausedLabel string
	var pausedFields []FieldValue
	var pausedStack []StackFrame
	setBreakPauseHook(func(label string, fields []FieldValue, stack []StackFrame) {
		pausedLabel, pausedFields, pausedStack = label, fields, stack
	})
	Break("later", Str("who", "ada"))
	if pausedLabel != "later" || len(pausedFields) != 1 || pausedFields[0].Value != "ada" {
		t.Errorf("pause hook got (%q, %+v), want (later, who=ada)", pausedLabel, pausedFields)
	}
	if len(pausedStack) == 0 || !strings.HasSuffix(pausedStack[0].Function, "TestBreakConfigBeforeFirstHit") {
		t.Errorf("pause hook stack = %+v, want the Go call chain starting at the test", pausedStack)
	}
	if s := Breaks(); len(s) != 1 || !s[0].Paused || s[0].Mode != BreakPause {
		t.Errorf("Breaks() = %+v, want one paused snapshot", s)
	}
}

func TestBreakRecordModeNeverCallsPauseHook(t *testing.T) {
	resetBreakState(t)
	prev := breakInPersonTab
	t.Cleanup(func() { breakInPersonTab = prev })
	calls := 0
	setBreakPauseHook(func(string, []FieldValue, []StackFrame) { calls++ })

	// An explicit record mode never pauses, even in a person's tab.
	breakInPersonTab = func() bool { return true }
	if _, err := ConfigureBreak(BreakConfig{Label: "quiet", Mode: BreakRecord}); err != nil {
		t.Fatal(err)
	}
	Break("quiet")
	if calls != 0 {
		t.Errorf("explicit record: pause hook calls = %d, want 0", calls)
	}

	// An unconfigured break in a managed agent session records and never pauses.
	breakInPersonTab = func() bool { return false }
	Break("unconfigured.managed")
	if calls != 0 {
		t.Errorf("managed session: pause hook calls = %d, want 0", calls)
	}

	// An unconfigured break in a person's tab records and runs the pause hook.
	breakInPersonTab = func() bool { return true }
	Break("unconfigured.person")
	if calls != 1 {
		t.Errorf("person tab: pause hook calls = %d, want 1", calls)
	}
	if s := Breaks(); len(s) == 0 || !s[len(s)-1].Paused {
		t.Errorf("person tab: last snapshot not marked paused: %+v", s)
	}
}

func TestBreakRingIsBounded(t *testing.T) {
	resetBreakState(t)
	for i := 0; i < MaxBreakSnapshots+10; i++ {
		Break("ring", Int("i", i))
	}
	snaps := Breaks()
	if len(snaps) != MaxBreakSnapshots {
		t.Fatalf("len(Breaks()) = %d, want %d", len(snaps), MaxBreakSnapshots)
	}
	if got := fieldByKey(t, snaps[0].Fields, "i").Value; got != "10" {
		t.Errorf("oldest kept i = %s, want 10", got)
	}
	if span := snaps[len(snaps)-1].Seq - snaps[0].Seq; span != MaxBreakSnapshots-1 {
		t.Errorf("seq span of the kept snapshots = %d, want %d", span, MaxBreakSnapshots-1)
	}
}

func TestBreakLabelTableIsBounded(t *testing.T) {
	resetBreakState(t)
	for i := 0; i < maxBreakPoints+20; i++ {
		Break("label." + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+i/676)))
	}
	if n := len(BreakPoints()); n != maxBreakPoints {
		t.Errorf("break points = %d, want %d", n, maxBreakPoints)
	}
	Break("")
	if n := len(BreakPoints()); n != maxBreakPoints {
		t.Errorf("empty label changed the table to %d entries", n)
	}
}

func TestProbeDisabledThenEnabled(t *testing.T) {
	resetBreakState(t)
	Probe("cart.add", Int("qty", 1))
	if got := Probes("", 0); got != nil {
		t.Fatalf("disabled probe stored %+v, want nothing", got)
	}

	EnableProbes("cart.*")
	EnableProbes("cart.*")
	EnableProbes("  ")
	if got := ProbePatterns(); len(got) != 1 || got[0] != "cart.*" {
		t.Errorf("ProbePatterns() = %v, want [cart.*]", got)
	}
	Probe("cart.add", Int("qty", 2), Str("token", "t"))
	Probe("search.run", Int("n", 9))
	Probe("cart.remove", Int("qty", 1))

	recs := Probes("", 0)
	if len(recs) != 2 || recs[0].Label != "cart.add" || recs[1].Label != "cart.remove" {
		t.Fatalf("Probes() = %+v, want cart.add then cart.remove", recs)
	}
	if got := fieldByKey(t, recs[0].Fields, "token").Value; got != "[REDACTED]" {
		t.Errorf("probe token = %q, want [REDACTED]", got)
	}
	if got := Probes("cart.rem*", 0); len(got) != 1 || got[0].Label != "cart.remove" {
		t.Errorf("Probes(cart.rem*) = %+v, want only cart.remove", got)
	}
	if got := Probes("", recs[0].Seq); len(got) != 1 || got[0].Seq != recs[1].Seq {
		t.Errorf("Probes(since=%d) = %+v, want only the newer record", recs[0].Seq, got)
	}

	DisableProbes("cart.*")
	Probe("cart.add", Int("qty", 3))
	if got := Probes("", recs[1].Seq); got != nil {
		t.Errorf("probe after disable stored %+v, want nothing", got)
	}
	if probesOn.Load() {
		t.Error("probesOn still true after the last pattern was disabled")
	}
}

func TestProbeRingIsBounded(t *testing.T) {
	resetBreakState(t)
	EnableProbes("*")
	for i := 0; i < MaxProbeRecords+5; i++ {
		Probe("p", Int("i", i))
	}
	recs := Probes("", 0)
	if len(recs) != MaxProbeRecords {
		t.Fatalf("len(Probes()) = %d, want %d", len(recs), MaxProbeRecords)
	}
	if got := fieldByKey(t, recs[0].Fields, "i").Value; got != "5" {
		t.Errorf("oldest kept i = %s, want 5", got)
	}
	ResetProbes()
	if got := Probes("", 0); got != nil {
		t.Errorf("Probes() after reset = %d records, want none", len(got))
	}
}

func TestDisabledProbeDoesNotAllocate(t *testing.T) {
	resetBreakState(t)
	allocs := testing.AllocsPerRun(100, func() {
		Probe("cart.add", Int("qty", 1), Str("sku", "A1"))
	})
	if allocs != 0 {
		t.Errorf("disabled Probe allocated %v times per call, want 0", allocs)
	}
}

func TestStacksParsesGoroutines(t *testing.T) {
	stop := make(chan struct{})
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		<-stop
	}()
	<-started
	t.Cleanup(func() {
		close(stop)
		<-done
	})

	dump := Stacks()
	if !strings.Contains(dump.Text, "goroutine ") || len(dump.Goroutines) < 2 {
		t.Fatalf("Stacks() = %d goroutines, text %q, want at least 2", len(dump.Goroutines), dump.Text)
	}
	foundTest, foundBlocked := false, false
	for _, g := range dump.Goroutines {
		if g.ID == 0 || g.State == "" {
			t.Errorf("goroutine header not parsed: %+v", g)
		}
		for _, f := range g.Frames {
			if strings.HasSuffix(f.Function, "TestStacksParsesGoroutines") && f.File != "" && f.Line > 0 {
				foundTest = true
			}
			if strings.Contains(f.Function, "TestStacksParsesGoroutines.func") {
				foundBlocked = true
			}
		}
	}
	if !foundTest || !foundBlocked {
		t.Errorf("frames found: test=%v blockedGoroutine=%v, want both", foundTest, foundBlocked)
	}
}

func TestParseGoroutinesShapes(t *testing.T) {
	text := "goroutine 1 [running]:\nmain.work(0x1, {0x2, 0x3})\n\t/src/main.go:12 +0x1d\nmain.main()\n\t/src/main.go:5 +0x4\n\n" +
		"goroutine 18 [chan receive, 2 minutes]:\nmain.wait(...)\n\t/src/wait.go:9\ncreated by main.main in goroutine 1\n\t/src/main.go:7 +0x9\n"
	got := parseGoroutines(text)
	if len(got) != 2 {
		t.Fatalf("parsed %d goroutines, want 2", len(got))
	}
	if g := got[0]; g.ID != 1 || g.State != "running" || len(g.Frames) != 2 || g.Frames[0] != (StackFrame{Function: "main.work", File: "/src/main.go", Line: 12}) {
		t.Errorf("goroutine 1 = %+v, want id 1 running with main.work at main.go:12", g)
	}
	if g := got[1]; g.ID != 18 || g.State != "chan receive, 2 minutes" || len(g.Frames) != 1 || g.Frames[0].Function != "main.wait" || g.Frames[0].Line != 9 {
		t.Errorf("goroutine 18 = %+v, want chan receive state and one frame main.wait at line 9", g)
	}
}
