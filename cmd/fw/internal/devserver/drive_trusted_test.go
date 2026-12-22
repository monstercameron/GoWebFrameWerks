package devserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// fixtureBrowser is a managed headless browser showing testdata/drive_fixture,
// a page that records every event a user's input causes.
type fixtureBrowser struct {
	t   *testing.T
	ss  *startedServer
	sid string
	// leaseID is the write lease the MCP calls of a test use.
	leaseID string
	mb      *ManagedBrowser
	// baselineReducedMotion is the browser's own prefers-reduced-motion when it
	// opened, set by newA11yBrowser.
	baselineReducedMotion bool
}

// copyFixture writes the fixture page into a new project directory: the HTML
// as the built index.html the dev fallback serves with the dev client, the
// script and stylesheet as public files.
func copyFixture(t *testing.T, dir, name string) {
	t.Helper()
	for src, dst := range map[string]string{
		"index.html":  filepath.Join(".fw", "dev", "index.html"),
		"fixture.js":  filepath.Join("public", "fixture.js"),
		"fixture.css": filepath.Join("public", "fixture.css"),
	} {
		data, err := os.ReadFile(filepath.Join("testdata", name, src))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		out := filepath.Join(dir, dst)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// startFixtureServer starts a dev server whose project is the fixture page.
func startFixtureServer(t *testing.T) *startedServer {
	t.Helper()
	return startNamedFixtureServer(t, "drive_fixture")
}

// startNamedFixtureServer starts a dev server whose project is the fixture page
// in testdata/name.
func startNamedFixtureServer(t *testing.T, name string) *startedServer {
	t.Helper()
	dir := t.TempDir()
	copyFixture(t, dir, name)
	root := t.TempDir()
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: dir, Config: cfg, BrowserProfileRoot: root})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ss := &startedServer{srv: srv, dir: dir, root: root, cancel: cancel, done: make(chan error, 1)}
	go func() { ss.done <- srv.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ss.done:
		case <-time.After(30 * time.Second):
			t.Errorf("dev server did not stop within 30s of cancel")
		}
		if left, err := os.ReadDir(root); err != nil || len(left) != 0 {
			t.Errorf("got profiles %v (err %v) after the dev server stopped, want none", left, err)
		}
	})
	deadline := time.After(10 * time.Second)
	for {
		if raw, err := os.ReadFile(filepath.Join(dir, ".fw", "dev.json")); err == nil && json.Unmarshal(raw, &ss.info) == nil && ss.info.Port > 0 {
			return ss
		}
		select {
		case <-deadline:
			t.Fatalf("dev.json was not written")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// newFixtureBrowser opens the fixture in a managed browser, or skips the test
// when the machine has no Chrome, Chromium or Edge.
func newFixtureBrowser(t *testing.T) *fixtureBrowser {
	t.Helper()
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startFixtureServer(t)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "drive-test", "reason": "test", "ttlSec": 300}))
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{
		"leaseId":  lease["leaseId"],
		"viewport": map[string]any{"width": 800, "height": 600},
	}))
	sid, _ := open["sessionId"].(string)
	mb, ok := ss.srv.Browsers().BySession(sid)
	if !ok {
		t.Fatalf("no managed browser for session %q", sid)
	}
	leaseID, _ := lease["leaseId"].(string)
	f := &fixtureBrowser{t: t, ss: ss, sid: sid, mb: mb, leaseID: leaseID}
	f.waitFixture()
	return f
}

// eval runs a script in the page and returns its JSON value.
func (f *fixtureBrowser) eval(script string) json.RawMessage {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ev, err := f.mb.CDP().Evaluate(ctx, script, false)
	if err != nil || ev.Exception != "" {
		f.t.Fatalf("evaluate %q: %v %s", script, err, ev.Exception)
	}
	return ev.Value
}

func (f *fixtureBrowser) evalString(script string) string {
	f.t.Helper()
	var s string
	if err := json.Unmarshal(f.eval(script), &s); err != nil {
		f.t.Fatalf("evaluate %q: not a string: %v", script, err)
	}
	return s
}

