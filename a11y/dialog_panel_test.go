//go:build !js || !wasm

package a11y

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestDialogPanelLifecycleAndAttrs(t *testing.T) {
	t.Run("closed empty open renders backdrop dialog title body and unmounts on close", func(t *testing.T) {
		var d *Dialog
		opts := DialogOptions{
			CloseOnBackdrop: true,
			BackdropAttrs: []h.Item{
				h.TestID("dialog-backdrop"),
				h.Data("from-opt", "backdrop"),
			},
			PanelAttrs: []h.Item{
				h.TestID("dialog-surface"),
				h.Data("from-opt", "surface"),
			},
		}

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			d = NewDialog(ctx, opts)
			// Mutating caller slice after NewDialog must not affect Dialog.
			opts.BackdropAttrs[1] = h.Data("from-opt", "mutated")
			opts.PanelAttrs[1] = h.Data("from-opt", "mutated")
			return h.Div(
				h.Button(d.Trigger(), h.TestID("dialog-trigger"), h.T("Open")),
				d.Panel("Confirm Delete", func(_ context.Context) h.Node {
					return h.Div(h.TestID("dialog-body"), h.P(h.T("Are you sure?")))
				}, h.Data("caller-attr", "yes")),
			)
		})

		// Closed initially: nothing rendered.
		if dom.ByTestID("dialog-backdrop").Exists() || dom.ByTestID("dialog-surface").Exists() {
			t.Fatal("expected Dialog.Panel unmounted while closed")
		}

		// Open dialog via trigger click.
		dom.ByTestID("dialog-trigger").Click()

		backdrop := dom.ByTestID("dialog-backdrop")
		if !backdrop.Exists() {
			t.Fatal("expected backdrop mounted when open")
		}
		if v, _ := backdrop.Attr("data-from-opt"); v != "backdrop" {
			t.Fatalf("backdrop data-from-opt = %q, want backdrop", v)
		}

		surface := dom.ByTestID("dialog-surface")
		if !surface.Exists() {
			t.Fatal("expected dialog surface mounted when open")
		}
		if v, _ := surface.Attr("role"); v != "dialog" {
			t.Fatalf("surface role = %q, want dialog", v)
		}
		if v, _ := surface.Attr("aria-modal"); v != "true" {
			t.Fatalf("surface aria-modal = %q, want true", v)
		}
		if v, _ := surface.Attr("id"); v != d.ID() {
			t.Fatalf("surface id = %q, want %q", v, d.ID())
		}
		if v, _ := surface.Attr("aria-labelledby"); v != d.TitleID() {
			t.Fatalf("surface aria-labelledby = %q, want %q", v, d.TitleID())
		}
		if v, _ := surface.Attr("data-from-opt"); v != "surface" {
			t.Fatalf("surface data-from-opt = %q, want surface", v)
		}
		if v, _ := surface.Attr("data-caller-attr"); v != "yes" {
			t.Fatalf("surface data-caller-attr = %q, want yes", v)
		}

		titleEl := queryByID(dom, d.TitleID())
		if titleEl == nil {
			t.Fatalf("expected title element with id %q", d.TitleID())
		}
		if titleEl.Text() != "Confirm Delete" {
			t.Fatalf("title text = %q, want %q", titleEl.Text(), "Confirm Delete")
		}

		bodyEl := dom.ByTestID("dialog-body")
		if !bodyEl.Exists() || bodyEl.Text() != "Are you sure?" {
			t.Fatalf("body = (exists=%v text=%q), want (true, %q)", bodyEl.Exists(), bodyEl.Text(), "Are you sure?")
		}

		// Clicking inside the dialog surface must NOT close it (stopPropagation).
		surface.Click()
		if !d.OpenSignal().Peek() || !dom.ByTestID("dialog-surface").Exists() {
			t.Fatal("clicking inside dialog surface should not close dialog")
		}

		// Clicking the backdrop closes and unmounts cleanly.
		backdrop.Click()
		if d.OpenSignal().Peek() {
			t.Fatal("expected dialog closed after clicking backdrop")
		}
		if dom.ByTestID("dialog-backdrop").Exists() || dom.ByTestID("dialog-surface").Exists() {
			t.Fatal("expected Dialog.Panel unmounted after closing")
		}
	})

	t.Run("empty title omits heading element", func(t *testing.T) {
		var d *Dialog
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			d = NewDialog(ctx, DialogOptions{InitialOpen: true})
			return d.Panel("", func(_ context.Context) h.Node {
				return h.Div(h.TestID("custom-header"), h.T("Custom"))
			}, h.TestID("no-title-surface"))
		})

		if !dom.ByTestID("no-title-surface").Exists() {
			t.Fatal("expected surface mounted")
		}
		if queryByID(dom, d.TitleID()) != nil {
			t.Fatalf("expected title element %q omitted when title is empty", d.TitleID())
		}
		if !dom.ByTestID("custom-header").Exists() {
			t.Fatal("expected body rendered when title is empty")
		}

		d.Close()
		if dom.ByTestID("no-title-surface").Exists() {
			t.Fatal("expected panel unmounted after Close()")
		}
	})
}
