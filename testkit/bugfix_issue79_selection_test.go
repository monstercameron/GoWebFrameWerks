//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// Issue #79: text controls expose a portable selection API in UTF-16 code units,
// and testkit reproduces it so expression-editor logic is testable without a browser.

func TestIssue79SelectionReadAndWrite(t *testing.T) {
	var ref h.ElRef
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.Input(h.Attr("aria-label", "Expr"), h.Type("text"), h.Value("a😀b"), h.Ref(&ref)),
		)
	})
	el := dom.ByLabel("Expr")

	tests := []struct {
		name  string
		setup func()
		want  h.TextSelection
	}{
		{name: "default caret sits at the end in UTF-16 units", setup: func() {}, want: h.TextSelection{Start: 4, End: 4}},
		{name: "range over a non-BMP rune", setup: func() { ref.SetSelection(h.TextSelection{Start: 1, End: 3}) }, want: h.TextSelection{Start: 1, End: 3}},
		{name: "end past value is clamped", setup: func() { ref.SetSelection(h.TextSelection{Start: 0, End: 99}) }, want: h.TextSelection{Start: 0, End: 4}},
		{name: "collapsed caret after the emoji", setup: func() { ref.SetSelection(h.TextSelection{Start: 3, End: 3}) }, want: h.TextSelection{Start: 3, End: 3}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup()
			got, ok := ref.Selection()
			if !ok || got != tc.want {
				t.Errorf("ref.Selection() = %+v, %v; got %+v, want %+v", got, ok, got, tc.want)
			}
			gotEl, okEl := el.Selection()
			if !okEl || gotEl != tc.want {
				t.Errorf("TestEl.Selection() = %+v, %v; got %+v, want %+v", gotEl, okEl, gotEl, tc.want)
			}
		})
	}
}

func TestIssue79ReplaceSelectionInsertsAndRestoresCaret(t *testing.T) {
	var ref h.ElRef
	var inputs []string
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(h.Input(
			h.Attr("aria-label", "Expr"),
			h.Type("text"),
			h.Value("a😀b"),
			h.Ref(&ref),
			h.OnInput(func(e h.Event) { inputs = append(inputs, e.Value()) }),
		))
	})

	if !ref.SetSelection(h.TextSelection{Start: 1, End: 3}) {
		t.Fatalf("SetSelection(1,3) = false, want true")
	}
	if !ref.ReplaceSelection("[v]") {
		t.Fatalf("ReplaceSelection() = false, want true")
	}
	if got := dom.ByLabel("Expr").Value(); got != "a[v]b" {
		t.Errorf("Value() after replace = %q, want %q", got, "a[v]b")
	}
	if got, _ := ref.Selection(); got != (h.TextSelection{Start: 4, End: 4}) {
		t.Errorf("caret after replace = %+v, want %+v", got, h.TextSelection{Start: 4, End: 4})
	}
	if len(inputs) != 1 || inputs[0] != "a[v]b" {
		t.Errorf("input events = %q, want one event with value %q", inputs, "a[v]b")
	}
}

func TestIssue79SelectionUnsupportedAndDetached(t *testing.T) {
	show := rx.New(true)
	var ref h.ElRef
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.Input(h.Attr("aria-label", "Qty"), h.Type("number"), h.Value("12"), h.Ref(&ref)),
			h.Input(h.Attr("aria-label", "Agree"), h.Type("checkbox")),
			h.Textarea(h.Attr("aria-label", "Notes"), h.Value("hi")),
			h.If(show.Get, func(context.Context) h.Node {
				return h.Input(h.Attr("aria-label", "Gone"), h.Type("text"), h.Value("x"))
			}),
		)
	})

	tests := []struct {
		label string
		ok    bool
	}{
		{label: "Qty", ok: false},
		{label: "Agree", ok: false},
		{label: "Notes", ok: true},
	}
	for _, tc := range tests {
		t.Run(tc.label, func(t *testing.T) {
			_, ok := dom.ByLabel(tc.label).Selection()
			if ok != tc.ok {
				t.Errorf("Selection() ok = %v, want %v", ok, tc.ok)
			}
		})
	}

	if ref.SetSelection(h.TextSelection{Start: 0, End: 1}) {
		t.Errorf("SetSelection on number input = true, want false")
	}
	if ref.ReplaceSelection("9") {
		t.Errorf("ReplaceSelection on number input = true, want false")
	}
	if got := dom.ByLabel("Qty").Value(); got != "12" {
		t.Errorf("number input value = %q, want %q (unchanged)", got, "12")
	}

	gone := dom.ByLabel("Gone")
	show.Set(false)
	dom.Flush()
	if _, ok := gone.Selection(); ok {
		t.Errorf("detached Selection() ok = true, want false")
	}
	if gone.SetSelection(h.TextSelection{Start: 0, End: 0}) {
		t.Errorf("detached SetSelection() = true, want false")
	}
	if gone.ReplaceSelection("y") {
		t.Errorf("detached ReplaceSelection() = true, want false")
	}
}

func TestIssue79SetSelectionRejectsInvalidRanges(t *testing.T) {
	var ref h.ElRef
	testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.Attr("aria-label", "Expr"), h.Type("text"), h.Value("abc"), h.Ref(&ref))
	})
	tests := []struct {
		name string
		sel  h.TextSelection
	}{
		{name: "negative start", sel: h.TextSelection{Start: -1, End: 1}},
		{name: "reversed range", sel: h.TextSelection{Start: 2, End: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if ref.SetSelection(tc.sel) {
				t.Errorf("SetSelection(%+v) = true, want false", tc.sel)
			}
		})
	}
}

func TestIssue79NilAndUnmountedRefAreSafe(t *testing.T) {
	var nilRef *h.ElRef
	if _, ok := nilRef.Selection(); ok {
		t.Errorf("nil Selection() ok = true, want false")
	}
	if nilRef.SetSelection(h.TextSelection{}) || nilRef.ReplaceSelection("x") {
		t.Errorf("nil SetSelection/ReplaceSelection = true, want false")
	}
	var unmounted h.ElRef
	if _, ok := unmounted.Selection(); ok {
		t.Errorf("unmounted Selection() ok = true, want false")
	}
}