// waitFixture waits until the fixture script has run.
func (f *fixtureBrowser) waitFixture() {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if string(f.eval(`typeof window.__reset === "function"`)) == "true" {
			return
		}
		<-time.After(50 * time.Millisecond)
	}
	f.t.Fatalf("the fixture page never loaded")
}

// reset puts the page back to its starting state and clears the event log.
func (f *fixtureBrowser) reset() {
	f.t.Helper()
	f.eval(`window.__reset()`)
}

// events returns the recorded events as "type@id" strings with extra detail:
// /touch for a touch pointer, (key), [inputType] and {data}. It fails the test
// when an event was not trusted, except for event types in untrustedOK.
func (f *fixtureBrowser) events(untrustedOK ...string) []string {
	f.t.Helper()
	skip, _ := json.Marshal(untrustedOK)
	check := `window.__log.filter(function(e){return !e.trusted && ` + string(skip) + `.indexOf(e.type) < 0})`
	if n := string(f.eval(check + `.length`)); n != "0" {
		f.t.Errorf("%s recorded events are not trusted: %s", n, f.eval(`JSON.stringify(`+check+`)`))
	}
	var out []string
	raw := f.eval(`window.__log.map(function(e){
	  var s = e.type + "@" + e.id;
	  if (e.pointerType && e.pointerType !== "mouse") s += "/" + e.pointerType;
	  if (/^key/.test(e.type)) s += "(" + e.key + ")";
	  if (e.inputType) s += "[" + e.inputType + "]";
	  if (e.data && e.type !== "paste") s += "{" + e.data + "}";
	  return s;
	})`)
	if err := json.Unmarshal(raw, &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// drive runs actions through the hub, as fw_drive does.
func (f *fixtureBrowser) drive(actions ...mcpserver.DriveAction) mcpserver.DriveResult {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := f.ss.srv.Hub().Drive(ctx, f.sid, actions)
	if err != nil {
		f.t.Fatalf("Drive: %v", err)
	}
	return res
}

func sel(typ, selector string) mcpserver.DriveAction {
	return mcpserver.DriveAction{Type: typ, Selector: selector}
}

func intp(n int) *int { return &n }

func requireStep(t *testing.T, res mcpserver.DriveResult, index int) mcpserver.DriveStepResult {
	t.Helper()
	if len(res.Steps) <= index {
		t.Fatalf("result has %d steps, want step %d: %+v", len(res.Steps), index, res)
	}
	return res.Steps[index]
}

func requirePassed(t *testing.T, res mcpserver.DriveResult) {
	t.Helper()
	if !res.Passed || !res.Trusted {
		t.Fatalf("drive passed=%v trusted=%v, want both true: %+v", res.Passed, res.Trusted, res.Steps)
	}
	for _, s := range res.Steps {
		if !s.Passed || (protocolAction(s.Type) && !s.Trusted) {
			t.Fatalf("step %d (%s) passed=%v trusted=%v error=%q", s.Index, s.Type, s.Passed, s.Trusted, s.Error)
		}
	}
}

func requireEvents(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events:\n got %q\nwant %q", got, want)
	}
}

// TestTrustedDriveFixture drives every action against the fixture page in a
// real managed browser and checks the exact event sequence the page sees. It
// needs an installed Chrome, Chromium or Edge and skips without one.
func TestTrustedDriveFixture(t *testing.T) {
	f := newFixtureBrowser(t)
	ensureReset := func(t *testing.T) {
		t.Helper()
		f.reset()
	}

	t.Run("click is a full pointer sequence with focus", func(t *testing.T) {
		ensureReset(t)
		res := f.drive(sel("click", "#btn"))
		requirePassed(t, res)
		requireEvents(t, f.events(), []string{
			"pointerdown@btn", "mousedown@btn", "focusin@btn", "pointerup@btn", "mouseup@btn", "click@btn",
		})
		step := requireStep(t, res, 0)
		if step.Hit == nil || step.Hit.Covered || !strings.HasPrefix(step.Hit.Element, `button#btn.row "Press me"`) {
			t.Errorf("hit = %+v, want the button, not covered", step.Hit)
		}
		if step.Focus == nil || !step.Focus.Changed || !strings.HasPrefix(step.Focus.After, "button#btn") {
			t.Errorf("focus = %+v, want a change to the button", step.Focus)
		}
		wantCausal := []mcpserver.CausalEvent{{Kind: "signal.set", Target: "count", Detail: "clicked"}}
		if !reflect.DeepEqual(step.Causal, wantCausal) {
			t.Errorf("causal = %+v, want %+v", step.Causal, wantCausal)
		}
	})

	t.Run("doubleClick sends two clicks and a dblclick", func(t *testing.T) {
		ensureReset(t)
		requirePassed(t, f.drive(sel("doubleClick", "#btn")))
		requireEvents(t, f.events(), []string{
			"pointerdown@btn", "mousedown@btn", "focusin@btn", "pointerup@btn", "mouseup@btn", "click@btn",
			"pointerdown@btn", "mousedown@btn", "pointerup@btn", "mouseup@btn", "click@btn", "dblclick@btn",
		})
	})

	t.Run("right click opens the context menu event", func(t *testing.T) {
		ensureReset(t)
		act := sel("click", "#btn")
		act.Button = "right"
		requirePassed(t, f.drive(act))
		got := f.events()
		if !contains(got, "contextmenu@btn") || contains(got, "click@btn") {
			t.Errorf("events = %q, want contextmenu and no click", got)
		}
	})

	t.Run("hover moves the pointer over the target", func(t *testing.T) {
		ensureReset(t)
		f.eval(`window.__logMoves = true`)
		requirePassed(t, f.drive(sel("hover", "#hov")))
		requireEvents(t, f.events(), []string{"pointerover@hov", "mouseover@hov", "pointermove@hov", "mousemove@hov"})
	})

	t.Run("a covered button is reported and not clicked", func(t *testing.T) {
		ensureReset(t)
		f.eval(`document.getElementById("backdrop").hidden = false`)
		res := f.drive(sel("click", "#btn"))
		if res.Passed {
			t.Fatalf("drive passed, want the covered click to fail: %+v", res.Steps)
		}
		step := requireStep(t, res, 0)
		if step.Hit == nil || !step.Hit.Covered || !strings.HasPrefix(step.Hit.Element, "div#backdrop") {
			t.Errorf("hit = %+v, want covered by div#backdrop", step.Hit)
		}
		if !strings.Contains(step.Error, "covered by div#backdrop") {
			t.Errorf("error = %q, want it to name the cover", step.Error)
		}
		requireEvents(t, f.events(), nil)

		forced := sel("click", "#btn")
		forced.Force = true
		res = f.drive(forced)
		requirePassed(t, res)
		got := f.events()
		if !contains(got, "click@backdrop") || contains(got, "click@btn") {
			t.Errorf("forced click events = %q, want the click to land on the backdrop", got)
		}
	})

	t.Run("a missing target and a bad selector fail with a message", func(t *testing.T) {
		ensureReset(t)
		res := f.drive(sel("click", "#nope"))
		if res.Passed || !strings.Contains(requireStep(t, res, 0).Error, "target not found: #nope") {
			t.Errorf("missing target result = %+v", res.Steps)
		}
		res = f.drive(sel("click", "["))
		if res.Passed || !strings.Contains(requireStep(t, res, 0).Error, "invalid selector") {
			t.Errorf("bad selector result = %+v", res.Steps)
		}
	})

	t.Run("Tab moves focus by tabindex", func(t *testing.T) {
		ensureReset(t)
		res := f.drive(
			sel("focus", "#t2"),
			mcpserver.DriveAction{Type: "key", Key: "Tab"},
			mcpserver.DriveAction{Type: "key", Key: "Tab"},
			mcpserver.DriveAction{Type: "pressChord", Key: "Shift+Tab"},
		)
		requirePassed(t, res)
		wantAfter := []string{"input#t2", "input#t3", "input#t1", "input#t3"}
		for i, want := range wantAfter {
			step := requireStep(t, res, i)
			if step.Focus == nil || !strings.HasPrefix(step.Focus.After, want) {
				t.Errorf("step %d focus = %+v, want it on %s", i, step.Focus, want)
			}
		}
		requireEvents(t, f.events(), []string{
			"focusin@t2",
			"keydown@t2(Tab)", "focusout@t2", "focusin@t3", "keyup@t3(Tab)",
			"keydown@t3(Tab)", "focusout@t3", "focusin@t1", "keyup@t1(Tab)",
			"keydown@t1(Shift)", "keydown@t1(Tab)", "focusout@t1", "focusin@t3", "keyup@t3(Tab)", "keyup@t3(Shift)",
		})
	})

	t.Run("typing replaces the value with one insertText", func(t *testing.T) {
		ensureReset(t)
		f.eval(`document.getElementById("ime").value = "old"`)
		act := sel("type", "#ime")
		act.Text = "new"
		requirePassed(t, f.drive(act))
		if got := f.evalString(`document.getElementById("ime").value`); got != "new" {
			t.Errorf("value = %q, want new", got)
		}
		requireEvents(t, f.events(), []string{"focusin@ime", "beforeinput@ime[insertText]{new}", "input@ime[insertText]{new}"})
	})

	t.Run("a beforeinput handler that rejects digits leaves no digits", func(t *testing.T) {
		ensureReset(t)
		act := sel("type", "#nodigit")
		act.Text, act.PerKey = "a1b2", true
		requirePassed(t, f.drive(act))
		if got := f.evalString(`document.getElementById("nodigit").value`); got != "ab" {
			t.Errorf("per key value = %q, want ab", got)
		}
		requireEvents(t, f.events(), []string{
			"focusin@nodigit",
			"keydown@nodigit(a)", "keypress@nodigit(a)", "beforeinput@nodigit[insertText]{a}", "input@nodigit[insertText]{a}", "keyup@nodigit(a)",
			"keydown@nodigit(1)", "keypress@nodigit(1)", "beforeinput@nodigit[insertText]{1}", "keyup@nodigit(1)",
			"keydown@nodigit(b)", "keypress@nodigit(b)", "beforeinput@nodigit[insertText]{b}", "input@nodigit[insertText]{b}", "keyup@nodigit(b)",
			"keydown@nodigit(2)", "keypress@nodigit(2)", "beforeinput@nodigit[insertText]{2}", "keyup@nodigit(2)",
		})

		ensureReset(t)
		whole := sel("type", "#nodigit")
		whole.Text = "x9"
		requirePassed(t, f.drive(whole))
		if got := f.evalString(`document.getElementById("nodigit").value`); got != "" {
			t.Errorf("insertText value = %q, want it rejected as a whole", got)
		}
	})

	t.Run("append keeps the existing value and clear empties it", func(t *testing.T) {
		ensureReset(t)
		f.eval(`document.getElementById("ime").value = "ab"`)
		act := sel("type", "#ime")
		act.Text, act.Append = "cd", true
		requirePassed(t, f.drive(act))
		if got := f.evalString(`document.getElementById("ime").value`); got != "abcd" {
			t.Errorf("appended value = %q, want abcd", got)
		}
		requirePassed(t, f.drive(sel("clear", "#ime")))
		if got := f.evalString(`document.getElementById("ime").value`); got != "" {
			t.Errorf("cleared value = %q, want empty", got)
		}
	})

	t.Run("IME types through a composition", func(t *testing.T) {
		ensureReset(t)
		act := sel("type", "#ime")
		act.Text, act.IME = "你好", true
		requirePassed(t, f.drive(act))
		if got := f.evalString(`document.getElementById("ime").value`); got != "你好" {
			t.Errorf("value = %q, want 你好", got)
		}
		// Chromium dispatches compositionend as an untrusted event even for a
		// real input method; every other event of the sequence is trusted.
		got := f.events("compositionend")
		for _, want := range []string{"compositionstart@ime", "compositionupdate@ime{你}", "compositionupdate@ime{你好}", "compositionend@ime{你好}"} {
			if !contains(got, want) {
				t.Errorf("events = %q, missing %s", got, want)
			}
		}
	})

	t.Run("paste inserts the clipboard text", func(t *testing.T) {
		ensureReset(t)
		act := sel("paste", "#paste")
		act.Text = "pasted text"
		requirePassed(t, f.drive(act))
		if got := f.evalString(`document.getElementById("paste").value`); got != "pasted text" {
			t.Errorf("value = %q, want the pasted text", got)
		}
		got := f.events()
		for _, want := range []string{"paste@paste", "beforeinput@paste[insertFromPaste]{pasted text}", "input@paste[insertFromPaste]{pasted text}"} {
			if !contains(got, want) {
				t.Errorf("events = %q, missing %s", got, want)
			}
		}
	})

	t.Run("drag reorders a pointer sortable list", func(t *testing.T) {
		ensureReset(t)
		act := sel("drag", "#la")
		act.DY = intp(90)
		requirePassed(t, f.drive(act))
		if got := f.evalString(`window.__order()`); got != "B,C,A" {
			t.Errorf("order = %q, want B,C,A", got)
		}
		got := f.events()
		if !contains(got, "pointerdown@la") || !contains(got, "pointerup@la") {
			t.Errorf("events = %q, want a pointerdown and pointerup on the dragged item", got)
		}

		ensureReset(t)
		back := sel("drag", "#la")
		back.ToSelector = "#lc"
		back.Steps = 4
		requirePassed(t, f.drive(back))
		if got := f.evalString(`window.__order()`); got == "A,B,C" {
			t.Errorf("order = %q after dragging onto another item, want it to change", got)
		}
	})

	t.Run("tap is a touch pointer", func(t *testing.T) {
		ensureReset(t)
		requirePassed(t, f.drive(sel("tap", "#tap")))
		got := f.events()
		for _, want := range []string{"pointerdown@tap/touch", "touchstart@tap", "pointerup@tap/touch", "touchend@tap", "click@tap/touch"} {
			if !contains(got, want) {
				t.Errorf("events = %q, missing %s", got, want)
			}
		}
		// A later mouse action is a mouse again: touch emulation is off.
		ensureReset(t)
		requirePassed(t, f.drive(sel("click", "#tap")))
		f.events()
		if got := f.evalString(`window.__log.filter(function(e){return e.type === "pointerdown"})[0].pointerType`); got != "mouse" {
			t.Errorf("pointer type after a tap = %q, want mouse", got)
		}
	})

	t.Run("swipe scrolls a scroller with touch", func(t *testing.T) {
		ensureReset(t)
		act := sel("swipe", "#scroller")
		act.DY = intp(-30)
		requirePassed(t, f.drive(act))
		if top := string(f.eval(`document.getElementById("scroller").scrollTop > 0`)); top != "true" {
			t.Errorf("scroller did not scroll after a swipe up")
		}
		got := f.events()
		if !contains(got, "touchstart@tall") || !contains(got, "touchend@tall") {
			t.Errorf("events = %q, want touchstart and touchend", got)
		}
	})

	t.Run("wheel scrolls through a non-passive handler", func(t *testing.T) {
		ensureReset(t)
		act := sel("wheel", "#scroller")
		act.DY = intp(25)
		requirePassed(t, f.drive(act))
		if top := string(f.eval(`document.getElementById("scroller").scrollTop > 0`)); top != "true" {
			t.Errorf("scroller did not scroll after the wheel")
		}
		if got := f.events(); !contains(got, "wheel@tall") {
			t.Errorf("events = %q, want a wheel event", got)
		}
	})

	t.Run("focus focuses without a pointer", func(t *testing.T) {
		ensureReset(t)
		res := f.drive(sel("focus", "#t3"))
		requirePassed(t, res)
		requireEvents(t, f.events(), []string{"focusin@t3"})
		if step := requireStep(t, res, 0); step.Focus == nil || !step.Focus.Changed {
			t.Errorf("focus = %+v, want a change", step.Focus)
		}
	})

	t.Run("console errors during a step are reported", func(t *testing.T) {
		ensureReset(t)
		res := f.drive(sel("click", "#boom"))
		requirePassed(t, res)
		step := requireStep(t, res, 0)
		if len(step.ConsoleErrors) != 1 || step.ConsoleErrors[0] != "console.error: boom happened" {
			t.Errorf("console errors = %q, want the console.error message", step.ConsoleErrors)
		}
		res = f.drive(sel("click", "#throws"))
		requirePassed(t, res)
		step = requireStep(t, res, 0)
		if len(step.ConsoleErrors) != 1 || !strings.HasPrefix(step.ConsoleErrors[0], "uncaught: Error: kaput") {
			t.Errorf("console errors = %q, want the uncaught exception", step.ConsoleErrors)
		}
		quiet := f.drive(sel("click", "#btn"))
		if got := requireStep(t, quiet, 0).ConsoleErrors; len(got) != 0 {
			t.Errorf("console errors = %q after a quiet click, want none", got)
		}
	})

	t.Run("a ref from fw_snapshot names the target", func(t *testing.T) {
		ensureReset(t)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		snap, err := f.ss.srv.Hub().Snapshot(ctx, f.sid, false)
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		ref := findRef(snap.Nodes, "Press me")
		if ref == "" {
			t.Fatalf("no ref for the Press me button in %+v", snap.Nodes)
		}
		res := f.drive(mcpserver.DriveAction{Type: "click", Ref: ref})
		requirePassed(t, res)
		if !contains(f.events(), "click@btn") {
			t.Errorf("events = %q, want a click on the button", f.events())
		}
		if step := requireStep(t, res, 0); step.Target != "ref:"+ref {
			t.Errorf("target = %q, want ref:%s", step.Target, ref)
		}
	})

	t.Run("steps after a failure do not run", func(t *testing.T) {
		ensureReset(t)
		res := f.drive(sel("click", "#nope"), sel("click", "#btn"))
		if res.Passed || len(res.Steps) != 1 {
			t.Errorf("result = %+v, want the failed first step only", res)
		}
		requireEvents(t, f.events(), nil)
	})

	t.Run("asserts run in the page between trusted steps", func(t *testing.T) {
		ensureReset(t)
		assert := sel("assertVisible", "#btn")
		res := f.drive(sel("click", "#btn"), assert, sel("click", "#btn"))
		requirePassed(t, res)
		if len(res.Steps) != 3 || res.Steps[1].Type != "assertVisible" || res.Steps[1].Index != 1 || res.Steps[2].Index != 2 {
			t.Errorf("steps = %+v, want three with stable indexes", res.Steps)
		}
	})
}

func findRef(nodes []mcpserver.DOMSnapshotNode, text string) string {
	for _, n := range nodes {
		if n.Ref != "" && (n.Name == text || n.Text == text) {
			return n.Ref
		}
		if ref := findRef(n.Children, text); ref != "" {
			return ref
		}
	}
	return ""
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// TestDriveThroughMCPDoesNotRebuild calls fw_drive like an agent does and checks
// that the dev server neither reloads the page nor reconnects its session
// afterwards: driving the page is not a source change, and a rebuild after every
// action used to wipe the state the action made.
func TestDriveThroughMCPDoesNotRebuild(t *testing.T) {
	f := newFixtureBrowser(t)
	f.reset()
	f.eval(`window.__survivor = "still here"`)
	connectedAt := func() string {
		sessions := dataOf(t, f.ss.tool(t, "fw_session_list", map[string]any{}))["sessions"].([]any)
		for _, s := range sessions {
			if m := s.(map[string]any); m["id"] == f.sid {
				return m["connectedAt"].(string)
			}
		}
		t.Fatalf("session %s is gone from %v", f.sid, sessions)
		return ""
	}
	before := connectedAt()

	data := dataOf(t, f.ss.tool(t, "fw_drive", map[string]any{
		"leaseId": f.leaseID, "sessionId": f.sid,
		"actions": []any{
			map[string]any{"type": "click", "selector": "#btn"},
			map[string]any{"type": "hover", "selector": "#hov"},
		},
	}))
	if data["passed"] != true || data["trusted"] != true {
		t.Fatalf("fw_drive data = %v, want passed and trusted", data)
	}

	// The rebuild the old behaviour scheduled ran 250 ms after the call.
	<-time.After(2 * time.Second)
	if got := f.evalString(`String(window.__survivor)`); got != "still here" {
		t.Errorf("page state after fw_drive = %q, want it kept: the page reloaded", got)
	}
	if after := connectedAt(); after != before {
		t.Errorf("connectedAt changed from %s to %s: the session reconnected", before, after)
	}

}
