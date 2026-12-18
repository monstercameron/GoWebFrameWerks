//go:build !js || !wasm

package testkit_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestUserClickFocusesAndRespectsDisabled(t *testing.T) {
	var log []string
	count := rx.New(0)

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.Button(
				h.ID("btn-a"),
				h.OnFocus(func(h.Event) { log = append(log, "focus:a") }),
				h.OnBlur(func(h.Event) { log = append(log, "blur:a") }),
				h.OnClick(func(h.Event) {
					log = append(log, "click:a")
					count.Update(func(n int) int { return n + 1 })
				}),
				h.T("A"),
			),
			h.Button(
				h.ID("btn-b"),
				h.OnFocus(func(h.Event) { log = append(log, "focus:b") }),
				h.OnClick(func(h.Event) { log = append(log, "click:b") }),
				h.T("B"),
			),
			h.Button(
				h.ID("btn-disabled"),
				h.Disabled(true),
				h.OnFocus(func(h.Event) { log = append(log, "focus:disabled") }),
				h.OnClick(func(h.Event) { log = append(log, "click:disabled") }),
				h.T("Disabled"),
			),
			h.Span(h.TestID("count"), h.BindInt(count.Get)),
		)
	})

	user := testkit.NewUser(dom.Env())

	user.Click(dom.ByRole("button", "A"))
	if dom.FocusedID() != "btn-a" {
		t.Fatalf("FocusedID = %q, want btn-a", dom.FocusedID())
	}
	if dom.ByTestID("count").Text() != "1" {
		t.Fatalf("count text = %q, want 1", dom.ByTestID("count").Text())
	}

	user.Click(dom.ByRole("button", "B"))
	if dom.FocusedID() != "btn-b" {
		t.Fatalf("FocusedID = %q, want btn-b", dom.FocusedID())
	}

	user.Click(dom.ByRole("button", "Disabled"))
	if dom.FocusedID() != "btn-b" {
		t.Fatalf("clicking disabled button changed focus to %q", dom.FocusedID())
	}

	want := []string{"focus:a", "click:a", "blur:a", "focus:b", "click:b"}
	if !slices.Equal(log, want) {
		t.Fatalf("event log = %v, want %v", log, want)
	}
}

func TestUserTypeAndClear(t *testing.T) {
	val := rx.New("")
	var events []string

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.Input(
				h.ID("name-input"),
				h.Type("text"),
				h.BindValue(val),
				h.OnFocus(func(h.Event) { events = append(events, "focus") }),
				h.OnKeyDown(func(e h.Event) {
					events = append(events, "down:"+e.Key())
					if e.Key() == "!" {
						e.PreventDefault()
					}
				}),
				h.OnInput(func(e h.Event) {
					events = append(events, "input:"+e.Value())
				}),
				h.OnKeyUp(func(e h.Event) {
					events = append(events, "up:"+e.Key())
				}),
				h.OnChange(func(e h.Event) {
					events = append(events, "change:"+e.Value())
				}),
			),
			h.Span(h.TestID("mirror"), h.BindText(val.Get)),
		)
	})

	user := testkit.NewUser(dom.Env())
	inp := dom.ByRole("textbox")

	user.Type(inp, "hi!")
	if dom.FocusedID() != "name-input" {
		t.Fatalf("FocusedID = %q, want name-input", dom.FocusedID())
	}
	if inp.Value() != "hi" || dom.ByTestID("mirror").Text() != "hi" {
		t.Fatalf("value=%q mirror=%q, want hi (keydown '!' prevented default)", inp.Value(), dom.ByTestID("mirror").Text())
	}

	wantType := []string{
		"focus",
		"down:h", "input:h", "up:h",
		"down:i", "input:hi", "up:i",
		"down:!", "up:!",
	}
	if !slices.Equal(events, wantType) {
		t.Fatalf("type events = %v, want %v", events, wantType)
	}

	events = nil
	user.Clear(inp)
	if inp.Value() != "" || dom.ByTestID("mirror").Text() != "" {
		t.Fatalf("after Clear: value=%q mirror=%q, want empty", inp.Value(), dom.ByTestID("mirror").Text())
	}
	wantClear := []string{"input:", "change:"}
	if !slices.Equal(events, wantClear) {
		t.Fatalf("clear events = %v, want %v", events, wantClear)
	}
}

