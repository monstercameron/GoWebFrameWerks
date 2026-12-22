//go:build !js || !wasm

package replay_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/replay"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// buildCounterApp renders one counter. step is how far a click moves it, so
// step 2 is the deliberately broken handler: the DOM differs after one click.
func buildCounterApp(step int) *app.App {
	mux := router.New()
	mux.Handle("/counter", func(_ context.Context, _ *router.Context) h.Node {
		count := rx.New(0)
		return h.Div(
			h.H1(h.T("Counter")),
			h.P(h.TestID("count"), h.TextInt(count.Get)),
			h.Button(h.TestID("inc"), h.T("Increment"), h.Click(func() {
				count.Update(func(v int) int { return v + step })
			})),
		)
	})
	return app.New(mux, app.WithBuildHash("counter-"+strconv.Itoa(step)))
}

func TestDiffHTMLListsStructuralChanges(t *testing.T) {
	const want = `<!doctype html><div id="root"><p class="a">one</p><span>x</span></div>`
	tests := []struct {
		name     string
		got      string
		equal    bool
		added    int
		removed  int
		changed  int
		firstOp  string
		firstAtt string
	}{
		{name: "identical", got: want, equal: true},
		{name: "text", got: `<div id="root"><p class="a">two</p><span>x</span></div>`, changed: 1, firstOp: "changed"},
		{name: "attribute", got: `<div id="root"><p class="b">one</p><span>x</span></div>`, changed: 1, firstOp: "changed", firstAtt: "class"},
		{name: "added node", got: `<div id="root"><p class="a">one</p><span>x</span><em>y</em></div>`, added: 1, firstOp: "added"},
		{name: "removed node", got: `<div id="root"><p class="a">one</p></div>`, removed: 1, firstOp: "removed"},
		{name: "tag replaced", got: `<div id="root"><h2 class="a">one</h2><span>x</span></div>`, added: 1, removed: 1, firstOp: "removed"},
		{name: "whitespace only", got: "<div id=\"root\">\n  <p class=\"a\">one</p>\n  <span>x</span>\n</div>", equal: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := replay.DiffHTML(want, tc.got, 0)
			if d.Error != "" {
				t.Fatalf("unexpected error: %s", d.Error)
			}
			if d.Equal != tc.equal {
				t.Fatalf("Equal got %v, want %v", d.Equal, tc.equal)
			}
			if d.Added != tc.added || d.Removed != tc.removed || d.Changed != tc.changed {
				t.Fatalf("added/removed/changed got %d/%d/%d, want %d/%d/%d", d.Added, d.Removed, d.Changed, tc.added, tc.removed, tc.changed)
			}
			if tc.firstOp != "" {
				if len(d.Changes) == 0 {
					t.Fatalf("no changes listed, want first op %q", tc.firstOp)
				}
				first := d.Changes[0]
				if first.Op != tc.firstOp || first.Attr != tc.firstAtt {
					t.Fatalf("first change got op=%q attr=%q, want op=%q attr=%q", first.Op, first.Attr, tc.firstOp, tc.firstAtt)
				}
				if !strings.Contains(first.Path, ":nth-child(") {
					t.Fatalf("path %q is not a CSS selector", first.Path)
				}
			}
		})
	}
}

func TestDiffHTMLCapsChangesAndRejectsOversizedInput(t *testing.T) {
	var want, got strings.Builder
	for range 50 {
		want.WriteString("<li>a</li>")
		got.WriteString("<li>b</li>")
	}
	d := replay.DiffHTML("<ul>"+want.String()+"</ul>", "<ul>"+got.String()+"</ul>", 5)
	if len(d.Changes) != 5 || !d.Truncated || d.Changed != 50 {
		t.Fatalf("cap: changes=%d truncated=%v changed=%d, want 5 true 50", len(d.Changes), d.Truncated, d.Changed)
	}

	deep := strings.Repeat("<div>", replay.MaxDiffDepth+1)
	if d := replay.DiffHTML(deep, "", 0); d.Error == "" {
		t.Fatal("expected a depth error")
	}
	big := strings.Repeat("x", replay.MaxDiffHTMLBytes+1)
	if d := replay.DiffHTML(big, "", 0); d.Error == "" {
		t.Fatal("expected a size error")
	}
	for _, junk := range []string{"<", "<div", "<!--", `<a href="x`, "</", "<script>var a"} {
		if d := replay.DiffHTML(junk, "<p>x</p>", 0); d.Error == "" && d.Equal {
			t.Fatalf("malformed %q compared equal", junk)
		}
	}
}

