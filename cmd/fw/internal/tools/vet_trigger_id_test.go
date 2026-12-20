package tools

import "testing"

// TestCheckMenuTriggerID covers #80: an h.ID beside a menu Trigger() on one
// element is reported, including inside h.Items, and clean uses are not.
func TestCheckMenuTriggerID(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int
	}{
		{name: "id_beside_trigger", want: 1, src: `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func Bad(m *a11y.Menu) h.Node {
	return h.Button(m.Trigger(), h.ID("actions"), h.T("Menu"))
}
`},
		{name: "id_nested_in_items", want: 1, src: `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func Bad(m *a11y.Menu) h.Node {
	return h.Button(h.Items(h.ID("actions")), h.Items(m.Trigger()))
}
`},
		{name: "menu_from_constructor", want: 1, src: `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func Bad(ctx context.Context) h.Node {
	m := a11y.NewMenu(ctx, a11y.MenuOptions{})
	return h.Button(h.ID("actions"), m.Trigger())
}
`},
		{name: "dialog_param_with_id", want: 0, src: `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func Good(d *a11y.Dialog) h.Node {
	return h.Button(h.ID("open"), d.Trigger())
}
`},
		{name: "dialog_from_constructor_with_id", want: 0, src: `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func Good(ctx context.Context) h.Node {
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{})
	return h.Button(h.ID("e04-open-btn"), dlg.Trigger())
}
`},
		{name: "unresolved_receiver", want: 0, src: `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

type view struct{ m *a11y.Menu }

func Good(v view) h.Node {
	return h.Button(h.ID("actions"), v.m.Trigger())
}
`},
		{name: "trigger_only", want: 0, src: `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func Good(m *a11y.Menu) h.Node {
	return h.Button(m.Trigger(), h.T("Menu"))
}
`},
		{name: "id_without_trigger", want: 0, src: `package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

func Good() h.Node {
	return h.Button(h.ID("actions"), h.T("Menu"))
}
`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset, f := parseVetSnippet(t, "ui/trigger.go", tc.src)
			diags := checkMenuTriggerID(fset, f, "ui/trigger.go")
			if len(diags) != tc.want {
				t.Fatalf("got %d FW-VET-MENU-TRIGGER-ID diagnostics, want %d: %+v", len(diags), tc.want, diags)
			}
		})
	}
}
