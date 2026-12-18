package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestDXClickAndSubmit(t *testing.T) {
	if h.Click(nil) != nil {
		t.Fatalf("Click(nil) got non-nil, want nil")
	}
	if h.Submit(nil) != nil {
		t.Fatalf("Submit(nil) got non-nil, want nil")
	}

	var clicked int
	clickItem := h.Click(func() { clicked++ })
	clickHandler, ok := clickItem.(view.EventHandler)
	if !ok {
		t.Fatalf("Click returned %T, want view.EventHandler", clickItem)
	}
	if clickHandler.Event != "click" {
		t.Fatalf("got event %q, want %q", clickHandler.Event, "click")
	}
	if clickHandler.Prevent {
		t.Fatalf("got Prevent=true, want false for Click")
	}
	clickHandler.Fn(view.EventData{})
	if clicked != 1 {
		t.Fatalf("got clicked=%d, want 1", clicked)
	}

	var submitted int
	submitItem := h.Submit(func() { submitted++ })
	submitHandler, ok := submitItem.(view.EventHandler)
	if !ok {
		t.Fatalf("Submit returned %T, want view.EventHandler", submitItem)
	}
	if submitHandler.Event != "submit" {
		t.Fatalf("got event %q, want %q", submitHandler.Event, "submit")
	}
	if !submitHandler.Prevent {
		t.Fatalf("got Prevent=false, want true for Submit")
	}
	submitHandler.Fn(view.EventData{})
	if submitted != 1 {
		t.Fatalf("got submitted=%d, want 1", submitted)
	}
}

func TestDXTextAndElementComposition(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{name: "plain", in: "Increment"},
		{name: "empty", in: ""},
		{name: "special_chars", in: "<hello & world>"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotNode := h.T(tc.in)
			wantNode := h.Text(tc.in)
			got, ok := gotNode.(view.TextNode)
			if !ok {
				t.Fatalf("T returned %T, want view.TextNode", gotNode)
			}
			want := wantNode.(view.TextNode)
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}

	var clicks, submits int
	form := h.Form(
		h.Submit(func() { submits++ }),
		h.Button(h.Click(func() { clicks++ }), h.T("Increment")),
		h.Button(h.Click(nil), h.T("Disabled")),
	).(*view.ElementNode)

	if form.Tag != "form" || len(form.Items) != 3 {
		t.Fatalf("got form tag=%q items=%d, want form with 3 items", form.Tag, len(form.Items))
	}
	form.Items[0].(view.EventHandler).Fn(view.EventData{})

	btn1 := form.Items[1].(*view.ElementNode)
	if len(btn1.Items) != 2 {
		t.Fatalf("got btn1 items=%d, want 2", len(btn1.Items))
	}
	btn1.Items[0].(view.EventHandler).Fn(view.EventData{})
	if txt := btn1.Items[1].(view.TextNode).Content; txt != "Increment" {
		t.Fatalf("got btn1 text %q, want %q", txt, "Increment")
	}

	// Nil handler from Click(nil) must be compacted out of element items.
	btn2 := form.Items[2].(*view.ElementNode)
	if len(btn2.Items) != 1 {
		t.Fatalf("got btn2 items=%d, want 1 (nil handler compacted)", len(btn2.Items))
	}

	if clicks != 1 || submits != 1 {
		t.Fatalf("got clicks=%d submits=%d, want 1, 1", clicks, submits)
	}
}
