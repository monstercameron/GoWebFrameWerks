//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// A browser flips a checkbox or radio before its click handlers run and
// reverts it if the click is prevented; the handler sees the new state
// (HTML activation behaviour). The client inherits that from the DOM.
func TestBugfixIssue22CheckboxTogglesBeforeClickHandlers(t *testing.T) {
	var seen, seenEvent bool
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.TestID("c"), h.Type("checkbox"), h.OnClick(func(e h.Event) {
			seenEvent = e.Checked()
			seen = true
		}))
	})
	dom.ByTestID("c").Click()
	if !seen || !seenEvent {
		t.Errorf("click handler saw checked = %v (ran %v), want true", seenEvent, seen)
	}
	if !dom.ByTestID("c").Checked() {
		t.Errorf("checkbox after click: Checked() = false, want true")
	}
}

func TestBugfixIssue22PreventedCheckboxClickReverts(t *testing.T) {
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.TestID("c"), h.Type("checkbox"), h.OnClick(func(h.Event) {}, h.Prevent()))
	})
	dom.ByTestID("c").Click()
	if dom.ByTestID("c").Checked() {
		t.Errorf("prevented checkbox click: Checked() = true, want false (reverted)")
	}
}

func TestBugfixIssue22RadioGroupAndLabelClick(t *testing.T) {
	t.Run("radio click unchecks its group", func(t *testing.T) {
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Div(
				h.Input(h.TestID("a"), h.Type("radio"), h.Name("g"), h.Checked(true)),
				h.Input(h.TestID("b"), h.Type("radio"), h.Name("g")),
			)
		})
		dom.ByTestID("b").Click()
		if !dom.ByTestID("b").Checked() || dom.ByTestID("a").Checked() {
			t.Errorf("radio group after click: b.Checked = %v, a.Checked = %v, want true/false",
				dom.ByTestID("b").Checked(), dom.ByTestID("a").Checked())
		}
	})
	t.Run("label click toggles its control", func(t *testing.T) {
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Div(
				h.Label(h.TestID("lbl"), h.Attr("for", "box"), h.T("accept")),
				h.Input(h.ID("box"), h.TestID("box"), h.Type("checkbox")),
			)
		})
		dom.ByTestID("lbl").Click()
		if !dom.ByTestID("box").Checked() {
			t.Errorf("checkbox after label click: Checked() = false, want true")
		}
	})
}

func TestBugfixIssue22TypeWritesValueProperty(t *testing.T) {
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.TestID("i"), h.Attr("value", "seed"))
	})
	env := dom.Env()
	ue := testkit.NewUser(env)
	ue.Type(dom.ByTestID("i"), "x")
	if got := dom.ByTestID("i").Value(); got != "seedx" {
		t.Errorf("value property after Type: got %q, want %q", got, "seedx")
	}
	if got, _ := dom.ByTestID("i").Attr("value"); got != "seed" {
		t.Errorf("value attribute after Type: got %q, want %q (typing changes only the property)", got, "seed")
	}
}

func TestBugfixIssue22UserEventsRespectDisabledReadonlyAndFocus(t *testing.T) {
	t.Run("type into checkbox is a no-op", func(t *testing.T) {
		var inputs int
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Input(h.TestID("c"), h.Type("checkbox"), h.OnInput(func(h.Event) { inputs++ }))
		})
		testkit.NewUser(dom.Env()).Type(dom.ByTestID("c"), "x")
		if inputs != 0 || dom.ByTestID("c").Value() != "" {
			t.Errorf("typing into checkbox: input events = %d, value = %q, want 0 and empty", inputs, dom.ByTestID("c").Value())
		}
	})
	t.Run("clear keeps readonly value", func(t *testing.T) {
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Input(h.TestID("r"), h.Attr("value", "keep"), h.Attr("readonly", ""))
		})
		testkit.NewUser(dom.Env()).Clear(dom.ByTestID("r"))
		if got := dom.ByTestID("r").Value(); got != "keep" {
			t.Errorf("readonly value after Clear: got %q, want %q", got, "keep")
		}
	})
	t.Run("press on disabled control does not dispatch", func(t *testing.T) {
		var keys int
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Input(h.TestID("d"), h.Disabled(true), h.OnKeyDown(func(h.Event) { keys++ }))
		})
		testkit.NewUser(dom.Env()).Press(dom.ByTestID("d"), "Enter")
		if keys != 0 {
			t.Errorf("keydown on disabled input: handler calls = %d, want 0", keys)
		}
	})
	t.Run("press focuses the target first", func(t *testing.T) {
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Div(h.Button(h.TestID("other"), h.T("o")), h.Input(h.ID("p"), h.TestID("p")))
		})
		testkit.NewUser(dom.Env()).Press(dom.ByTestID("p"), "a")
		if got := dom.FocusedID(); got != "p" {
			t.Errorf("focused id after Press: got %q, want %q", got, "p")
		}
	})
}

func TestBugfixIssue22DisabledFieldsetDisablesControls(t *testing.T) {
	var clicks int
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Fieldset(h.Attr("disabled", ""),
			h.Button(h.TestID("b"), h.OnClick(func(h.Event) { clicks++ })),
		)
	})
	dom.ByTestID("b").Click()
	if clicks != 0 {
		t.Errorf("click on button in disabled fieldset: handler calls = %d, want 0", clicks)
	}
}
