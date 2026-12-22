//go:build !js || !wasm

package replay_test

import (
	"context"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/replay"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

// buildTargetApp records which control each step reached.
func buildTargetApp(hits *[]string) *app.App {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		typed := rx.New("")
		hit := func(name string) h.Item { return h.Click(func() { *hits = append(*hits, name) }) }
		return h.Div(
			h.Button(h.TestID("tid"), h.Attr("class", "by-class"), h.ID("by-id"), hit("tid")),
			h.Button(h.Attr("aria-label", "Named"), hit("named")),
			h.Button(h.T("Visible words"), hit("words")),
			h.Label(h.Attr("for", "field"), h.T("Field label")),
			h.Input(h.ID("field"), h.On("input", func(e h.Event) { typed.Set(e.Value()) })),
			h.P(h.TestID("echo"), h.Text(typed.Get)),
			h.Form(h.ID("f"), h.Submit(func() { *hits = append(*hits, "submit") }), h.Button(h.T("Send"))),
			h.Button(h.TestID("boom"), h.Click(func() { panic("handler broke") })),
		)
	})
	return app.New(mux)
}

func TestPlayerResolvesEverySelectorForm(t *testing.T) {
	cases := []struct{ selector, want string }{
		{"testid:tid", "tid"},
		{"data-testid='tid'", "tid"},
		{"#by-id", "tid"},
		{".by-class", "tid"},
		{"tid", "tid"},
		{"role:button:Named", "named"},
		{"role::Named", "named"},
		{"role:button", "tid"},
		{"text:Visible words", "words"},
		{"Visible words", "words"},
	}
	for _, tc := range cases {
		t.Run(tc.selector, func(t *testing.T) {
			var hits []string
			// Target is used when a step has no selector.
			res := replay.Run(t, buildTargetApp(&hits), replay.Session{Steps: []replay.Step{{Kind: replay.EventClick, Target: tc.selector}}})
			if res.Error != nil || !slices.Equal(hits, []string{tc.want}) {
				t.Fatalf("got hits %v, error %v; want [%s]", hits, res.Error, tc.want)
			}
			if res.Trace[0].Seq != 1 {
				t.Errorf("an unnumbered step got seq %d", res.Trace[0].Seq)
			}
		})
	}
}

func TestPlayerDrivesInputSubmitAndCallbacks(t *testing.T) {
	var hits, signals, calls []string
	a := buildTargetApp(&hits)
	p := replay.NewPlayer(a,
		replay.WithSignalHandler(func(target, value string) { signals = append(signals, target+"="+value) }),
		replay.WithRPCHandler(func(target, payload string) { calls = append(calls, target+"="+payload) }),
		nil,
	)
	res := p.Run(t, replay.Session{Steps: []replay.Step{
		{Kind: replay.EventInput, Selector: "label:Field label", Value: "typed"},
		{Kind: replay.EventSubmit},
		{Kind: replay.EventSubmit, Selector: "#f"},
		{Kind: replay.EventSignalSet, Target: "count", Value: "3"},
		{Kind: replay.EventRPCResponse, Target: "Get", Value: "{}"},
		{Kind: replay.EventOnline, Value: "false"},
		{Kind: replay.EventReducedMotion, Value: "not a bool"},
		{Kind: replay.EventTimerAdvance, Value: "2s"},
	}})
	if res.Error != nil {
		t.Fatalf("got error %v", res.Error)
	}
	if got := res.DOM.ByTestID("echo").Text(); got != "typed" {
		t.Errorf("after the input step the echo reads %q", got)
	}
	if !slices.Equal(hits, []string{"submit", "submit"}) {
		t.Errorf("got hits %v", hits)
	}
	if !slices.Equal(signals, []string{"count=3"}) || !slices.Equal(calls, []string{"Get={}"}) {
		t.Errorf("got signals %v, calls %v", signals, calls)
	}
	if pwa.Online(res.Env.Ctx())(rx.Untracked()) {
		t.Error("the offline step left the environment online")
	}
}

