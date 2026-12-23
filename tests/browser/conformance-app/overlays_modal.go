//go:build js && wasm

package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// modalScenario is #56 inside a modal: a dialog whose surface carries a
// persistent transform holds two comboboxes, one whose listbox stays beside
// its field and one rendered through h.Portal into #portal-root, which sits
// outside the dialog and is therefore outside the trapped subtree.
func modalScenario(ctx context.Context) h.Node {
	dialog := a11y.NewDialog(ctx, a11y.DialogOptions{
		BackdropAttrs: []h.Item{css.Style(css.Position("fixed"), css.Top(css.Px(0)), css.Left(css.Px(0)), css.Width(css.Vw(100)), css.Height(css.Vh(100)), css.ZIndex(50))},
		PanelAttrs: []h.Item{
			h.TestID("dialog"),
			css.Style(css.Position("absolute"), css.Top(css.Px(40)), css.Left(css.Px(60)), css.Width(css.Px(420)), css.Height(css.Px(300)), css.Bg("#ffffff"), css.Transform("translate(11px, 7px)")),
		},
	})
	local := a11y.NewCombobox(ctx, a11y.ComboboxOptions{Options: []a11y.ComboboxOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}}})
	portal := a11y.NewCombobox(ctx, a11y.ComboboxOptions{Options: []a11y.ComboboxOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}}})
	var localA, localP, portalA, portalP h.ElRef
	localOv := a11y.PositionOverlay(ctx, &localA, &localP, logicalOpts)
	portalOv := a11y.PositionOverlay(ctx, &portalA, &portalP, logicalOpts)
	panel := func(name string, ref *h.ElRef, ov *a11y.PositionedOverlay) []h.Item {
		return []h.Item{h.TestID(name + "-panel"), h.Ref(ref), ov.Style(), popupBox, h.OnMount(func(context.Context, *h.ElRef) { ov.Update() })}
	}
	field := func(name string, ref *h.ElRef, c *a11y.Combobox, top float64) h.Node {
		return h.Input(h.TestID(name+"-anchor"), h.Ref(ref), c.Input(), css.Style(css.Position("absolute"), css.Left(css.Px(24)), css.Top(css.Px(top))))
	}
	return h.Div(
		h.Button(h.TestID("dialog-trigger"), dialog.Trigger(), h.T("Open dialog")),
		dialog.Panel("Pick", func(context.Context) h.Node {
			return h.Div(
				field("local", &localA, local, 70),
				local.Panel(nil, panel("local", &localP, localOv)...),
				field("portal", &portalA, portal, 180),
				portal.PanelPortal("#portal-root", nil, panel("portal", &portalP, portalOv)...),
			)
		}),
	)
}

// trapPartsScenario is issue #245: a dialog traps the focus, and the toast with
// an Undo button and the element of DialogOptions.Also belong to the same Tab
// circle. The page behind stays out of it. It also shows the pointer type of a
// click, which is issue #239.
func trapPartsScenario(ctx context.Context) h.Node {
	var also h.ElRef
	pointer, undone := rx.New("none"), rx.New(false)
	toasts := a11y.NewToastManager(ctx)
	dialog := a11y.NewDialog(ctx, a11y.DialogOptions{Also: []*h.ElRef{&also}})
	return h.Div(
		h.Button(h.TestID("tp-trigger"), dialog.Trigger(), h.T("Open")),
		h.Button(h.TestID("tp-behind"), h.T("Behind"), h.OnClick(func(e h.Event) { pointer.Set("click:" + e.PointerType()) }),
			h.OnContextMenu(func(e h.Event) { e.PreventDefault(); pointer.Set("contextmenu:" + e.PointerType()) })),
		h.Span(h.TestID("tp-pointer"), h.Text(pointer.Get)),
		h.Span(h.TestID("tp-undone"), h.Text(func(t *rx.Track) string {
			if undone.Get(t) {
				return "undone"
			}
			return ""
		})),
		h.Div(h.Div(h.Ref(&also), h.Button(h.TestID("tp-also"), h.T("Also")))),
		h.Div(toasts.Region(), h.For(toasts.KeyedItems(), func(_ context.Context, item rx.Read[a11y.ToastItem], _ rx.Read[int]) h.Node {
			return h.Div(toasts.Toast(item.Peek()), h.Button(h.TestID("tp-undo"), h.T("Undo"), h.Click(func() {
				undone.Set(true)
				toasts.Dismiss(item.Peek().ID)
			})))
		})),
		dialog.Panel("Edit", func(context.Context) h.Node {
			return h.Div(
				h.Button(h.TestID("tp-first"), h.T("First")),
				h.Button(h.TestID("tp-toast"), h.T("Toast"), h.Click(func() { toasts.Push(a11y.ToastItem{Title: "Deleted", Duration: -1}) })),
				h.Button(h.TestID("tp-last"), h.T("Last")),
			)
		}),
	)
}
