// Package drivecases holds the trusted-drive cases that two tests run against
// the same fixture page, devserver/testdata/drive_fixture: the devserver test
// drives it through the hub, and the agent-bridge end-to-end test drives it
// through fw_drive under `fw dev`. One table keeps the two from drifting.
//
// Only tests import it.
package drivecases

// Case is one fw_drive call on a freshly reset fixture page and what the page
// must show afterwards.
type Case struct {
	Name string

	// The page's state before the actions: Backdrop shows the dialog backdrop
	// over the controls, Moves records pointer moves and overs, and IME is the
	// starting value of #ime.
	Backdrop bool
	Moves    bool
	IME      string

	// Actions are fw_drive actions in their JSON form.
	Actions []map[string]any

	// Error, when set, is text the last step's error must hold, and the drive
	// must fail. Otherwise the drive must pass with trusted input.
	Error string
	// Steps is how many steps the result has; 0 means one per action.
	Steps int

	// Events is the exact event sequence the page records, when CheckEvents is
	// set. Each event reads "type@id", with /touch for a touch pointer, (key),
	// [inputType] and {data} added. Has and Lacks name single events that must
	// and must not be among them. Every event must be trusted, except
	// compositionend, which Chromium dispatches as untrusted even for a real
	// input method.
	CheckEvents bool
	Events      []string
	Has         []string
	Lacks       []string

	// State names entries of the fixture's state (see Fixture state in
	// fixture.js) and the values they must have; NotState, values they must not
	// have.
	State    map[string]string
	NotState map[string]string

	// Focus is, per step, a prefix of the element focused after it.
	Focus []string
}

func act(typ, selector string, kv ...any) map[string]any {
	a := map[string]any{"type": typ}
	if selector != "" {
		a["selector"] = selector
	}
	for i := 0; i+1 < len(kv); i += 2 {
		a[kv[i].(string)] = kv[i+1]
	}
	return a
}

func actions(a ...map[string]any) []map[string]any { return a }

var clickEvents = []string{
	"pointerdown@btn", "mousedown@btn", "focusin@btn", "pointerup@btn", "mouseup@btn", "click@btn",
}

