//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestIssue220RoleQueriesSkipHiddenText(t *testing.T) {
	hidden := rx.New(true)
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.Button(h.TestID("menu"), h.Span(h.T("More")), h.Span(h.Aria("hidden", "true"), h.T("▾"))),
			h.Button(h.TestID("count"), h.T("Cart"), h.Span(h.HiddenIf(hidden.Get), h.T(" (3)"))),
			h.Button(h.Span(h.Aria("hidden", "true"), h.T("Decoration"))),
		)
	})
	user := testkit.NewUser(dom.Env())
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"More", true},
		{"More▾", false},
		{"Decoration", false},
		{"Cart", true},
		{"Cart (3)", false},
	} {
		if got := dom.ByRole("button", tc.name).Exists(); got != tc.want {
			t.Errorf("ByRole(button, %q): got found %v, want %v", tc.name, got, tc.want)
		}
		if _, got := user.TryFindByRole("button", tc.name, 0); got != tc.want {
			t.Errorf("TryFindByRole(button, %q): got found %v, want %v", tc.name, got, tc.want)
		}
	}
	hidden.Set(false)
	dom.Flush()
	if !dom.ByRole("button", "Cart (3)").Exists() {
		t.Error("text that is no longer hidden is not part of the name")
	}
}

func TestIssue220ByLabelSkipsHiddenText(t *testing.T) {
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.Label(h.HtmlFor("email"), h.T("Email"), h.Span(h.Aria("hidden", "true"), h.T(" *"))),
			h.Input(h.ID("email"), h.Type("email")),
			h.Label(h.T("Role "), h.Select(h.ID("role"), h.Option(h.T("Dev")), h.Option(h.T("Ops")))),
			h.Label(h.HtmlFor("old"), h.Hidden(true), h.T("Phone")),
			h.Input(h.ID("old")),
			h.Label(h.HtmlFor("phone"), h.T("Phone")),
			h.Input(h.ID("phone")),
		)
	})
	for _, tc := range []struct{ label, id string }{
		{"Email", "email"},
		{"Role", "role"},
		{"Phone", "phone"},
	} {
		if id, _ := dom.ByLabel(tc.label).Attr("id"); id != tc.id {
			t.Errorf("ByLabel(%q): got #%s, want #%s", tc.label, id, tc.id)
		}
	}
	if dom.ByLabel("Email *").Exists() {
		t.Error("ByLabel matched the aria-hidden mark in the label")
	}
}

// A closed panel hides its controls and their labels alike. Queries that worked
// on them still do, by the name they have when the panel opens.
func TestIssue220ControlsInAHiddenPanelKeepTheirNames(t *testing.T) {
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(h.Hidden(true),
			h.H2(h.ID("title"), h.T("Plan"), h.Span(h.Aria("hidden", "true"), h.T("!"))),
			h.Label(h.HtmlFor("seats"), h.T("Seats")),
			h.Input(h.ID("seats"), h.Type("number")),
			h.Button(h.Span(h.T("Save")), h.Span(h.Aria("hidden", "true"), h.T("▾"))),
			h.Div(h.Role("group"), h.Aria("labelledby", "title")),
		)
	})
	for _, tc := range []struct{ role, name string }{
		{"spinbutton", "Seats"},
		{"button", "Save"},
		{"group", "Plan"},
	} {
		if !dom.ByRole(tc.role, tc.name).Exists() {
			t.Errorf("ByRole(%q, %q) found nothing in a hidden panel", tc.role, tc.name)
		}
	}
	if !dom.ByLabel("Seats").Exists() {
		t.Error("ByLabel(Seats) found nothing in a hidden panel")
	}
}