func TestStampedReplayMatchesEveryStepAndBrokenHandlerDiverges(t *testing.T) {
	good := buildCounterApp(1)
	rec := replay.NewRecorder("/counter")
	rec.RecordClick("testid:inc")
	rec.RecordClick("testid:inc")
	sess := rec.Snapshot()

	baseline := replay.Run(t, good, sess)
	if baseline.Error != nil {
		t.Fatalf("baseline replay error: %v", baseline.Error)
	}
	stamped, err := replay.Stamp(sess, baseline, true)
	if err != nil {
		t.Fatalf("Stamp: %v", err)
	}

	again := replay.Run(t, good, stamped)
	if again.Divergence != nil || again.Error != nil {
		t.Fatalf("same app diverged: divergence=%+v err=%v", again.Divergence, again.Error)
	}
	for i, tr := range again.Trace {
		if tr.Expected == "" || tr.Expected != tr.DOMHash || tr.Diverged {
			t.Fatalf("step %d: expected %q, got %q, diverged=%v", i+1, tr.Expected, tr.DOMHash, tr.Diverged)
		}
		if again.StepDurations[i] < 0 {
			t.Fatalf("step %d: negative duration", i+1)
		}
	}

	broken := buildCounterApp(2)
	res := replay.Run(t, broken, stamped)
	if res.Divergence == nil {
		t.Fatal("broken handler did not diverge")
	}
	dv := res.Divergence
	if dv.Seq != 1 || dv.Kind != replay.EventClick || dv.Selector != "testid:inc" {
		t.Fatalf("divergence at step %d (%s %s), want step 1 click testid:inc", dv.Seq, dv.Kind, dv.Selector)
	}
	if dv.Expected != stamped.Steps[0].Meta[replay.MetaDOMHash] || dv.Got == dv.Expected {
		t.Fatalf("hashes: expected %q got %q", dv.Expected, dv.Got)
	}
	if dv.Diff.Changed == 0 || len(dv.Diff.Changes) == 0 {
		t.Fatalf("diff has no changes: %+v", dv.Diff)
	}
	if c := dv.Diff.Changes[0]; c.Op != "changed" || c.Want != "1" || c.Got != "2" {
		t.Fatalf("first change %+v, want changed 1 -> 2", c)
	}
	if !strings.Contains(dv.Why, "step 1") || !strings.Contains(dv.Why, dv.Diff.Changes[0].Path) {
		t.Fatalf("why %q does not name the step and node", dv.Why)
	}
	if !res.Trace[1].Diverged {
		t.Fatal("later steps must still be checked against their expectations")
	}
	if rep := replay.ReportOf(res); rep.OK || rep.Divergence == nil || len(rep.Steps) != 2 {
		t.Fatalf("report: ok=%v divergence=%v steps=%d", rep.OK, rep.Divergence, len(rep.Steps))
	}
}

func TestSignalSetStepIsReportedAsSignalChange(t *testing.T) {
	good := buildCounterApp(1)
	rec := replay.NewRecorder("/counter")
	rec.RecordSignalSet("cart.total", "42")
	sess := rec.Snapshot()
	sess.Steps[0].Meta = map[string]string{replay.MetaDOMHash: "fnv1a64:0000000000000000"}
	res := replay.Run(t, good, sess)
	if res.Divergence == nil {
		t.Fatal("expected divergence against a wrong hash")
	}
	if len(res.Divergence.Signals) != 1 || res.Divergence.Signals[0] != (replay.SignalChange{Name: "cart.total", Value: "42"}) {
		t.Fatalf("signals %+v", res.Divergence.Signals)
	}
	if res.Divergence.Diff.Error == "" {
		t.Fatal("a session without html should say why no diff is available")
	}
}

func TestValidateExpectationsRejectsBadShape(t *testing.T) {
	base := replay.Session{InitialURL: "/counter", Steps: []replay.Step{{Seq: 1, Kind: replay.EventClick, Selector: "testid:inc"}}}
	cases := map[string]map[string]string{
		"bad hash":   {replay.MetaDOMHash: "sha1:abc"},
		"upper hex":  {replay.MetaDOMHash: "fnv1a64:ABCDEF0123456789"},
		"huge html":  {replay.MetaDOMHTML: strings.Repeat("x", 300<<10)},
		"many metas": nil,
	}
	for name, meta := range cases {
		s := base
		s.Steps = []replay.Step{{Seq: 1, Kind: replay.EventClick, Meta: meta}}
		if name == "many metas" {
			m := make(map[string]string, 100)
			for i := range 100 {
				m["k"+strconv.Itoa(i)] = "v"
			}
			s.Steps[0].Meta = m
		}
		if err := replay.ValidateExpectations(s); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
		if res := replay.Run(t, buildCounterApp(1), s); res.Error == nil {
			t.Errorf("%s: Run must refuse the session", name)
		}
	}
}