// Cases returns the cases, one or more for every action fw_drive performs with
// trusted input.
func Cases() []Case {
	return []Case{
		{Name: "click is a full pointer sequence with focus", Actions: actions(act("click", "#btn")),
			CheckEvents: true, Events: clickEvents},
		{Name: "doubleClick sends two clicks and a dblclick", Actions: actions(act("doubleClick", "#btn")),
			CheckEvents: true, Events: []string{
				"pointerdown@btn", "mousedown@btn", "focusin@btn", "pointerup@btn", "mouseup@btn", "click@btn",
				"pointerdown@btn", "mousedown@btn", "pointerup@btn", "mouseup@btn", "click@btn", "dblclick@btn",
			}},
		{Name: "right click opens the context menu event", Actions: actions(act("click", "#btn", "button", "right")),
			Has: []string{"contextmenu@btn"}, Lacks: []string{"click@btn"}},
		{Name: "hover moves the pointer over the target", Moves: true, Actions: actions(act("hover", "#hov")),
			CheckEvents: true, Events: []string{"pointerover@hov", "mouseover@hov", "pointermove@hov", "mousemove@hov"}},
		{Name: "a covered button is reported and not clicked", Backdrop: true, Actions: actions(act("click", "#btn")),
			Error: "covered by div#backdrop", CheckEvents: true},
		{Name: "a forced click lands on the cover", Backdrop: true, Actions: actions(act("click", "#btn", "force", true)),
			Has: []string{"click@backdrop"}, Lacks: []string{"click@btn"}},
		{Name: "a missing target fails and stops the steps", Actions: actions(act("click", "#nope"), act("click", "#btn")),
			Error: "target not found: #nope", Steps: 1, CheckEvents: true},
		{Name: "Tab moves focus by tabindex", Actions: actions(
			act("focus", "#t2"),
			act("key", "", "key", "Tab"),
			act("key", "", "key", "Tab"),
			act("pressChord", "", "key", "Shift+Tab"),
		),
			Focus:       []string{"input#t2", "input#t3", "input#t1", "input#t3"},
			CheckEvents: true, Events: []string{
				"focusin@t2",
				"keydown@t2(Tab)", "focusout@t2", "focusin@t3", "keyup@t3(Tab)",
				"keydown@t3(Tab)", "focusout@t3", "focusin@t1", "keyup@t1(Tab)",
				"keydown@t1(Shift)", "keydown@t1(Tab)", "focusout@t1", "focusin@t3", "keyup@t3(Tab)", "keyup@t3(Shift)",
			}},
		{Name: "typing replaces the value with one insertText", IME: "old", Actions: actions(act("type", "#ime", "text", "new")),
			State:       map[string]string{"ime": "new"},
			CheckEvents: true, Events: []string{"focusin@ime", "beforeinput@ime[insertText]{new}", "input@ime[insertText]{new}"}},
		{Name: "a beforeinput handler that rejects digits leaves no digits", Actions: actions(act("type", "#nodigit", "text", "a1b2", "perKey", true)),
			State:       map[string]string{"nodigit": "ab"},
			CheckEvents: true, Events: []string{
				"focusin@nodigit",
				"keydown@nodigit(a)", "keypress@nodigit(a)", "beforeinput@nodigit[insertText]{a}", "input@nodigit[insertText]{a}", "keyup@nodigit(a)",
				"keydown@nodigit(1)", "keypress@nodigit(1)", "beforeinput@nodigit[insertText]{1}", "keyup@nodigit(1)",
				"keydown@nodigit(b)", "keypress@nodigit(b)", "beforeinput@nodigit[insertText]{b}", "input@nodigit[insertText]{b}", "keyup@nodigit(b)",
				"keydown@nodigit(2)", "keypress@nodigit(2)", "beforeinput@nodigit[insertText]{2}", "keyup@nodigit(2)",
			}},
		{Name: "a rejected insertText is rejected as a whole", Actions: actions(act("type", "#nodigit", "text", "x9")),
			State: map[string]string{"nodigit": ""}},
		{Name: "append keeps the existing value", IME: "ab", Actions: actions(act("type", "#ime", "text", "cd", "append", true)),
			State: map[string]string{"ime": "abcd"}},
		{Name: "clear empties the value", IME: "abcd", Actions: actions(act("clear", "#ime")),
			State: map[string]string{"ime": ""}},
		{Name: "IME types through a composition", Actions: actions(act("type", "#ime", "text", "你好", "ime", true)),
			State: map[string]string{"ime": "你好"},
			Has:   []string{"compositionstart@ime", "compositionupdate@ime{你}", "compositionupdate@ime{你好}", "compositionend@ime{你好}"}},
		{Name: "paste inserts the clipboard text", Actions: actions(act("paste", "#paste", "text", "pasted text")),
			State: map[string]string{"paste": "pasted text"},
			Has:   []string{"paste@paste", "beforeinput@paste[insertFromPaste]{pasted text}", "input@paste[insertFromPaste]{pasted text}"}},
		{Name: "drag reorders a pointer sortable list", Actions: actions(act("drag", "#la", "dy", 90)),
			State: map[string]string{"order": "B,C,A"}, Has: []string{"pointerdown@la", "pointerup@la"}},
		{Name: "drag onto another item reorders the list", Actions: actions(act("drag", "#la", "toSelector", "#lc", "steps", 4)),
			NotState: map[string]string{"order": "A,B,C"}},
		{Name: "tap is a touch pointer", Actions: actions(act("tap", "#tap")),
			Has: []string{"pointerdown@tap/touch", "touchstart@tap", "pointerup@tap/touch", "touchend@tap", "click@tap/touch"}},
		{Name: "a click after a tap is a mouse again", Actions: actions(act("tap", "#tap"), act("click", "#tap")),
			Has: []string{"pointerdown@tap"}, State: map[string]string{"lastPointer": "mouse"}},
		{Name: "swipe scrolls a scroller with touch", Actions: actions(act("swipe", "#scroller", "dy", -30)),
			State: map[string]string{"scrolled": "true"}, Has: []string{"touchstart@tall", "touchend@tall"}},
		{Name: "wheel scrolls through a non-passive handler", Actions: actions(act("wheel", "#scroller", "dy", 25)),
			State: map[string]string{"scrolled": "true"}, Has: []string{"wheel@tall"}},
		{Name: "focus focuses without a pointer", Actions: actions(act("focus", "#t3")),
			Focus: []string{"input#t3"}, CheckEvents: true, Events: []string{"focusin@t3"}},
		{Name: "asserts run in the page between trusted steps", Actions: actions(
			act("click", "#btn"), act("assertVisible", "#btn"), act("click", "#btn"),
		), Has: []string{"click@btn"}},
	}
}