func TestPlayerNavigateStartsAFreshPage(t *testing.T) {
	var hits []string
	res := replay.Run(t, buildTargetApp(&hits), replay.Session{Steps: []replay.Step{
		{Kind: replay.EventInput, Selector: "#field", Value: "typed"},
		{Kind: replay.EventNavigate},
	}})
	if res.Error != nil || res.DOM.ByTestID("echo").Text() != "" {
		t.Fatalf("got error %v, echo %q", res.Error, res.DOM.ByTestID("echo").Text())
	}
}

func TestPlayerReportsFailingSteps(t *testing.T) {
	cases := []struct {
		name string
		step replay.Step
		want string
	}{
		{"missing click target", replay.Step{Kind: replay.EventClick, Selector: "testid:nope"}, `click target "testid:nope" not found`},
		{"missing input target", replay.Step{Kind: replay.EventInput, Target: "#nope"}, `input target "#nope" not found`},
		{"missing form", replay.Step{Kind: replay.EventSubmit, Selector: "#nope"}, `submit target "#nope" not found`},
		{"unknown kind", replay.Step{Kind: "teleport"}, `unsupported event kind "teleport"`},
		{"panicking handler", replay.Step{Seq: 9, Kind: replay.EventClick, Selector: "testid:boom"}, "handler broke"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits []string
			// The first error is kept, and later steps still run.
			res := replay.Run(t, buildTargetApp(&hits), replay.Session{Steps: []replay.Step{tc.step, {Kind: replay.EventClick, Selector: "testid:tid"}}})
			if res.Error == nil || !strings.Contains(res.Error.Error(), tc.want) {
				t.Fatalf("got error %v, want %q", res.Error, tc.want)
			}
			if res.Trace[0].Error == "" || len(res.Trace) != 2 || !slices.Equal(hits, []string{"tid"}) {
				t.Fatalf("got trace %+v, hits %v", res.Trace, hits)
			}
			rep := replay.ReportOf(res)
			if rep.OK || rep.Error != res.Error.Error() || len(rep.Steps) != 2 {
				t.Errorf("got report %+v", rep)
			}
		})
	}
}

func TestPlayerChecksTheRecordedOutcome(t *testing.T) {
	var hits []string
	missing := []replay.Step{{Kind: replay.EventClick, Selector: "testid:nope"}}
	cases := []struct {
		name    string
		session replay.Session
		want    string // empty: the run must report exactly the step error
	}{
		{"expected error seen", replay.Session{Steps: missing, ExpectedError: "not found"}, ""},
		{"expected error differs", replay.Session{Steps: missing, ExpectedError: "other failure"}, `does not contain expected "other failure"`},
		{"expected error missing", replay.Session{ExpectedError: "crash"}, `expected error containing "crash", got nil`},
		{"final DOM differs", replay.Session{ExpectedDOMHash: "fnv1a64:0000000000000000"}, "does not match expected"},
		{"invalid expectation", replay.Session{Steps: []replay.Step{{Meta: map[string]string{replay.MetaDOMHash: "x"}}}}, "must be fnv1a64"},
	}
	for _, tc := range cases {
		res := replay.Run(t, buildTargetApp(&hits), tc.session)
		want := tc.want
		if want == "" {
			want = `click target "testid:nope" not found`
			if res.Error != nil && strings.Contains(res.Error.Error(), "does not contain") {
				t.Errorf("%s: got %v", tc.name, res.Error)
			}
		}
		if res.Error == nil || !strings.Contains(res.Error.Error(), want) {
			t.Errorf("%s: got %v, want %q", tc.name, res.Error, want)
		}
	}
	empty := replay.ReportOf(replay.ReplayResult{})
	if !empty.OK || empty.Steps == nil {
		t.Errorf("empty run: got %+v", empty)
	}
}