func TestUserPressDispatchesKeyDownAndKeyUp(t *testing.T) {
	var keys []string

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Input(
			h.TestID("cmd"),
			h.Type("text"),
			h.OnKeyDown(func(e h.Event) { keys = append(keys, "down:"+e.Key()) }),
			h.OnKeyUp(func(e h.Event) { keys = append(keys, "up:"+e.Key()) }),
		)
	})

	user := testkit.NewUser(dom.Env())
	el := dom.ByTestID("cmd")
	user.Press(el, "Enter")
	user.Press(el, "Escape")
	user.Press(el, "ArrowDown")

	want := []string{"down:Enter", "up:Enter", "down:Escape", "up:Escape", "down:ArrowDown", "up:ArrowDown"}
	if !slices.Equal(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
}

func TestUserTabOrderWrapsAndRespectsPreventDefault(t *testing.T) {
	var preventTab bool
	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.Input(h.ID("first"), h.Type("text")),
			h.Input(h.ID("hidden"), h.Type("hidden")),
			h.Div(h.ID("plain"), h.T("not focusable")),
			h.Button(h.ID("disabled"), h.Disabled(true), h.T("no")),
			h.Button(h.ID("neg"), h.Attr("tabindex", "-1"), h.T("skip")),
			h.A(h.ID("second"), h.Href("#go"), h.T("link")),
			h.Div(
				h.ID("third"),
				h.Attr("tabindex", "0"),
				h.OnKeyDown(func(e h.Event) {
					if e.Key() == "Tab" && preventTab {
						e.PreventDefault()
					}
				}),
				h.T("custom"),
			),
		)
	})

	user := testkit.NewUser(dom.Env())

	user.Tab()
	if got := dom.FocusedID(); got != "first" {
		t.Fatalf("Tab 1 focused %q, want first", got)
	}
	user.Tab()
	if got := dom.FocusedID(); got != "second" {
		t.Fatalf("Tab 2 focused %q, want second", got)
	}
	user.Tab()
	if got := dom.FocusedID(); got != "third" {
		t.Fatalf("Tab 3 focused %q, want third", got)
	}

	preventTab = true
	user.Tab()
	if got := dom.FocusedID(); got != "third" {
		t.Fatalf("Tab with PreventDefault moved focus to %q, want third", got)
	}

	preventTab = false
	user.Tab()
	if got := dom.FocusedID(); got != "first" {
		t.Fatalf("Tab wrap focused %q, want first", got)
	}
}

func TestFindByAsyncQueriesAndTimeouts(t *testing.T) {
	ready := rx.New(false)

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.If(ready.Get, func(_ context.Context) h.Node {
				return h.Div(
					h.H2(h.T("Loaded Heading")),
					h.Button(h.TestID("async-btn"), h.T("Continue")),
				)
			}),
		)
	})

	env := dom.Env()
	user := testkit.NewUser(env)

	// Short timeout before signal flips must return (nil, false).
	if el, ok := testkit.TryFindByTestID(env, "async-btn", 5*time.Millisecond); ok || el != nil {
		t.Fatalf("expected TryFindByTestID to time out, got el=%v ok=%v", el, ok)
	}
	if el, ok := user.TryFindByRole("button", "Continue", 5*time.Millisecond); ok || el != nil {
		t.Fatalf("expected TryFindByRole to time out, got el=%v ok=%v", el, ok)
	}
	if el, ok := user.TryFindByText("Loaded Heading", 5*time.Millisecond); ok || el != nil {
		t.Fatalf("expected TryFindByText to time out, got el=%v ok=%v", el, ok)
	}

	go func() {
		time.Sleep(15 * time.Millisecond)
		ready.Set(true)
	}()

	heading := testkit.FindByRole(env, "heading", "Loaded Heading", 500*time.Millisecond)
	if heading.Text() != "Loaded Heading" {
		t.Fatalf("heading text = %q, want Loaded Heading", heading.Text())
	}
	txtEl := testkit.FindByText(env, "Loaded Heading", 500*time.Millisecond)
	if txtEl.Text() != "Loaded Heading" {
		t.Fatalf("text el = %q, want Loaded Heading", txtEl.Text())
	}
	btn := testkit.FindByTestID(env, "async-btn", 500*time.Millisecond)
	if btn.Text() != "Continue" {
		t.Fatalf("btn text = %q, want Continue", btn.Text())
	}

	// Convenience methods on *UserEvent also resolve.
	if user.FindByRole("button", "Continue", 100*time.Millisecond).Text() != "Continue" {
		t.Fatal("user.FindByRole failed")
	}
	if user.FindByText("Continue", 100*time.Millisecond).Text() != "Continue" {
		t.Fatal("user.FindByText failed")
	}
	if user.FindByTestID("async-btn", 100*time.Millisecond).Text() != "Continue" {
		t.Fatal("user.FindByTestID failed")
	}
}