func TestStampKeepsMetaAndRefusesMismatchedRuns(t *testing.T) {
	var hits []string
	s := replay.Session{Steps: []replay.Step{{Kind: replay.EventClick, Selector: "testid:tid", Meta: map[string]string{"note": "kept"}}}}
	res := replay.Run(t, buildTargetApp(&hits), s)
	got, err := replay.Stamp(s, res, false)
	if err != nil {
		t.Fatal(err)
	}
	meta := got.Steps[0].Meta
	if meta["note"] != "kept" || meta[replay.MetaDOMHash] != res.Trace[0].DOMHash || meta[replay.MetaDOMHTML] != "" {
		t.Errorf("got meta %v", meta)
	}
	if len(s.Steps[0].Meta) != 1 {
		t.Error("Stamp changed the session it was given")
	}
	if _, err := replay.Stamp(s, replay.ReplayResult{}, false); err == nil {
		t.Error("a run of another session was accepted")
	}
}

func TestGenerateRegressionTestCoversEveryStepKind(t *testing.T) {
	kinds := []replay.Step{
		{Kind: replay.EventClick, Selector: "role:link:Home"},
		{Kind: replay.EventClick, Selector: "role:"},
		{Kind: replay.EventClick, Selector: "label:Name"},
		{Kind: replay.EventClick, Selector: "text:Go"},
		{Kind: replay.EventClick, Selector: "testid:a"},
		{Kind: replay.EventClick, Selector: "data-testid=b"},
		{Kind: replay.EventClick, Selector: ".c"},
		{Kind: replay.EventClick},
		{Kind: replay.EventInput, Target: "d", Value: "v\""},
		{Kind: replay.EventSubmit},
		{Kind: replay.EventSubmit, Selector: "#f"},
		{Kind: replay.EventNavigate},
		{Kind: replay.EventTimerAdvance, Value: "1500ms"},
		{Kind: replay.EventTimerAdvance, Value: "junk"},
		{Kind: replay.EventOnline, Value: "false"},
		{Kind: replay.EventReducedMotion, Value: "true"},
		{Kind: replay.EventSignalSet, Target: "s", Value: "1\n}; panic(1) //"},
		{Kind: replay.EventRPCResponse, Target: "Get", Value: "ok\r\nimport \"os\""},
	}
	src := replay.GenerateRegressionTest("func", "test", replay.Session{
		InitialLocale: "ar", Steps: kinds,
		ExpectedDOMHash: "fnv1a64:1\nx", ExpectedError: "bad\nthing",
	})
	if _, err := parser.ParseFile(token.NewFileSet(), "gen_test.go", src, parser.AllErrors); err != nil {
		t.Fatalf("generated source does not parse: %v\n%s", err, src)
	}
	for _, want := range []string{
		"package app_test", "func TestReplayRegression(t *testing.T)", `testkit.WithLocale("ar")`, "format v1",
		`dom.ByRole("link", "Home").Click()`, `dom.ByRole("button").Click()`, `dom.ByLabel("Name").Click()`,
		`dom.ByText("Go").Click()`, `dom.ByTestID("a").Click()`, `dom.ByTestID("b").Click()`,
		`dom.QueryAll(".c")[0].Click()`, `dom.ByTestID("unknown").Click()`, `dom.ByTestID("d").Input("v\"")`,
		`dom.ByRole("form").Submit()`, `dom.QueryAll("#f")[0].Submit()`, `dom = env.HydrateSSR("/")`,
		"env.Clock().Advance(1500 * time.Millisecond)", "env.SetOnline(false)", "env.SetReducedMotion(true)",
		"// Signal update: s = 1 }; panic(1) //", `// RPC response: Get -> ok  import "os"`,
		"// Expected final DOM hash: fnv1a64:1 x", "// Expected error: bad thing",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated test lacks %q:\n%s", want, src)
		}
	}
	// A name with no usable characters still yields a runnable test.
	if got := replay.GenerateRegressionTest("9", "!!", replay.Session{}); !strings.Contains(got, "func TestReplayRegression(") || !strings.Contains(got, "package app_test") {
		t.Errorf("got:\n%s", got)
	}
}
